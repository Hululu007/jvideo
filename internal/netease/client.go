package netease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"douyin/internal/media"
)

const (
	DefaultUA             = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	defaultBaseURL        = "https://music.163.com"
	defaultEAPIBaseURL    = "https://interface3.music.163.com"
	defaultReferer        = "https://music.163.com/"
	defaultAppVer         = "3.0.18.203152"
	sessionFileName       = "netease-session.json"
	maxJSONBytes          = 12 << 20
	maxImageBytes         = 16 << 20
	playlistInitialTracks = 200
	songDetailBatchSize   = 100
)

type persistedSession struct {
	DeviceID string            `json:"device_id,omitempty"`
	Cookies  map[string]string `json:"cookies,omitempty"`
	Account  Account           `json:"account,omitempty"`
}

// Client implements Service against NetEase Cloud Music's WEAPI / EAPI endpoints.
type Client struct {
	cfg         Config
	http        *http.Client
	mediaHTTP   *http.Client
	baseURL     string
	eapiBaseURL string

	mu             sync.RWMutex
	saveMu         sync.Mutex // serializes snapshot -> temp write -> rename without holding mu during I/O
	writeSessionFn func(path string, data []byte) error
	deviceID       string
	cookies        map[string]string
	account        Account
	anonReady      bool
	anonMu         sync.Mutex
}

// New constructs a pure-Go NetEase Cloud Music client and loads any persisted session.
func New(cfg Config) *Client {
	hc := cfg.HTTPClient
	var mediaHC *http.Client
	if hc == nil {
		tr := &http.Transport{
			DialContext: (&net.Dialer{
				Timeout:   10 * time.Second,
				KeepAlive: 30 * time.Second,
			}).DialContext,
			ResponseHeaderTimeout: 15 * time.Second,
			ForceAttemptHTTP2:     true,
			MaxIdleConns:          32,
			MaxIdleConnsPerHost:   16,
			IdleConnTimeout:       60 * time.Second,
		}
		if !cfg.Direct {
			tr.Proxy = http.ProxyFromEnvironment
		}
		hc = &http.Client{Transport: tr, Timeout: 20 * time.Second}
		mediaHC = &http.Client{Transport: tr}
	} else {
		mediaHC = hc
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = defaultBaseURL
	}
	eapiBase := strings.TrimRight(cfg.EAPIBaseURL, "/")
	if eapiBase == "" {
		eapiBase = defaultEAPIBaseURL
	}
	c := &Client{
		cfg:         cfg,
		http:        hc,
		mediaHTTP:   mediaHC,
		baseURL:     base,
		eapiBaseURL: eapiBase,
		cookies:     map[string]string{},
	}
	c.loadSession()
	if c.deviceID == "" {
		c.deviceID = randomHexUpper(16)
	}
	return c
}

func (c *Client) sessionPath() string {
	if c.cfg.ProfileDir == "" {
		return ""
	}
	return filepath.Join(c.cfg.ProfileDir, sessionFileName)
}

func (c *Client) loadSession() {
	p := c.sessionPath()
	if p == "" {
		return
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return
	}
	var s persistedSession
	if err := json.Unmarshal(data, &s); err != nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.deviceID = s.DeviceID
	if s.Cookies != nil {
		c.cookies = s.Cookies
	}
	c.account = s.Account
	if c.cookies["MUSIC_A"] != "" || c.cookies["MUSIC_U"] != "" {
		c.anonReady = true
	}
}

func (c *Client) saveSession() {
	p := c.sessionPath()
	if p == "" {
		return
	}
	c.saveMu.Lock()
	defer c.saveMu.Unlock()

	c.mu.RLock()
	s := persistedSession{
		DeviceID: c.deviceID,
		Cookies:  make(map[string]string, len(c.cookies)),
		Account:  c.account,
	}
	for k, v := range c.cookies {
		s.Cookies[k] = v
	}
	c.mu.RUnlock()

	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return
	}
	writeFn := c.writeSessionFn
	if writeFn == nil {
		writeFn = writeSessionAtomic
	}
	_ = writeFn(p, data)
}

func writeSessionAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".netease-session-*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Chmod(tmp, 0o600)
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (c *Client) LoggedIn() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cookies["MUSIC_U"] != ""
}

func (c *Client) CurrentAccount() Account {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.account
}

func (c *Client) cookieHeader() string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	parts := []string{
		"os=pc",
		"appver=" + defaultAppVer,
	}
	for k, v := range c.cookies {
		if k == "os" || k == "appver" || v == "" {
			continue
		}
		parts = append(parts, k+"="+v)
	}
	return strings.Join(parts, "; ")
}

