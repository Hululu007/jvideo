package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hub"
	"douyin/internal/netease"
)

// neteaseRootKind selects which top-level NetEase Cloud Music tab is active in the dock.
type neteaseRootKind uint8

const (
	neteaseRootDiscover neteaseRootKind = iota
	neteaseRootPlaylists
	neteaseRootToplists
	neteaseRootMine
)

func (r neteaseRootKind) title() string {
	switch r {
	case neteaseRootPlaylists:
		return "歌单"
	case neteaseRootToplists:
		return "排行榜"
	case neteaseRootMine:
		return "我的"
	default:
		return "发现"
	}
}

// neteasePageKind discriminates pushed sub-pages over a NetEase root.
type neteasePageKind uint8

const (
	neteasePageSearch neteasePageKind = iota
	neteasePagePlaylist
	neteasePageDaily
)

const (
	neteaseRequestTimeout    = 20 * time.Second
	neteaseSuggestDelay      = 300 * time.Millisecond
	neteasePlaylistMoreBatch = 100
)

type neteaseSongList struct {
	items   []netease.Song
	seen    map[int64]bool
	offset  int
	hasMore bool
	loaded  bool
	loading bool
	err     string
	gen     int
	list    ui.ListState
}

func newNeteaseSongList() *neteaseSongList {
	return &neteaseSongList{seen: map[int64]bool{}, hasMore: true}
}

func (l *neteaseSongList) reset() {
	l.gen++
	l.items = nil
	l.seen = map[int64]bool{}
	l.offset = 0
	l.hasMore = true
	l.loaded = false
	l.loading = false
	l.err = ""
	l.list = ui.ListState{}
}

func (l *neteaseSongList) appendUnique(items []netease.Song) int {
	if l.seen == nil {
		l.seen = map[int64]bool{}
	}
	added := 0
	for _, s := range items {
		if s.ID > 0 {
			if l.seen[s.ID] {
				continue
			}
			l.seen[s.ID] = true
		}
		l.items = append(l.items, s)
		added++
	}
	return added
}

type neteasePlaylistList struct {
	items   []netease.Playlist
	seen    map[int64]bool
	offset  int
	hasMore bool
	loaded  bool
	loading bool
	err     string
	gen     int
	list    ui.ListState
}

func newNeteasePlaylistList() *neteasePlaylistList {
	return &neteasePlaylistList{seen: map[int64]bool{}, hasMore: true}
}

func (l *neteasePlaylistList) reset() {
	l.gen++
	l.items = nil
	l.seen = map[int64]bool{}
	l.offset = 0
	l.hasMore = true
	l.loaded = false
	l.loading = false
	l.err = ""
	l.list = ui.ListState{}
}

func (l *neteasePlaylistList) appendUnique(items []netease.Playlist) int {
	if l.seen == nil {
		l.seen = map[int64]bool{}
	}
	added := 0
	for _, p := range items {
		if p.ID > 0 {
			if l.seen[p.ID] {
				continue
			}
			l.seen[p.ID] = true
		}
		l.items = append(l.items, p)
		added++
	}
	return added
}

type neteasePage struct {
	kind            neteasePageKind
	title           string
	query           string
	searchTab       int // 0 = 单曲, 1 = 歌单
	songResults     *neteaseSongList
	playlistResults *neteasePlaylistList

	// Playlist detail or daily recommend page state.
	playlistID      int64
	playlist        netease.Playlist
	loading         bool
	loaded          bool
	err             string
	gen             int
	trackList       ui.ListState
	trackSeen       map[int64]bool
	pendingTrackIDs []int64
	pendingOffset   int
	moreLoading     bool
	moreErr         string
}

