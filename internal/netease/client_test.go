package netease

import (
	"context"
	"crypto/aes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseLyricsAndActiveIndex(t *testing.T) {
	raw := `
[ti:晴天]
[ar:周杰伦]
[00:00.00] 作词 : 周杰伦
[00:28.50]故事的小黄花
[00:32.125]从出生那年就飘着
[00:35.80][01:20.00]童年的荡秋千
`
	trans := `
[00:28.55]Little yellow flower of the story
[00:32.10]Floating since the year I was born
`
	lines := ParseLyrics(raw, trans)
	if len(lines) != 5 {
		t.Fatalf("len(lines) = %d, want 5: %+v", len(lines), lines)
	}
	if lines[0].Text != "作词 : 周杰伦" || lines[0].Time != 0 {
		t.Fatalf("line[0] = %+v", lines[0])
	}
	if lines[1].Text != "故事的小黄花" || lines[1].Trans != "Little yellow flower of the story" {
		t.Fatalf("line[1] = %+v", lines[1])
	}
	if lines[2].Time != 32*time.Second+125*time.Millisecond || lines[2].Trans != "Floating since the year I was born" {
		t.Fatalf("line[2] = %+v", lines[2])
	}
	if lines[4].Time != 80*time.Second || lines[4].Text != "童年的荡秋千" {
		t.Fatalf("multi-tag line[4] = %+v", lines[4])
	}

	if got := ActiveLyricIndex(lines, 10*time.Second); got != 0 {
		t.Fatalf("active at 10s = %d, want 0", got)
	}
	if got := ActiveLyricIndex(lines, 29*time.Second); got != 1 {
		t.Fatalf("active at 29s = %d, want 1", got)
	}
	if got := ActiveLyricIndex(lines, 90*time.Second); got != 4 {
		t.Fatalf("active at 90s = %d, want 4", got)
	}
}

func TestCryptoWeapiAndEapi(t *testing.T) {
	form, err := weapiEncrypt(map[string]any{"s": "晴天", "type": 1})
	if err != nil {
		t.Fatal(err)
	}
	if form.Get("params") == "" || len(form.Get("encSecKey")) != 256 {
		t.Fatalf("unexpected weapi form: params=%d encSecKey=%d", len(form.Get("params")), len(form.Get("encSecKey")))
	}

	eform, err := eapiEncrypt("/api/cloudsearch/pc", map[string]any{"s": "晴天"})
	if err != nil {
		t.Fatal(err)
	}
	encHex := eform.Get("params")
	raw, err := hex.DecodeString(encHex)
	if err != nil || len(raw) == 0 || len(raw)%aes.BlockSize != 0 {
		t.Fatalf("invalid eapi hex: len=%d err=%v", len(raw), err)
	}
	// Decrypt AES-128-ECB to verify EAPI wire format.
	block, _ := aes.NewCipher([]byte(eapiKey))
	dec := make([]byte, len(raw))
	for i := 0; i < len(raw); i += aes.BlockSize {
		block.Decrypt(dec[i:i+aes.BlockSize], raw[i:i+aes.BlockSize])
	}
	pad := int(dec[len(dec)-1])
	plain := string(dec[:len(dec)-pad])
	if !strings.HasPrefix(plain, "/api/cloudsearch/pc-36cd479b6b5-") {
		t.Fatalf("unexpected eapi plaintext: %q", plain)
	}
}