func (c *Client) mergeCookies(cks []*http.Cookie) bool {
	if len(cks) == 0 {
		return false
	}
	c.mu.Lock()
	changed := false
	for _, ck := range cks {
		if ck.Name == "" {
			continue
		}
		if ck.Value == "" || ck.MaxAge < 0 {
			if _, ok := c.cookies[ck.Name]; ok {
				delete(c.cookies, ck.Name)
				changed = true
			}
			continue
		}
		if c.cookies[ck.Name] != ck.Value {
			c.cookies[ck.Name] = ck.Value
			changed = true
		}
	}
	c.mu.Unlock()
	return changed
}

func (c *Client) eapiHeaderJSON() string {
	c.mu.RLock()
	devID := c.deviceID
	musicU := c.cookies["MUSIC_U"]
	musicA := c.cookies["MUSIC_A"]
	c.mu.RUnlock()
	h := map[string]string{
		"os":        "pc",
		"appver":    defaultAppVer,
		"deviceId":  devID,
		"requestId": fmt.Sprintf("%d", time.Now().UnixMilli()),
	}
	if musicU != "" {
		h["MUSIC_U"] = musicU
	} else if musicA != "" {
		h["MUSIC_A"] = musicA
	}
	b, _ := json.Marshal(h)
	return string(b)
}

func (c *Client) ensureAnon(ctx context.Context) {
	c.mu.RLock()
	ready := c.anonReady || c.cookies["MUSIC_U"] != "" || c.cookies["MUSIC_A"] != ""
	devID := c.deviceID
	c.mu.RUnlock()
	if ready {
		return
	}
	c.anonMu.Lock()
	defer c.anonMu.Unlock()
	c.mu.RLock()
	ready = c.anonReady || c.cookies["MUSIC_U"] != "" || c.cookies["MUSIC_A"] != ""
	c.mu.RUnlock()
	if ready {
		return
	}
	payload := map[string]any{
		"username": cloudmusicEncodeID(devID),
		"header":   c.eapiHeaderJSON(),
	}
	body, cks, err := c.postEAPIRaw(ctx, "/api/register/anonimous", payload)
	if err == nil {
		if c.mergeCookies(cks) {
			c.saveSession()
		}
		var res struct {
			Code int `json:"code"`
		}
		if json.Unmarshal(body, &res) == nil && res.Code == 200 {
			c.mu.Lock()
			c.anonReady = true
			c.mu.Unlock()
		}
	}
}

func (c *Client) postForm(ctx context.Context, rawURL string, form url.Values) ([]byte, []*http.Cookie, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", DefaultUA)
	req.Header.Set("Referer", defaultReferer)
	req.Header.Set("Origin", defaultBaseURL)
	if ck := c.cookieHeader(); ck != "" {
		req.Header.Set("Cookie", ck)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxJSONBytes))
	if err != nil {
		return nil, nil, err
	}
	if resp.StatusCode >= 400 {
		return body, resp.Cookies(), fmt.Errorf("netease: http %d", resp.StatusCode)
	}
	return body, resp.Cookies(), nil
}

func (c *Client) postWEAPI(ctx context.Context, path string, payload map[string]any, dst any) ([]*http.Cookie, error) {
	c.ensureAnon(ctx)
	if payload == nil {
		payload = map[string]any{}
	}
	c.mu.RLock()
	if csrf := c.cookies["__csrf"]; csrf != "" {
		payload["csrf_token"] = csrf
	}
	c.mu.RUnlock()
	form, err := weapiEncrypt(payload)
	if err != nil {
		return nil, err
	}
	rawURL := c.baseURL + path
	body, cks, err := c.postForm(ctx, rawURL, form)
	if err != nil {
		return cks, err
	}
	if dst != nil {
		if err := json.Unmarshal(body, dst); err != nil {
			return cks, fmt.Errorf("netease: decode %s: %w", path, err)
		}
	}
	return cks, nil
}

func (c *Client) postEAPIRaw(ctx context.Context, apiPath string, payload map[string]any) ([]byte, []*http.Cookie, error) {
	if payload == nil {
		payload = map[string]any{}
	}
	if _, ok := payload["header"]; !ok {
		payload["header"] = c.eapiHeaderJSON()
	}
	form, err := eapiEncrypt(apiPath, payload)
	if err != nil {
		return nil, nil, err
	}
	eapiPath := strings.Replace(apiPath, "/api/", "/eapi/", 1)
	return c.postForm(ctx, c.eapiBaseURL+eapiPath, form)
}

func (c *Client) postEAPI(ctx context.Context, apiPath string, payload map[string]any, dst any) ([]*http.Cookie, error) {
	c.ensureAnon(ctx)
	body, cks, err := c.postEAPIRaw(ctx, apiPath, payload)
	if err != nil {
		return cks, err
	}
	if dst != nil {
		if err := json.Unmarshal(body, dst); err != nil {
			return cks, fmt.Errorf("netease: decode %s: %w", apiPath, err)
		}
	}
	return cks, nil
}