func (p *neteasePage) initTrackPagination() {
	if p == nil {
		return
	}
	seen := make(map[int64]bool, len(p.playlist.Tracks))
	for _, s := range p.playlist.Tracks {
		if s.ID > 0 {
			seen[s.ID] = true
		}
	}
	var pending []int64
	pendingSeen := make(map[int64]bool, len(p.playlist.TrackIDs))
	for _, id := range p.playlist.TrackIDs {
		if id > 0 && !seen[id] && !pendingSeen[id] {
			pendingSeen[id] = true
			pending = append(pending, id)
		}
	}
	p.trackSeen = seen
	p.pendingTrackIDs = pending
	p.pendingOffset = 0
	p.moreLoading = false
	p.moreErr = ""
}

func (p *neteasePage) remainingTrackCount() int {
	if p == nil || p.pendingOffset >= len(p.pendingTrackIDs) {
		return 0
	}
	return len(p.pendingTrackIDs) - p.pendingOffset
}

func (p *neteasePage) totalTrackCount() int {
	if p == nil {
		return 0
	}
	return max(p.playlist.TrackCount, len(p.playlist.TrackIDs), len(p.playlist.Tracks))
}

// neteaseApp holds lazily initialized NetEase Cloud Music state, caches, and player.
type neteaseApp struct {
	svc netease.Service
	cfg netease.Config
	img *images

	root  neteaseRootKind
	stack []*neteasePage

	// Discover home
	discoverPlaylists []netease.Playlist
	discoverNewSongs  []netease.Song
	discoverLoaded    bool
	discoverLoading   bool
	discoverErr       string
	discoverList      ui.ListState

	// Categorized playlists
	playlistCat   string
	playlistLists map[string]*neteasePlaylistList

	// Toplists
	toplists        []netease.Playlist
	toplistsLoaded  bool
	toplistsLoading bool
	toplistsErr     string
	toplistsList    ui.ListState

	// Personal library
	minePlaylists []netease.Playlist
	mineLoaded    bool
	mineLoading   bool
	mineErr       string
	mineList      ui.ListState
	likedIDs      map[int64]bool
	likeBusy      map[int64]bool

	// Search & suggest & hot words
	searchBox     ui.Handle
	searchFieldEl ui.Element
	sugs          []string
	sugFor        string
	sugSeq        int
	suggestDelay  time.Duration
	hot           []netease.HotWord
	hotLoaded     bool
	hotLoading    bool
	hotErr        string

	// Audio player & queue & lyrics state
	player      *neteasePlayer
	lyricsOpen  bool
	queueOpen   bool
	qualityOpen bool
	volumeOpen  bool

	// Auth & QR login
	authGen        uint64
	authChecked    bool
	signedIn       bool
	account        netease.Account
	loginOpen      bool
	accountOpen    bool
	qrLoading      bool
	qrKey          string
	qrURL          string
	qrBmp          *ui.Bitmap
	qrStatus       netease.QRStatus
	qrMsg          string
	qrErr          string
	qrGen          int
	qrCancel       context.CancelFunc
	qrPollInterval time.Duration
	logoutBusy     bool
}

func newNeteaseApp(cfg netease.Config, quality netease.Quality) *neteaseApp {
	return &neteaseApp{
		cfg:           cfg,
		root:          neteaseRootDiscover,
		playlistCat:   "全部",
		playlistLists: map[string]*neteasePlaylistList{},
		likedIDs:      map[int64]bool{},
		likeBusy:      map[int64]bool{},
		suggestDelay:  neteaseSuggestDelay,
		player:        newNeteasePlayer(quality),
	}
}

func (n *neteaseApp) initImages(a *app) {
	if n == nil || n.svc == nil {
		return
	}
	svc := n.svc
	im := newImages(func(u string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		defer cancel()
		return svc.FetchImage(ctx, u)
	}, a.post)
	if a.cacheDir != "" {
		im.cacheDir = filepath.Join(a.cacheDir, "netease-covers")
	}
	im.releasePixels = a.win != nil
	n.img = im
}

func (n *neteaseApp) top() *neteasePage {
	if n == nil || len(n.stack) == 0 {
		return nil
	}
	return n.stack[len(n.stack)-1]
}