func TestClientEndpointsAndSessionPersistence(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/eapi/register/anonimous":
			http.SetCookie(w, &http.Cookie{Name: "MUSIC_A", Value: "anon-cookie-1"})
			_, _ = w.Write([]byte(`{"code":200,"userId":999}`))
		case "/weapi/personalized/playlist":
			_, _ = w.Write([]byte(`{"code":200,"result":[{"id":101,"name":"深夜电台","picUrl":"http://p1.music.126.net/a.jpg","playCount":123456,"trackCount":30}]}`))
		case "/weapi/personalized/newsong":
			_, _ = w.Write([]byte(`{"code":200,"result":[{"id":202,"name":"晴天","picUrl":"http://p1.music.126.net/b.jpg","song":{"id":202,"name":"晴天","artists":[{"id":1,"name":"周杰伦"}],"album":{"id":2,"name":"叶惠美","picUrl":"http://p1.music.126.net/b.jpg"},"duration":269000,"fee":0}}]}`))
		case "/eapi/cloudsearch/pc":
			_, _ = w.Write([]byte(`{"code":200,"result":{"songCount":1,"songs":[{"id":186016,"name":"晴天","ar":[{"id":6452,"name":"周杰伦"}],"al":{"id":18905,"name":"叶惠美","picUrl":"http://p1.music.126.net/c.jpg"},"dt":269000,"fee":0}]}}`))
		case "/weapi/v6/playlist/detail":
			_, _ = w.Write([]byte(`{"code":200,"playlist":{"id":101,"name":"深夜电台","coverImgUrl":"http://p1.music.126.net/a.jpg","trackCount":2,"tracks":[{"id":186016,"name":"晴天","ar":[{"id":6452,"name":"周杰伦"}],"al":{"id":18905,"name":"叶惠美"},"dt":269000}],"trackIds":[{"id":186016},{"id":186017}]}}`))
		case "/weapi/v3/song/detail":
			_, _ = w.Write([]byte(`{"code":200,"songs":[{"id":186017,"name":"七里香","ar":[{"id":6452,"name":"周杰伦"}],"al":{"id":18906,"name":"七里香"},"dt":299000}]}`))
		case "/eapi/song/enhance/player/url/v1":
			_, _ = w.Write([]byte(`{"code":200,"data":[{"id":186016,"url":"http://m701.music.126.net/song.mp3","br":320000,"type":"mp3","level":"exhigh","time":269000}]}`))
		case "/weapi/song/lyric":
			_, _ = w.Write([]byte(`{"code":200,"lrc":{"lyric":"[00:01.00]第一句\n[00:05.00]第二句"},"tlyric":{"lyric":"[00:01.00]Line 1"}}`))
		case "/weapi/login/qrcode/unikey":
			_, _ = w.Write([]byte(`{"code":200,"unikey":"qr-key-abc"}`))
		case "/weapi/login/qrcode/client/login":
			http.SetCookie(w, &http.Cookie{Name: "MUSIC_U", Value: "user-cookie-xyz"})
			_, _ = w.Write([]byte(`{"code":803,"message":"授权登录成功"}`))
		case "/weapi/nuser/account/get":
			if !strings.Contains(r.Header.Get("Cookie"), "MUSIC_U=user-cookie-xyz") {
				_, _ = w.Write([]byte(`{"code":200,"account":null,"profile":null}`))
				return
			}
			_, _ = w.Write([]byte(`{"code":200,"account":{"id":777,"vipType":11},"profile":{"userId":777,"nickname":"云村听友","avatarUrl":"http://p1.music.126.net/u.jpg","vipType":11}}`))
		case "/weapi/logout":
			_, _ = w.Write([]byte(`{"code":200}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	dir := t.TempDir()
	c := New(Config{
		ProfileDir:  dir,
		BaseURL:     srv.URL,
		EAPIBaseURL: srv.URL,
		HTTPClient:  srv.Client(),
	})

	ctx := context.Background()
	pls, err := c.PersonalizedPlaylists(ctx, 10)
	if err != nil || len(pls) != 1 || pls[0].Name != "深夜电台" {
		t.Fatalf("PersonalizedPlaylists: %+v err=%v", pls, err)
	}
	if !strings.HasPrefix(pls[0].CoverURL, "https://") {
		t.Fatalf("cover URL not upgraded to https: %q", pls[0].CoverURL)
	}

	ns, err := c.PersonalizedNewSongs(ctx, 5)
	if err != nil || len(ns) != 1 || ns[0].ArtistText() != "周杰伦" {
		t.Fatalf("PersonalizedNewSongs: %+v err=%v", ns, err)
	}

	songs, more, err := c.SearchSongs(ctx, "晴天", 0, 10)
	if err != nil || len(songs) != 1 || more {
		t.Fatalf("SearchSongs: len=%d more=%v err=%v", len(songs), more, err)
	}

	pd, err := c.PlaylistDetail(ctx, 101)
	if err != nil || len(pd.Tracks) != 2 || pd.Tracks[1].Name != "七里香" {
		t.Fatalf("PlaylistDetail missing track backfill: %+v err=%v", pd.Tracks, err)
	}

	su, err := c.SongURL(ctx, 186016, QualityExHigh)
	if err != nil || su.URL == "" || su.Bitrate != 320000 {
		t.Fatalf("SongURL: %+v err=%v", su, err)
	}

	lrc, err := c.SongLyric(ctx, 186016)
	if err != nil || len(lrc) != 2 || lrc[0].Trans != "Line 1" {
		t.Fatalf("SongLyric: %+v err=%v", lrc, err)
	}

	// QR login and session persistence.
	qr, err := c.QRGenerate(ctx)
	if err != nil || qr.Key != "qr-key-abc" || !strings.Contains(qr.URL, "codekey=qr-key-abc") {
		t.Fatalf("QRGenerate: %+v err=%v", qr, err)
	}
	poll, err := c.QRPoll(ctx, qr.Key)
	if err != nil || poll.Status != QRConfirmed || !c.LoggedIn() || poll.Account.Nickname != "云村听友" || !poll.Account.IsVIP() {
		t.Fatalf("QRPoll: %+v loggedIn=%v err=%v", poll, c.LoggedIn(), err)
	}

	// Reload client from ProfileDir and verify session persists.
	rawFile, err := os.ReadFile(filepath.Join(dir, sessionFileName))
	if err != nil {
		t.Fatalf("session file missing: %v", err)
	}
	var saved persistedSession
	if err := json.Unmarshal(rawFile, &saved); err != nil || saved.Cookies["MUSIC_U"] != "user-cookie-xyz" {
		t.Fatalf("unexpected persisted session: %+v err=%v", saved, err)
	}
	c2 := New(Config{ProfileDir: dir, BaseURL: srv.URL, EAPIBaseURL: srv.URL, HTTPClient: srv.Client()})
	if !c2.LoggedIn() || c2.CurrentAccount().Nickname != "云村听友" {
		t.Fatalf("reloaded client not logged in: %+v", c2.CurrentAccount())
	}

	if err := c2.Logout(ctx); err != nil || c2.LoggedIn() {
		t.Fatalf("Logout failed: loggedIn=%v err=%v", c2.LoggedIn(), err)
	}
}

func TestPlaylistDetailOver200TracksPreservesAllIDsAndBatchesSongDetail(t *testing.T) {
	const total = 250
	var songDetailCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/eapi/register/anonimous":
			_, _ = w.Write([]byte(`{"code":200,"userId":999}`))
		case "/weapi/v6/playlist/detail":
			type idEntry struct {
				ID int64 `json:"id"`
			}
			initialTracks := make([]map[string]any, 0, 10)
			for i := int64(1); i <= 10; i++ {
				initialTracks = append(initialTracks, map[string]any{
					"id":   i,
					"name": fmt.Sprintf("Song %d", i),
					"dt":   180000,
				})
			}
			allIDs := make([]idEntry, 0, total)
			for i := int64(1); i <= total; i++ {
				allIDs = append(allIDs, idEntry{ID: i})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 200,
				"playlist": map[string]any{
					"id":         9001,
					"name":       "我喜欢的音乐",
					"trackCount": total,
					"tracks":     initialTracks,
					"trackIds":   allIDs,
				},
			})
		case "/weapi/v3/song/detail":
			n := songDetailCalls.Add(1)
			// Return deterministic songs keyed by call index:
			// call 1 -> 11..110 (100), call 2 -> 111..200 (90), call 3 -> 201..250 (50),
			// call 4 -> 1..100 (100), call 5 -> 101..150 (50).
			var start, end int64
			switch n {
			case 1:
				start, end = 11, 110
			case 2:
				start, end = 111, 200
			case 3:
				start, end = 201, 250
			case 4:
				start, end = 1, 100
			default:
				start, end = 101, 150
			}
			songs := make([]map[string]any, 0, end-start+1)
			for i := start; i <= end; i++ {
				songs = append(songs, map[string]any{
					"id":   i,
					"name": fmt.Sprintf("Song %d", i),
					"dt":   180000,
				})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code":  200,
				"songs": songs,
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := New(Config{
		BaseURL:     srv.URL,
		EAPIBaseURL: srv.URL,
		HTTPClient:  srv.Client(),
	})

	ctx := context.Background()
	pd, err := c.PlaylistDetail(ctx, 9001)
	if err != nil {
		t.Fatalf("PlaylistDetail: %v", err)
	}
	if pd.TrackCount != total {
		t.Fatalf("TrackCount = %d, want %d", pd.TrackCount, total)
	}
	if len(pd.TrackIDs) != total {
		t.Fatalf("len(TrackIDs) = %d, want %d", len(pd.TrackIDs), total)
	}
	if len(pd.Tracks) != playlistInitialTracks {
		t.Fatalf("initial len(Tracks) = %d, want %d", len(pd.Tracks), playlistInitialTracks)
	}
	if got := songDetailCalls.Load(); got != 2 {
		t.Fatalf("initial songDetailCalls = %d, want 2", got)
	}

	// Remaining 50 track IDs (201..250) can be fetched via SongDetail cleanly.
	extra, err := c.SongDetail(ctx, pd.TrackIDs[playlistInitialTracks:])
	if err != nil {
		t.Fatalf("SongDetail remaining: %v", err)
	}
	if len(extra) != 50 || extra[0].ID != 201 || extra[49].ID != 250 {
		t.Fatalf("remaining tracks = len %d first=%+v", len(extra), extra[0])
	}

	// SongDetail automatically chunks >100 IDs into multiple <=100 requests.
	batch150 := make([]int64, 150)
	for i := range batch150 {
		batch150[i] = int64(i + 1)
	}
	got150, err := c.SongDetail(ctx, batch150)
	if err != nil {
		t.Fatalf("SongDetail 150: %v", err)
	}
	if len(got150) != 150 || songDetailCalls.Load() != 5 {
		t.Fatalf("got150=%d totalCalls=%d, want 150 and 5", len(got150), songDetailCalls.Load())
	}
}

func TestLiveNeteaseSmoke(t *testing.T) {
	if os.Getenv("NETEASE_LIVE") == "" {
		t.Skip("set NETEASE_LIVE=1 to run live smoke test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c := New(Config{Direct: true})
	pls, err := c.PersonalizedPlaylists(ctx, 5)
	if err != nil || len(pls) == 0 {
		t.Fatalf("PersonalizedPlaylists: len=%d err=%v", len(pls), err)
	}
	songs, _, err := c.SearchSongs(ctx, "海阔天空", 0, 10)
	if err != nil || len(songs) == 0 {
		t.Fatalf("SearchSongs: len=%d err=%v", len(songs), err)
	}
	hots, err := c.HotSearch(ctx)
	if err != nil || len(hots) == 0 {
		t.Fatalf("HotSearch: len=%d err=%v", len(hots), err)
	}
	news, err := c.PersonalizedNewSongs(ctx, 5)
	if err != nil || len(news) == 0 {
		t.Fatalf("PersonalizedNewSongs: len=%d err=%v", len(news), err)
	}
	tops, err := c.Toplists(ctx)
	if err != nil || len(tops) == 0 {
		t.Fatalf("Toplists: len=%d err=%v", len(tops), err)
	}
	pd, err := c.PlaylistDetail(ctx, tops[0].ID)
	if err != nil || len(pd.Tracks) == 0 {
		t.Fatalf("PlaylistDetail: tracks=%d err=%v", len(pd.Tracks), err)
	}
	// Verify real audio URL is directly reachable with MediaOptions headers.
	var played bool
	for _, tr := range pd.Tracks[:min(10, len(pd.Tracks))] {
		su, uerr := c.SongURL(ctx, tr.ID, QualityStandard)
		if uerr != nil || su.URL == "" {
			continue
		}
		lrc, _ := c.SongLyric(ctx, tr.ID)
		opts := c.MediaOptions()
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, su.URL, nil)
		for k, v := range opts.Headers {
			req.Header.Set(k, v)
		}
		req.Header.Set("Range", "bytes=0-1023")
		resp, rerr := opts.Client.Do(req)
		if rerr != nil {
			t.Fatalf("fetch audio(%s): %v", tr.Name, rerr)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
			t.Fatalf("audio status %d for %s", resp.StatusCode, tr.Name)
		}
		t.Logf("verified %q - %s: br=%d status=%d ct=%s lyrics=%d", tr.Name, tr.ArtistText(), su.Bitrate, resp.StatusCode, resp.Header.Get("Content-Type"), len(lrc))
		played = true
		break
	}
	if !played {
		t.Fatal("no playable track found in toplist")
	}
	t.Logf("live ok: playlists=%d songs=%d hots=%d news=%d toplists=%d", len(pls), len(songs), len(hots), len(news), len(tops))
}