// upgradeImageURL normalizes NetEase cover URLs to HTTPS and appends an optional
// square resize query when none is present.
func upgradeImageURL(raw string, size int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "http://") {
		s = "https://" + strings.TrimPrefix(s, "http://")
	}
	if size > 0 && !strings.Contains(s, "?param=") {
		sep := "?"
		if strings.Contains(s, "?") {
			sep = "&"
		}
		s += fmt.Sprintf("%sparam=%dy%d", sep, size, size)
	}
	return s
}

type rawArtist struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

type rawAlbum struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	PicURL string `json:"picUrl"`
}

type rawSong struct {
	ID   int64       `json:"id"`
	Name string      `json:"name"`
	Alia []string    `json:"alia"`
	Ar   []rawArtist `json:"ar"`
	Al   rawAlbum    `json:"al"`
	DT   int64       `json:"dt"` // milliseconds
	Fee  int         `json:"fee"`
	MV   int64       `json:"mv"`
	// Legacy field names used by personalized/newsong
	Artists  []rawArtist `json:"artists"`
	Album    rawAlbum    `json:"album"`
	Duration int64       `json:"duration"`
	MVID     int64       `json:"mvid"`
}

func (r rawSong) toSong() Song {
	ars := r.Ar
	if len(ars) == 0 {
		ars = r.Artists
	}
	artists := make([]string, 0, len(ars))
	for _, a := range ars {
		if name := strings.TrimSpace(a.Name); name != "" {
			artists = append(artists, name)
		}
	}
	al := r.Al
	if al.Name == "" && al.PicURL == "" {
		al = r.Album
	}
	durMs := r.DT
	if durMs == 0 {
		durMs = r.Duration
	}
	mv := r.MV
	if mv == 0 {
		mv = r.MVID
	}
	alias := ""
	if len(r.Alia) > 0 {
		alias = strings.TrimSpace(r.Alia[0])
	}
	return Song{
		ID:       r.ID,
		Name:     strings.TrimSpace(r.Name),
		Alias:    alias,
		Artists:  artists,
		Album:    strings.TrimSpace(al.Name),
		AlbumID:  al.ID,
		CoverURL: upgradeImageURL(al.PicURL, 300),
		Duration: time.Duration(durMs) * time.Millisecond,
		Fee:      r.Fee,
		MV:       mv,
	}
}

func (c *Client) PersonalizedPlaylists(ctx context.Context, limit int) ([]Playlist, error) {
	if limit <= 0 {
		limit = 18
	}
	var resp struct {
		Code   int `json:"code"`
		Result []struct {
			ID         int64   `json:"id"`
			Name       string  `json:"name"`
			PicURL     string  `json:"picUrl"`
			Copywriter string  `json:"copywriter"`
			PlayCount  float64 `json:"playCount"`
			TrackCount int     `json:"trackCount"`
		} `json:"result"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/personalized/playlist", map[string]any{
		"limit": limit,
		"total": true,
		"n":     1000,
	}, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease: personalized playlists code %d", resp.Code)
	}
	out := make([]Playlist, 0, len(resp.Result))
	for _, item := range resp.Result {
		out = append(out, Playlist{
			ID:          item.ID,
			Name:        strings.TrimSpace(item.Name),
			CoverURL:    upgradeImageURL(item.PicURL, 360),
			Description: strings.TrimSpace(item.Copywriter),
			PlayCount:   int64(item.PlayCount),
			TrackCount:  item.TrackCount,
		})
	}
	return out, nil
}

func (c *Client) PersonalizedNewSongs(ctx context.Context, limit int) ([]Song, error) {
	if limit <= 0 {
		limit = 12
	}
	var resp struct {
		Code   int `json:"code"`
		Result []struct {
			ID     int64   `json:"id"`
			Name   string  `json:"name"`
			PicURL string  `json:"picUrl"`
			Song   rawSong `json:"song"`
		} `json:"result"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/personalized/newsong", map[string]any{
		"type":   "recommend",
		"limit":  limit,
		"areaId": 0,
	}, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease: personalized newsong code %d", resp.Code)
	}
	out := make([]Song, 0, len(resp.Result))
	for _, item := range resp.Result {
		s := item.Song.toSong()
		if s.ID == 0 {
			s.ID = item.ID
		}
		if s.Name == "" {
			s.Name = strings.TrimSpace(item.Name)
		}
		if s.CoverURL == "" {
			s.CoverURL = upgradeImageURL(item.PicURL, 300)
		}
		out = append(out, s)
	}
	return out, nil
}