func (n *neteaseApp) catList(cat string) *neteasePlaylistList {
	if cat == "" {
		cat = "全部"
	}
	l := n.playlistLists[cat]
	if l == nil {
		l = newNeteasePlaylistList()
		n.playlistLists[cat] = l
	}
	return l
}

// neteaseEnsureActiveLoaded lazily populates the visible NetEase view on entry.
func (a *app) neteaseEnsureActiveLoaded() {
	if a.mode != modeNetease {
		return
	}
	n := a.ensureNetease()
	if n.svc == nil {
		return
	}
	a.neteaseCheckAuth()
	if !n.hotLoaded && !n.hotLoading && n.hotErr == "" {
		a.neteaseFetchHot()
	}
	if top := n.top(); top != nil {
		switch top.kind {
		case neteasePagePlaylist:
			if !top.loaded && !top.loading && top.err == "" {
				a.neteaseLoadPlaylistPage(top)
			}
		case neteasePageDaily:
			if !top.loaded && !top.loading && top.err == "" {
				a.neteaseLoadDailyPage(top)
			}
		}
		return
	}
	switch n.root {
	case neteaseRootPlaylists:
		l := n.catList(n.playlistCat)
		if !l.loaded && !l.loading && l.err == "" {
			a.neteaseFetchTopPlaylists(n.playlistCat, false)
		}
	case neteaseRootToplists:
		if !n.toplistsLoaded && !n.toplistsLoading && n.toplistsErr == "" {
			a.neteaseFetchToplists(false)
		}
	case neteaseRootMine:
		if n.signedIn && !n.mineLoaded && !n.mineLoading && n.mineErr == "" {
			a.neteaseFetchMine(false)
		}
	default:
		if !n.discoverLoaded && !n.discoverLoading && n.discoverErr == "" {
			a.neteaseFetchDiscover(false)
		}
	}
}

func (a *app) neteaseSelectRoot(root neteaseRootKind) {
	n := a.ensureNetease()
	n.lyricsOpen = false
	if len(n.stack) > 0 {
		n.stack = nil
	}
	n.root = root
	a.neteaseEnsureActiveLoaded()
}

func (a *app) neteasePop() {
	n := a.netease
	if n == nil || len(n.stack) == 0 {
		return
	}
	n.stack = n.stack[:len(n.stack)-1]
	a.neteaseEnsureActiveLoaded()
}

func (a *app) neteaseHandleEscape() bool {
	n := a.netease
	if n == nil {
		return false
	}
	if n.loginOpen {
		a.neteaseCloseLogin()
		return true
	}
	if n.accountOpen {
		n.accountOpen = false
		return true
	}
	if n.qualityOpen || n.volumeOpen {
		n.qualityOpen, n.volumeOpen = false, false
		return true
	}
	if n.queueOpen {
		n.queueOpen = false
		return true
	}
	if n.lyricsOpen {
		n.lyricsOpen = false
		return true
	}
	if len(n.stack) > 0 {
		a.neteasePop()
		return true
	}
	return false
}

func (a *app) neteaseFetchHot() {
	n := a.netease
	if n == nil || n.svc == nil || n.hotLoading {
		return
	}
	n.hotLoading = true
	n.hotErr = ""
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		words, err := svc.HotSearch(ctx)
		cancel()
		a.post(func() {
			if a.netease != n {
				return
			}
			n.hotLoading = false
			if err != nil {
				n.hotErr = err.Error()
				return
			}
			n.hot = words
			n.hotLoaded = true
		})
	}()
}

func (a *app) neteaseSuggest() {
	n := a.netease
	if n == nil || n.svc == nil {
		return
	}
	q := strings.TrimSpace(a.query)
	n.sugSeq++
	seq := n.sugSeq
	if q == "" {
		n.sugs, n.sugFor = nil, ""
		return
	}
	delay := n.suggestDelay
	svc := n.svc
	go func() {
		if delay > 0 {
			time.Sleep(delay)
		}
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		words, err := svc.SearchSuggest(ctx, q)
		cancel()
		if err != nil {
			return
		}
		a.post(func() {
			if a.netease != n || n.sugSeq != seq || strings.TrimSpace(a.query) != q {
				return
			}
			n.sugs = words
			n.sugFor = q
		})
	}()
}