func (c *Client) TopPlaylists(ctx context.Context, category string, offset, limit int) ([]Playlist, bool, error) {
	if strings.TrimSpace(category) == "" {
		category = "全部"
	}
	if limit <= 0 {
		limit = 24
	}
	var resp struct {
		Code      int  `json:"code"`
		More      bool `json:"more"`
		Playlists []struct {
			ID          int64    `json:"id"`
			Name        string   `json:"name"`
			CoverImgURL string   `json:"coverImgUrl"`
			Description string   `json:"description"`
			PlayCount   float64  `json:"playCount"`
			TrackCount  int      `json:"trackCount"`
			Tags        []string `json:"tags"`
			Creator     struct {
				UserID   int64  `json:"userId"`
				Nickname string `json:"nickname"`
			} `json:"creator"`
		} `json:"playlists"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/playlist/list", map[string]any{
		"cat":    category,
		"order":  "hot",
		"limit":  limit,
		"offset": offset,
		"total":  true,
	}, &resp); err != nil {
		return nil, false, err
	}
	if resp.Code != 200 {
		return nil, false, fmt.Errorf("netease: top playlists code %d", resp.Code)
	}
	out := make([]Playlist, 0, len(resp.Playlists))
	for _, p := range resp.Playlists {
		out = append(out, Playlist{
			ID:          p.ID,
			Name:        strings.TrimSpace(p.Name),
			CoverURL:    upgradeImageURL(p.CoverImgURL, 360),
			Description: strings.TrimSpace(p.Description),
			Creator:     strings.TrimSpace(p.Creator.Nickname),
			CreatorID:   p.Creator.UserID,
			PlayCount:   int64(p.PlayCount),
			TrackCount:  p.TrackCount,
			Tags:        p.Tags,
		})
	}
	return out, resp.More, nil
}

func (c *Client) Toplists(ctx context.Context) ([]Playlist, error) {
	var resp struct {
		Code int `json:"code"`
		List []struct {
			ID              int64   `json:"id"`
			Name            string  `json:"name"`
			CoverImgURL     string  `json:"coverImgUrl"`
			Description     string  `json:"description"`
			PlayCount       float64 `json:"playCount"`
			TrackCount      int     `json:"trackCount"`
			UpdateFrequency string  `json:"updateFrequency"`
			Tracks          []struct {
				First  string `json:"first"`
				Second string `json:"second"`
			} `json:"tracks"`
		} `json:"list"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/toplist/detail", map[string]any{}, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease: toplists code %d", resp.Code)
	}
	out := make([]Playlist, 0, len(resp.List))
	for _, item := range resp.List {
		preview := make([]string, 0, len(item.Tracks))
		for _, tr := range item.Tracks {
			line := strings.TrimSpace(tr.First)
			if ar := strings.TrimSpace(tr.Second); ar != "" {
				line += " - " + ar
			}
			if line != "" {
				preview = append(preview, line)
			}
		}
		out = append(out, Playlist{
			ID:           item.ID,
			Name:         strings.TrimSpace(item.Name),
			CoverURL:     upgradeImageURL(item.CoverImgURL, 360),
			Description:  strings.TrimSpace(item.Description),
			PlayCount:    int64(item.PlayCount),
			TrackCount:   item.TrackCount,
			UpdateFreq:   strings.TrimSpace(item.UpdateFrequency),
			TrackPreview: preview,
		})
	}
	return out, nil
}

func (c *Client) PlaylistDetail(ctx context.Context, id int64) (Playlist, error) {
	var resp struct {
		Code     int `json:"code"`
		Playlist struct {
			ID          int64     `json:"id"`
			Name        string    `json:"name"`
			CoverImgURL string    `json:"coverImgUrl"`
			Description string    `json:"description"`
			PlayCount   float64   `json:"playCount"`
			TrackCount  int       `json:"trackCount"`
			Tags        []string  `json:"tags"`
			Subscribed  bool      `json:"subscribed"`
			SpecialType int       `json:"specialType"`
			Tracks      []rawSong `json:"tracks"`
			TrackIDs    []struct {
				ID int64 `json:"id"`
			} `json:"trackIds"`
			Creator struct {
				UserID   int64  `json:"userId"`
				Nickname string `json:"nickname"`
			} `json:"creator"`
		} `json:"playlist"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/v6/playlist/detail", map[string]any{
		"id": id,
		"n":  100000,
		"s":  8,
	}, &resp); err != nil {
		return Playlist{}, err
	}
	if resp.Code != 200 {
		return Playlist{}, fmt.Errorf("netease: playlist detail code %d", resp.Code)
	}
	p := resp.Playlist
	tracks := make([]Song, 0, len(p.Tracks))
	seen := make(map[int64]bool, len(p.Tracks))
	for _, tr := range p.Tracks {
		s := tr.toSong()
		if s.ID > 0 {
			if seen[s.ID] {
				continue
			}
			seen[s.ID] = true
		}
		tracks = append(tracks, s)
	}
	trackIDs := make([]int64, 0, len(p.TrackIDs))
	seenID := make(map[int64]bool, len(p.TrackIDs))
	for _, tid := range p.TrackIDs {
		if tid.ID > 0 && !seenID[tid.ID] {
			seenID[tid.ID] = true
			trackIDs = append(trackIDs, tid.ID)
		}
	}
	// Backfill an initial page when NetEase truncates playlist tracks (e.g.
	// unauthenticated detail responses returning only 10–20 tracks); keep all
	// remaining TrackIDs on Playlist so the caller can load further pages on demand.
	if len(trackIDs) > len(tracks) && len(tracks) < playlistInitialTracks {
		need := playlistInitialTracks - len(tracks)
		var missing []int64
		for _, id := range trackIDs {
			if !seen[id] {
				missing = append(missing, id)
				if len(missing) >= need {
					break
				}
			}
		}
		for i := 0; i < len(missing); i += songDetailBatchSize {
			end := min(i+songDetailBatchSize, len(missing))
			extra, err := c.SongDetail(ctx, missing[i:end])
			if err != nil {
				break
			}
			for _, s := range extra {
				if s.ID > 0 && seen[s.ID] {
					continue
				}
				if s.ID > 0 {
					seen[s.ID] = true
				}
				tracks = append(tracks, s)
			}
		}
	}
	trackCount := max(p.TrackCount, len(trackIDs), len(tracks))
	return Playlist{
		ID:          p.ID,
		Name:        strings.TrimSpace(p.Name),
		CoverURL:    upgradeImageURL(p.CoverImgURL, 400),
		Description: strings.TrimSpace(p.Description),
		Creator:     strings.TrimSpace(p.Creator.Nickname),
		CreatorID:   p.Creator.UserID,
		PlayCount:   int64(p.PlayCount),
		TrackCount:  trackCount,
		Tags:        p.Tags,
		Subscribed:  p.Subscribed,
		SpecialType: p.SpecialType,
		Tracks:      tracks,
		TrackIDs:    trackIDs,
	}, nil
}

func (c *Client) SongDetail(ctx context.Context, ids []int64) ([]Song, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	type idObj struct {
		ID int64 `json:"id"`
	}
	out := make([]Song, 0, len(ids))
	for start := 0; start < len(ids); start += songDetailBatchSize {
		end := min(start+songDetailBatchSize, len(ids))
		batch := ids[start:end]
		list := make([]idObj, len(batch))
		for i, id := range batch {
			list[i] = idObj{ID: id}
		}
		cJSON, _ := json.Marshal(list)
		var resp struct {
			Code  int       `json:"code"`
			Songs []rawSong `json:"songs"`
		}
		if _, err := c.postWEAPI(ctx, "/weapi/v3/song/detail", map[string]any{
			"c": string(cJSON),
		}, &resp); err != nil {
			return nil, err
		}
		if resp.Code != 200 {
			return nil, fmt.Errorf("netease: song detail code %d", resp.Code)
		}
		for _, s := range resp.Songs {
			out = append(out, s.toSong())
		}
	}
	return out, nil
}

func (c *Client) SongURL(ctx context.Context, id int64, level Quality) (SongURL, error) {
	if level == "" {
		level = QualityStandard
	}
	su, err := c.fetchSongURL(ctx, id, level)
	if err == nil && su.URL != "" {
		return su, nil
	}
	if level != QualityStandard {
		if fb, ferr := c.fetchSongURL(ctx, id, QualityStandard); ferr == nil && fb.URL != "" {
			return fb, nil
		}
	}
	if err != nil {
		return SongURL{}, err
	}
	return SongURL{}, errors.New("该歌曲暂无可用音源（可能需要网易云会员或版权受限）")
}

func (c *Client) fetchSongURL(ctx context.Context, id int64, level Quality) (SongURL, error) {
	encodeType := "mp3"
	if level == QualityLossless {
		encodeType = "flac"
	}
	var resp struct {
		Code int `json:"code"`
		Data []struct {
			ID            int64  `json:"id"`
			URL           string `json:"url"`
			BR            int    `json:"br"`
			Size          int64  `json:"size"`
			Type          string `json:"type"`
			Level         string `json:"level"`
			Time          int64  `json:"time"` // milliseconds
			FreeTrialInfo *struct {
				Start int64 `json:"start"` // seconds
				End   int64 `json:"end"`   // seconds
			} `json:"freeTrialInfo"`
		} `json:"data"`
	}
	if _, err := c.postEAPI(ctx, "/api/song/enhance/player/url/v1", map[string]any{
		"ids":        fmt.Sprintf("[%d]", id),
		"level":      string(level),
		"encodeType": encodeType,
	}, &resp); err != nil {
		return SongURL{}, err
	}
	if resp.Code != 200 || len(resp.Data) == 0 {
		return SongURL{}, fmt.Errorf("netease: song url code %d", resp.Code)
	}
	d := resp.Data[0]
	su := SongURL{
		ID:       d.ID,
		URL:      strings.TrimSpace(d.URL),
		Bitrate:  d.BR,
		Type:     strings.ToLower(strings.TrimSpace(d.Type)),
		Level:    d.Level,
		Size:     d.Size,
		Duration: time.Duration(d.Time) * time.Millisecond,
	}
	if d.FreeTrialInfo != nil && d.FreeTrialInfo.End > 0 {
		su.FreeTrial = true
		su.TrialStart = time.Duration(d.FreeTrialInfo.Start) * time.Second
		su.TrialEnd = time.Duration(d.FreeTrialInfo.End) * time.Second
	}
	return su, nil
}

func (c *Client) SongLyric(ctx context.Context, id int64) ([]LyricLine, error) {
	var resp struct {
		Code int `json:"code"`
		LRC  struct {
			Lyric string `json:"lyric"`
		} `json:"lrc"`
		TLyric struct {
			Lyric string `json:"lyric"`
		} `json:"tlyric"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/song/lyric", map[string]any{
		"id": id,
		"lv": -1,
		"tv": -1,
		"rv": -1,
	}, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease: lyric code %d", resp.Code)
	}
	return ParseLyrics(resp.LRC.Lyric, resp.TLyric.Lyric), nil
}