func (a *app) neteaseFetchDiscover(refresh bool) {
	n := a.netease
	if n == nil || n.svc == nil || n.discoverLoading {
		return
	}
	if refresh {
		n.discoverLoaded = false
	}
	n.discoverLoading = true
	n.discoverErr = ""
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		defer cancel()
		pls, perr := svc.PersonalizedPlaylists(ctx, 18)
		songs, serr := svc.PersonalizedNewSongs(ctx, 12)
		a.post(func() {
			if a.netease != n {
				return
			}
			n.discoverLoading = false
			if perr != nil && serr != nil {
				n.discoverErr = perr.Error()
				return
			}
			if perr == nil {
				n.discoverPlaylists = pls
			}
			if serr == nil {
				n.discoverNewSongs = songs
			}
			n.discoverLoaded = true
		})
	}()
}

func (a *app) neteaseSelectPlaylistCat(cat string) {
	n := a.ensureNetease()
	if cat == "" {
		cat = "全部"
	}
	n.playlistCat = cat
	l := n.catList(cat)
	if !l.loaded && !l.loading {
		a.neteaseFetchTopPlaylists(cat, false)
	}
}

func (a *app) neteaseFetchTopPlaylists(cat string, refresh bool) {
	n := a.netease
	if n == nil || n.svc == nil {
		return
	}
	l := n.catList(cat)
	if l.loading {
		return
	}
	if refresh {
		l.reset()
	}
	if !l.hasMore {
		return
	}
	l.loading = true
	l.err = ""
	gen := l.gen
	offset := l.offset
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		items, more, err := svc.TopPlaylists(ctx, cat, offset, 24)
		cancel()
		a.post(func() {
			if a.netease != n || l.gen != gen {
				return
			}
			l.loading = false
			if err != nil {
				l.err = err.Error()
				return
			}
			added := l.appendUnique(items)
			l.offset += len(items)
			l.hasMore = more && added > 0
			l.loaded = true
		})
	}()
}

func (a *app) neteaseFetchToplists(refresh bool) {
	n := a.netease
	if n == nil || n.svc == nil || n.toplistsLoading {
		return
	}
	if refresh {
		n.toplistsLoaded = false
	}
	n.toplistsLoading = true
	n.toplistsErr = ""
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		items, err := svc.Toplists(ctx)
		cancel()
		a.post(func() {
			if a.netease != n {
				return
			}
			n.toplistsLoading = false
			if err != nil {
				n.toplistsErr = err.Error()
				return
			}
			n.toplists = items
			n.toplistsLoaded = true
		})
	}()
}

func (a *app) neteaseFetchMine(refresh bool) {
	n := a.netease
	if n == nil || n.svc == nil || !n.signedIn || n.mineLoading {
		return
	}
	if refresh {
		n.mineLoaded = false
	}
	n.mineLoading = true
	n.mineErr = ""
	gen := n.authGen
	uid := n.account.UserID
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		defer cancel()
		pls, err := svc.UserPlaylists(ctx, uid)
		likes, lerr := svc.LikeList(ctx, uid)
		a.post(func() {
			if a.netease != n || n.authGen != gen || !n.signedIn || n.account.UserID != uid {
				return
			}
			n.mineLoading = false
			if err != nil {
				n.mineErr = err.Error()
				return
			}
			n.minePlaylists = pls
			if lerr == nil && likes != nil {
				n.likedIDs = likes
			}
			n.mineLoaded = true
		})
	}()
}