func (c *Client) SearchSongs(ctx context.Context, query string, offset, limit int) ([]Song, bool, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, false, nil
	}
	if limit <= 0 {
		limit = 30
	}
	var resp struct {
		Code   int `json:"code"`
		Result struct {
			Songs     []rawSong `json:"songs"`
			SongCount int       `json:"songCount"`
		} `json:"result"`
	}
	if _, err := c.postEAPI(ctx, "/api/cloudsearch/pc", map[string]any{
		"s":      q,
		"type":   1,
		"offset": offset,
		"limit":  limit,
		"total":  true,
	}, &resp); err != nil {
		return nil, false, err
	}
	if resp.Code != 200 {
		return nil, false, fmt.Errorf("netease: search songs code %d", resp.Code)
	}
	out := make([]Song, 0, len(resp.Result.Songs))
	for _, s := range resp.Result.Songs {
		out = append(out, s.toSong())
	}
	hasMore := offset+len(out) < resp.Result.SongCount && len(out) > 0
	return out, hasMore, nil
}

func (c *Client) SearchPlaylists(ctx context.Context, query string, offset, limit int) ([]Playlist, bool, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, false, nil
	}
	if limit <= 0 {
		limit = 20
	}
	var resp struct {
		Code   int `json:"code"`
		Result struct {
			PlaylistCount int `json:"playlistCount"`
			Playlists     []struct {
				ID          int64   `json:"id"`
				Name        string  `json:"name"`
				CoverImgURL string  `json:"coverImgUrl"`
				Description string  `json:"description"`
				PlayCount   float64 `json:"playCount"`
				TrackCount  int     `json:"trackCount"`
				Creator     struct {
					UserID   int64  `json:"userId"`
					Nickname string `json:"nickname"`
				} `json:"creator"`
			} `json:"playlists"`
		} `json:"result"`
	}
	if _, err := c.postEAPI(ctx, "/api/cloudsearch/pc", map[string]any{
		"s":      q,
		"type":   1000,
		"offset": offset,
		"limit":  limit,
		"total":  true,
	}, &resp); err != nil {
		return nil, false, err
	}
	if resp.Code != 200 {
		return nil, false, fmt.Errorf("netease: search playlists code %d", resp.Code)
	}
	out := make([]Playlist, 0, len(resp.Result.Playlists))
	for _, p := range resp.Result.Playlists {
		out = append(out, Playlist{
			ID:          p.ID,
			Name:        strings.TrimSpace(p.Name),
			CoverURL:    upgradeImageURL(p.CoverImgURL, 360),
			Description: strings.TrimSpace(p.Description),
			Creator:     strings.TrimSpace(p.Creator.Nickname),
			CreatorID:   p.Creator.UserID,
			PlayCount:   int64(p.PlayCount),
			TrackCount:  p.TrackCount,
		})
	}
	hasMore := offset+len(out) < resp.Result.PlaylistCount && len(out) > 0
	return out, hasMore, nil
}

func (c *Client) HotSearch(ctx context.Context) ([]HotWord, error) {
	var resp struct {
		Code   int `json:"code"`
		Result struct {
			Hots []struct {
				First    string `json:"first"`
				IconType int    `json:"iconType"`
			} `json:"hots"`
		} `json:"result"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/search/hot", map[string]any{
		"type": 1111,
	}, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease: hot search code %d", resp.Code)
	}
	out := make([]HotWord, 0, len(resp.Result.Hots))
	for _, h := range resp.Result.Hots {
		if kw := strings.TrimSpace(h.First); kw != "" {
			out = append(out, HotWord{Keyword: kw, IconType: h.IconType})
		}
	}
	return out, nil
}

func (c *Client) SearchSuggest(ctx context.Context, query string) ([]string, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	var resp struct {
		Code   int `json:"code"`
		Result struct {
			AllMatch []struct {
				Keyword string `json:"keyword"`
			} `json:"allMatch"`
		} `json:"result"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/search/suggest/keyword", map[string]any{
		"s": q,
	}, &resp); err != nil {
		return nil, err
	}
	out := make([]string, 0, len(resp.Result.AllMatch))
	for _, m := range resp.Result.AllMatch {
		if kw := strings.TrimSpace(m.Keyword); kw != "" {
			out = append(out, kw)
		}
	}
	return out, nil
}

func (c *Client) QRGenerate(ctx context.Context) (QRCode, error) {
	var resp struct {
		Code   int    `json:"code"`
		Unikey string `json:"unikey"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/login/qrcode/unikey", map[string]any{
		"type": 1,
	}, &resp); err != nil {
		return QRCode{}, err
	}
	if resp.Code != 200 || resp.Unikey == "" {
		return QRCode{}, fmt.Errorf("netease: qr unikey code %d", resp.Code)
	}
	return QRCode{
		Key: resp.Unikey,
		URL: "https://music.163.com/login?codekey=" + url.QueryEscape(resp.Unikey),
	}, nil
}

func (c *Client) QRPoll(ctx context.Context, key string) (QRPollResult, error) {
	var resp struct {
		Code     int    `json:"code"`
		Message  string `json:"message"`
		Nickname string `json:"nickname"`
		Avatar   string `json:"avatarUrl"`
	}
	cks, err := c.postWEAPI(ctx, "/weapi/login/qrcode/client/login", map[string]any{
		"key":  key,
		"type": 1,
	}, &resp)
	if err != nil {
		return QRPollResult{}, err
	}
	res := QRPollResult{
		Status:  QRStatus(resp.Code),
		Message: resp.Message,
	}
	if resp.Code == int(QRConfirmed) {
		c.mergeCookies(cks)
		if acc, ok, aerr := c.AccountInfo(ctx); aerr == nil && ok {
			res.Account = acc
		} else {
			acc := Account{
				Nickname:  resp.Nickname,
				AvatarURL: upgradeImageURL(resp.Avatar, 128),
			}
			c.mu.Lock()
			c.account = acc
			c.mu.Unlock()
			res.Account = acc
		}
		c.saveSession()
	}
	return res, nil
}

func (c *Client) AccountInfo(ctx context.Context) (Account, bool, error) {
	var resp struct {
		Code    int `json:"code"`
		Account *struct {
			ID      int64 `json:"id"`
			VIPType int   `json:"vipType"`
			Anon    bool  `json:"anonimousUser"`
		} `json:"account"`
		Profile *struct {
			UserID    int64  `json:"userId"`
			Nickname  string `json:"nickname"`
			AvatarURL string `json:"avatarUrl"`
			Signature string `json:"signature"`
			VIPType   int    `json:"vipType"`
		} `json:"profile"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/nuser/account/get", map[string]any{}, &resp); err != nil {
		return Account{}, false, err
	}
	if resp.Code != 200 || resp.Profile == nil || (resp.Account != nil && resp.Account.Anon) {
		c.mu.Lock()
		c.account = Account{}
		c.mu.Unlock()
		return Account{}, false, nil
	}
	vip := resp.Profile.VIPType
	if resp.Account != nil && resp.Account.VIPType > vip {
		vip = resp.Account.VIPType
	}
	acc := Account{
		UserID:    resp.Profile.UserID,
		Nickname:  strings.TrimSpace(resp.Profile.Nickname),
		AvatarURL: upgradeImageURL(resp.Profile.AvatarURL, 128),
		Signature: strings.TrimSpace(resp.Profile.Signature),
		VIPType:   vip,
	}
	c.mu.Lock()
	c.account = acc
	c.mu.Unlock()
	c.saveSession()
	return acc, true, nil
}

func (c *Client) Logout(ctx context.Context) error {
	_, _ = c.postWEAPI(ctx, "/weapi/logout", map[string]any{}, nil)
	c.mu.Lock()
	delete(c.cookies, "MUSIC_U")
	delete(c.cookies, "__csrf")
	c.account = Account{}
	c.anonReady = false
	c.mu.Unlock()
	c.saveSession()
	return nil
}