func (a *app) neteaseOpenPlaylist(pl netease.Playlist) {
	n := a.ensureNetease()
	n.lyricsOpen = false
	page := &neteasePage{
		kind:       neteasePagePlaylist,
		title:      pl.Name,
		playlistID: pl.ID,
		playlist:   pl,
	}
	n.stack = append(n.stack, page)
	a.neteaseLoadPlaylistPage(page)
}

func (a *app) neteaseLoadPlaylistPage(p *neteasePage) {
	n := a.netease
	if n == nil || n.svc == nil || p == nil || p.loading {
		return
	}
	p.loading = true
	p.err = ""
	p.moreLoading = false
	p.moreErr = ""
	p.gen++
	gen := p.gen
	id := p.playlistID
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		detail, err := svc.PlaylistDetail(ctx, id)
		cancel()
		a.post(func() {
			if a.netease != n || p.gen != gen {
				return
			}
			p.loading = false
			if err != nil {
				p.err = err.Error()
				return
			}
			p.playlist = detail
			if detail.Name != "" {
				p.title = detail.Name
			}
			p.initTrackPagination()
			p.loaded = true
		})
	}()
}

// neteaseLoadMorePlaylistTracks fetches the next batch of remaining TrackIDs
// for large playlists (e.g. >200 tracks) via SongDetail on demand.
func (a *app) neteaseLoadMorePlaylistTracks(p *neteasePage) {
	n := a.netease
	if n == nil || n.svc == nil || p == nil || p.kind != neteasePagePlaylist || p.loading || p.moreLoading {
		return
	}
	if p.pendingOffset >= len(p.pendingTrackIDs) {
		return
	}
	start := p.pendingOffset
	end := min(start+neteasePlaylistMoreBatch, len(p.pendingTrackIDs))
	batch := append([]int64(nil), p.pendingTrackIDs[start:end]...)
	p.moreLoading = true
	p.moreErr = ""
	gen := p.gen
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		extra, err := svc.SongDetail(ctx, batch)
		cancel()
		a.post(func() {
			if a.netease != n || p.gen != gen || p.pendingOffset != start {
				return
			}
			p.moreLoading = false
			if err != nil {
				p.moreErr = err.Error()
				return
			}
			if p.trackSeen == nil {
				p.trackSeen = make(map[int64]bool, len(p.playlist.Tracks))
				for _, s := range p.playlist.Tracks {
					if s.ID > 0 {
						p.trackSeen[s.ID] = true
					}
				}
			}
			for _, s := range extra {
				if s.ID > 0 {
					if p.trackSeen[s.ID] {
						continue
					}
					p.trackSeen[s.ID] = true
				}
				p.playlist.Tracks = append(p.playlist.Tracks, s)
			}
			p.pendingOffset = end
			if len(p.playlist.Tracks) > p.playlist.TrackCount {
				p.playlist.TrackCount = len(p.playlist.Tracks)
			}
		})
	}()
}

func (a *app) neteaseOpenDailyRecommend() {
	n := a.ensureNetease()
	if !n.signedIn {
		a.neteaseOpenLogin()
		return
	}
	n.lyricsOpen = false
	page := &neteasePage{
		kind:  neteasePageDaily,
		title: "每日歌曲推荐",
		playlist: netease.Playlist{
			Name:        "每日歌曲推荐",
			Description: "根据你的音乐口味每日更新",
		},
	}
	n.stack = append(n.stack, page)
	a.neteaseLoadDailyPage(page)
}

func (a *app) neteaseLoadDailyPage(p *neteasePage) {
	n := a.netease
	if n == nil || n.svc == nil || p == nil || p.loading {
		return
	}
	p.loading = true
	p.err = ""
	p.gen++
	gen := p.gen
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		songs, err := svc.DailyRecommend(ctx)
		cancel()
		a.post(func() {
			if a.netease != n || p.gen != gen {
				return
			}
			p.loading = false
			if err != nil {
				p.err = err.Error()
				return
			}
			p.playlist.Tracks = songs
			p.playlist.TrackCount = len(songs)
			if len(songs) > 0 && p.playlist.CoverURL == "" {
				p.playlist.CoverURL = songs[0].CoverURL
			}
			p.loaded = true
		})
	}()
}