func (c *Client) UserPlaylists(ctx context.Context, uid int64) ([]Playlist, error) {
	if uid <= 0 {
		uid = c.CurrentAccount().UserID
	}
	if uid <= 0 {
		return nil, errors.New("netease: 未登录")
	}
	var resp struct {
		Code     int `json:"code"`
		Playlist []struct {
			ID          int64    `json:"id"`
			Name        string   `json:"name"`
			CoverImgURL string   `json:"coverImgUrl"`
			Description string   `json:"description"`
			PlayCount   float64  `json:"playCount"`
			TrackCount  int      `json:"trackCount"`
			Tags        []string `json:"tags"`
			Subscribed  bool     `json:"subscribed"`
			SpecialType int      `json:"specialType"`
			Creator     struct {
				UserID   int64  `json:"userId"`
				Nickname string `json:"nickname"`
			} `json:"creator"`
		} `json:"playlist"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/user/playlist", map[string]any{
		"uid":    uid,
		"limit":  100,
		"offset": 0,
	}, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease: user playlists code %d", resp.Code)
	}
	out := make([]Playlist, 0, len(resp.Playlist))
	for _, p := range resp.Playlist {
		out = append(out, Playlist{
			ID:          p.ID,
			Name:        strings.TrimSpace(p.Name),
			CoverURL:    upgradeImageURL(p.CoverImgURL, 360),
			Description: strings.TrimSpace(p.Description),
			Creator:     strings.TrimSpace(p.Creator.Nickname),
			CreatorID:   p.Creator.UserID,
			PlayCount:   int64(p.PlayCount),
			TrackCount:  p.TrackCount,
			Tags:        p.Tags,
			Subscribed:  p.Subscribed,
			SpecialType: p.SpecialType,
		})
	}
	return out, nil
}

func (c *Client) DailyRecommend(ctx context.Context) ([]Song, error) {
	var resp struct {
		Code int `json:"code"`
		Data struct {
			DailySongs []rawSong `json:"dailySongs"`
		} `json:"data"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/v3/discovery/recommend/songs", map[string]any{}, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease: daily recommend code %d", resp.Code)
	}
	out := make([]Song, 0, len(resp.Data.DailySongs))
	for _, s := range resp.Data.DailySongs {
		out = append(out, s.toSong())
	}
	return out, nil
}

func (c *Client) LikeList(ctx context.Context, uid int64) (map[int64]bool, error) {
	if uid <= 0 {
		uid = c.CurrentAccount().UserID
	}
	if uid <= 0 {
		return nil, nil
	}
	var resp struct {
		Code int     `json:"code"`
		IDs  []int64 `json:"ids"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/song/like/get", map[string]any{
		"uid": uid,
	}, &resp); err != nil {
		return nil, err
	}
	if resp.Code != 200 {
		return nil, fmt.Errorf("netease: likelist code %d", resp.Code)
	}
	out := make(map[int64]bool, len(resp.IDs))
	for _, id := range resp.IDs {
		out[id] = true
	}
	return out, nil
}

func (c *Client) LikeSong(ctx context.Context, id int64, like bool) error {
	var resp struct {
		Code int `json:"code"`
	}
	if _, err := c.postWEAPI(ctx, "/weapi/radio/like", map[string]any{
		"trackId": strconv.FormatInt(id, 10),
		"like":    like,
		"alg":     "itembased",
		"time":    3,
	}, &resp); err != nil {
		return err
	}
	if resp.Code != 200 {
		return fmt.Errorf("netease: like song code %d", resp.Code)
	}
	return nil
}

func (c *Client) FetchImage(ctx context.Context, rawURL string) ([]byte, error) {
	u := upgradeImageURL(rawURL, 0)
	if u == "" {
		return nil, errors.New("netease: empty image url")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", DefaultUA)
	req.Header.Set("Referer", defaultReferer)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("netease: image http %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, maxImageBytes))
}

func (c *Client) MediaOptions() media.StreamOptions {
	return media.StreamOptions{
		Headers: map[string]string{
			"User-Agent": DefaultUA,
			"Referer":    defaultReferer,
		},
		Client: c.mediaHTTP,
	}
}

// CloseIdleConnections closes idle keep-alive connections held by NetEase's
// API and media HTTP clients.
func (c *Client) CloseIdleConnections() {
	if c == nil {
		return
	}
	if c.http != nil {
		c.http.CloseIdleConnections()
	}
	if c.mediaHTTP != nil && c.mediaHTTP != c.http {
		c.mediaHTTP.CloseIdleConnections()
	}
}