func (a *app) neteaseSearch(raw string) {
	q := strings.TrimSpace(raw)
	if q == "" {
		return
	}
	n := a.ensureNetease()
	n.lyricsOpen = false
	a.query = q
	n.sugs, n.sugFor = nil, ""
	if a.hub != nil {
		a.hub.RecordSearch(q, hub.Netease)
	}
	if top := n.top(); top != nil && top.kind == neteasePageSearch && top.query == q {
		top.songResults.reset()
		top.playlistResults.reset()
		a.neteaseFetchSearch(top)
		return
	}
	page := &neteasePage{
		kind:            neteasePageSearch,
		title:           "搜索：" + q,
		query:           q,
		songResults:     newNeteaseSongList(),
		playlistResults: newNeteasePlaylistList(),
	}
	n.stack = append(n.stack, page)
	a.neteaseFetchSearch(page)
}

func (a *app) neteaseFetchSearch(p *neteasePage) {
	n := a.netease
	if n == nil || n.svc == nil || p == nil {
		return
	}
	if p.searchTab == 1 {
		l := p.playlistResults
		if l.loading || !l.hasMore {
			return
		}
		l.loading = true
		l.err = ""
		gen := l.gen
		offset := l.offset
		q := p.query
		svc := n.svc
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
			items, more, err := svc.SearchPlaylists(ctx, q, offset, 20)
			cancel()
			a.post(func() {
				if a.netease != n || l.gen != gen {
					return
				}
				l.loading = false
				if err != nil {
					l.err = err.Error()
					return
				}
				added := l.appendUnique(items)
				l.offset += len(items)
				l.hasMore = more && added > 0
				l.loaded = true
			})
		}()
		return
	}
	l := p.songResults
	if l.loading || !l.hasMore {
		return
	}
	l.loading = true
	l.err = ""
	gen := l.gen
	offset := l.offset
	q := p.query
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		items, more, err := svc.SearchSongs(ctx, q, offset, 30)
		cancel()
		a.post(func() {
			if a.netease != n || l.gen != gen {
				return
			}
			l.loading = false
			if err != nil {
				l.err = err.Error()
				return
			}
			added := l.appendUnique(items)
			l.offset += len(items)
			l.hasMore = more && added > 0
			l.loaded = true
		})
	}()
}

func (a *app) neteaseToggleLike(song netease.Song) {
	n := a.ensureNetease()
	if n.svc == nil || song.ID <= 0 {
		return
	}
	if !n.signedIn {
		a.neteaseOpenLogin()
		return
	}
	if n.likeBusy[song.ID] {
		return
	}
	want := !n.likedIDs[song.ID]
	n.likedIDs[song.ID] = want
	n.likeBusy[song.ID] = true
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		err := svc.LikeSong(ctx, song.ID, want)
		cancel()
		a.post(func() {
			if a.netease != n {
				return
			}
			delete(n.likeBusy, song.ID)
			if err != nil {
				n.likedIDs[song.ID] = !want
				a.toast = "红心操作失败：" + err.Error()
				return
			}
			a.toast = onOff(want, "已添加到我喜欢的音乐", "已取消喜欢")
		})
	}()
}

func neteaseFormatCount(n int64) string {
	switch {
	case n >= 100000000:
		return fmt.Sprintf("%.1f亿", float64(n)/100000000)
	case n >= 10000:
		return fmt.Sprintf("%.1f万", float64(n)/10000)
	case n > 0:
		return fmt.Sprintf("%d", n)
	default:
		return ""
	}
}

func neteaseFormatDuration(d time.Duration) string {
	if d <= 0 {
		return "00:00"
	}
	total := int(d.Seconds())
	m, s := total/60, total%60
	return fmt.Sprintf("%02d:%02d", m, s)
}
