package app

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hub"
	"douyin/internal/media"
	"douyin/internal/netease"
)

type fakeNeteaseAudio struct {
	mu           sync.Mutex
	playing      bool
	pos          time.Duration
	dur          time.Duration
	loop         bool
	ended        bool
	muted        bool
	vol          float64
	loudnessNorm bool
	closed       bool
	onEnd        func()
	seeks        []time.Duration
}

func (f *fakeNeteaseAudio) Play() {
	f.mu.Lock()
	f.playing = true
	f.ended = false
	f.mu.Unlock()
}

func (f *fakeNeteaseAudio) Pause() {
	f.mu.Lock()
	f.playing = false
	f.mu.Unlock()
}

func (f *fakeNeteaseAudio) Playing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.playing && !f.closed
}

func (f *fakeNeteaseAudio) Seek(d time.Duration) {
	f.mu.Lock()
	f.pos = d
	f.ended = false
	f.seeks = append(f.seeks, d)
	f.mu.Unlock()
}

func (f *fakeNeteaseAudio) SetLoop(loop bool) {
	f.mu.Lock()
	f.loop = loop
	f.mu.Unlock()
}

func (f *fakeNeteaseAudio) OnEnd(fn func()) {
	f.mu.Lock()
	f.onEnd = fn
	f.mu.Unlock()
}

func (f *fakeNeteaseAudio) Ended() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ended
}

func (f *fakeNeteaseAudio) SetMuted(m bool) {
	f.mu.Lock()
	f.muted = m
	f.mu.Unlock()
}

func (f *fakeNeteaseAudio) SetVolume(v float64) {
	f.mu.Lock()
	f.vol = v
	f.mu.Unlock()
}

func (f *fakeNeteaseAudio) SetLoudnessNorm(on bool) {
	f.mu.Lock()
	f.loudnessNorm = on
	f.mu.Unlock()
}

func (f *fakeNeteaseAudio) Position() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pos
}

func (f *fakeNeteaseAudio) Duration() time.Duration {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dur
}

func (f *fakeNeteaseAudio) Err() error { return nil }

func (f *fakeNeteaseAudio) Close() {
	f.mu.Lock()
	f.closed = true
	f.playing = false
	f.mu.Unlock()
}

func (f *fakeNeteaseAudio) triggerEnd() {
	f.mu.Lock()
	f.playing = false
	f.ended = true
	cb := f.onEnd
	f.mu.Unlock()
	if cb != nil {
		cb()
	}
}

type stubNeteaseService struct {
	mu       sync.Mutex
	loggedIn bool
	account  netease.Account

	playlists []netease.Playlist
	newSongs  []netease.Song
	toplists  []netease.Playlist
	detail    map[int64]netease.Playlist
	songURLs  map[int64]netease.SongURL
	lyrics    map[int64][]netease.LyricLine
	hots      []netease.HotWord
	sugs      []string
	mine      []netease.Playlist
	daily     []netease.Song
	likes     map[int64]bool
	pollStep  int

	failErr       error
	discoverCalls atomic.Int32
	hotCalls      atomic.Int32
	topCalls      atomic.Int32
	toplistCalls  atomic.Int32
}

func defaultStubNetease() *stubNeteaseService {
	s1 := netease.Song{
		ID: 1001, Name: "晴天", Artists: []string{"周杰伦"},
		Album: "叶惠美", Duration: 4*time.Minute + 29*time.Second,
	}
	s2 := netease.Song{
		ID: 1002, Name: "夜曲", Artists: []string{"周杰伦"},
		Album: "十一月的萧邦", Duration: 3*time.Minute + 46*time.Second, Fee: 1,
	}
	pl := netease.Playlist{
		ID: 5001, Name: "华语经典夜曲", Creator: "云村编辑",
		PlayCount: 256000, TrackCount: 2, Tracks: []netease.Song{s1, s2},
	}
	top := netease.Playlist{
		ID: 19723756, Name: "飙升榜", UpdateFreq: "每天更新",
		TrackPreview: []string{"晴天 - 周杰伦", "夜曲 - 周杰伦"},
		Tracks:       []netease.Song{s1, s2},
	}
	return &stubNeteaseService{
		playlists: []netease.Playlist{pl},
		newSongs:  []netease.Song{s1, s2},
		toplists:  []netease.Playlist{top},
		detail:    map[int64]netease.Playlist{5001: pl, 19723756: top},
		songURLs: map[int64]netease.SongURL{
			1001: {ID: 1001, URL: "https://cdn.example/1001.mp3", Bitrate: 320000, Type: "mp3", Duration: s1.Duration},
			1002: {ID: 1002, URL: "https://cdn.example/1002.mp3", Bitrate: 128000, Type: "mp3", Duration: s2.Duration, FreeTrial: true},
		},
		lyrics: map[int64][]netease.LyricLine{
			1001: {
				{Time: 0, Text: "故事的小黄花", Trans: "Little yellow flower"},
				{Time: 10 * time.Second, Text: "从出生那年就飘着", Trans: "Floating since birth"},
			},
			1002: {
				{Time: 0, Text: "一群嗜血的蚂蚁"},
			},
		},
		hots:  []netease.HotWord{{Keyword: "周杰伦"}, {Keyword: "晴天"}},
		sugs:  []string{"晴天 周杰伦"},
		mine:  []netease.Playlist{pl},
		daily: []netease.Song{s1, s2},
		likes: map[int64]bool{1001: true},
	}
}

func (s *stubNeteaseService) LoggedIn() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loggedIn
}

func (s *stubNeteaseService) CurrentAccount() netease.Account {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.account
}

func (s *stubNeteaseService) AccountInfo(context.Context) (netease.Account, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.account, s.loggedIn, nil
}

func (s *stubNeteaseService) QRGenerate(context.Context) (netease.QRCode, error) {
	return netease.QRCode{Key: "stub-qr-key", URL: "https://music.163.com/login?codekey=stub-qr-key"}, nil
}

func (s *stubNeteaseService) QRPoll(context.Context, string) (netease.QRPollResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pollStep++
	if s.pollStep == 1 {
		return netease.QRPollResult{Status: netease.QRScanned, Message: "待确认"}, nil
	}
	s.loggedIn = true
	s.account = netease.Account{UserID: 888, Nickname: "黑胶听友", VIPType: 11}
	return netease.QRPollResult{Status: netease.QRConfirmed, Account: s.account}, nil
}

func (s *stubNeteaseService) Logout(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loggedIn = false
	s.account = netease.Account{}
	return nil
}

func (s *stubNeteaseService) PersonalizedPlaylists(context.Context, int) ([]netease.Playlist, error) {
	s.discoverCalls.Add(1)
	s.mu.Lock()
	err := s.failErr
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.playlists, nil
}

func (s *stubNeteaseService) PersonalizedNewSongs(context.Context, int) ([]netease.Song, error) {
	s.mu.Lock()
	err := s.failErr
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.newSongs, nil
}

func (s *stubNeteaseService) TopPlaylists(context.Context, string, int, int) ([]netease.Playlist, bool, error) {
	s.topCalls.Add(1)
	s.mu.Lock()
	err := s.failErr
	s.mu.Unlock()
	if err != nil {
		return nil, false, err
	}
	return s.playlists, false, nil
}

func (s *stubNeteaseService) Toplists(context.Context) ([]netease.Playlist, error) {
	s.toplistCalls.Add(1)
	s.mu.Lock()
	err := s.failErr
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.toplists, nil
}

func (s *stubNeteaseService) PlaylistDetail(_ context.Context, id int64) (netease.Playlist, error) {
	return s.detail[id], nil
}

func (s *stubNeteaseService) SongDetail(context.Context, []int64) ([]netease.Song, error) {
	return s.newSongs, nil
}

func (s *stubNeteaseService) SongURL(_ context.Context, id int64, _ netease.Quality) (netease.SongURL, error) {
	return s.songURLs[id], nil
}

func (s *stubNeteaseService) SongLyric(_ context.Context, id int64) ([]netease.LyricLine, error) {
	return s.lyrics[id], nil
}

func (s *stubNeteaseService) SearchSongs(context.Context, string, int, int) ([]netease.Song, bool, error) {
	return s.newSongs, false, nil
}

func (s *stubNeteaseService) SearchPlaylists(context.Context, string, int, int) ([]netease.Playlist, bool, error) {
	return s.playlists, false, nil
}

func (s *stubNeteaseService) HotSearch(context.Context) ([]netease.HotWord, error) {
	s.hotCalls.Add(1)
	s.mu.Lock()
	err := s.failErr
	s.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return s.hots, nil
}

func (s *stubNeteaseService) SearchSuggest(context.Context, string) ([]string, error) {
	return s.sugs, nil
}

func (s *stubNeteaseService) UserPlaylists(context.Context, int64) ([]netease.Playlist, error) {
	return s.mine, nil
}

func (s *stubNeteaseService) DailyRecommend(context.Context) ([]netease.Song, error) {
	return s.daily, nil
}

func (s *stubNeteaseService) LikeList(context.Context, int64) (map[int64]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := make(map[int64]bool, len(s.likes))
	for k, v := range s.likes {
		cp[k] = v
	}
	return cp, nil
}

func (s *stubNeteaseService) LikeSong(_ context.Context, id int64, like bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if like {
		s.likes[id] = true
	} else {
		delete(s.likes, id)
	}
	return nil
}

func (s *stubNeteaseService) FetchImage(context.Context, string) ([]byte, error) {
	return nil, nil
}

func (s *stubNeteaseService) MediaOptions() media.StreamOptions {
	return media.StreamOptions{}
}

func newNeteaseTestApp(t *testing.T, svc *stubNeteaseService) (*app, *ui.Tester, *[]*fakeNeteaseAudio) {
	t.Helper()
	var opened []*fakeNeteaseAudio
	var mu sync.Mutex
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		posted:       make(chan func(), 128),
		settingsFile: settingsPath,
		volume:       0.8,
		newNeteaseService: func(netease.Config) netease.Service {
			return svc
		},
		openNeteaseTrack: func(_ context.Context, _ string, _ media.StreamOptions) (neteaseAudioPlayer, error) {
			fa := &fakeNeteaseAudio{dur: 4 * time.Minute}
			mu.Lock()
			opened = append(opened, fa)
			mu.Unlock()
			return fa, nil
		},
	})
	a.openHubLog()
	tt := newTester(a)
	return a, tt, &opened
}

func TestNeteaseModeSwitchAndSettingsPersistence(t *testing.T) {
	svc := defaultStubNetease()
	initCalls := 0
	settingsPath := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{
		pages:        []*page{stub("推荐", 1)},
		settingsFile: settingsPath,
		newNeteaseService: func(netease.Config) netease.Service {
			initCalls++
			return svc
		},
	})
	tt := newTester(a)
	tt.Frame()
	if a.netease != nil || initCalls != 0 {
		t.Fatalf("expected lazy netease init in Douyin mode, got initCalls=%d", initCalls)
	}

	// Mode menu switches into NetEase Cloud Music mode.
	a.switchMode(modeNetease)
	tt.Frame()
	if a.mode != modeNetease || a.windowTitle() != "Jvideo · 网易云" || a.brandLogo() != neteaseLogo {
		t.Fatalf("mode=%v title=%q logo=%v", a.mode, a.windowTitle(), a.brandLogo())
	}
	if p := paletteFor(false, modeNetease); p.accent != neteaseAccent {
		t.Fatalf("modeNetease accent = %v, want %v", p.accent, neteaseAccent)
	}
	if initCalls != 1 {
		t.Fatalf("initCalls = %d, want 1", initCalls)
	}

	a.neteaseSetQuality(netease.QualityLossless)
	a.saveSettings()
	reloaded := &app{}
	reloaded.loadSettings(settingsPath)
	if reloaded.mode != modeNetease || reloaded.neteaseQuality != netease.QualityLossless {
		t.Fatalf("reloaded mode=%v quality=%v", reloaded.mode, reloaded.neteaseQuality)
	}
}

func TestNeteaseBrowsePlaybackLyricsQueueAndSuspend(t *testing.T) {
	svc := defaultStubNetease()
	a, tt, opened := newNeteaseTestApp(t, svc)
	a.switchMode(modeNetease)
	tt.Frame()

	waitUntil(t, a, tt, "discover loaded", func() bool {
		return a.netease != nil && a.netease.discoverLoaded && a.netease.hotLoaded
	})

	if !tt.HasText("华语经典夜曲") || !tt.HasText("晴天") {
		t.Fatalf("discover view missing expected content: %q", tt.Texts())
	}

	// Open playlist detail and verify tracks render.
	a.neteaseOpenPlaylist(svc.playlists[0])
	tt.Frame()
	waitUntil(t, a, tt, "playlist detail loaded", func() bool {
		return a.netease.top() != nil && a.netease.top().loaded
	})
	if !tt.HasText("播放全部") || !tt.HasText("夜曲") {
		t.Fatalf("playlist detail missing expected tracks: %q", tt.Texts())
	}

	// Play queue from track 0 ("晴天").
	a.neteasePlayQueue(svc.newSongs, 0)
	waitUntil(t, a, tt, "track 0 opened and playing", func() bool {
		return a.netease.player.audio != nil && !a.netease.player.loading && len(a.netease.player.lyrics) == 2
	})
	if !a.neteasePlaying() {
		t.Fatal("expected audio playing")
	}
	firstAudio := (*opened)[0]
	if firstAudio.vol <= 0 || firstAudio.muted {
		t.Fatalf("unexpected volume=%v muted=%v", firstAudio.vol, firstAudio.muted)
	}

	// Toggle pause with Space, seek +5s, then resume.
	a.neteaseTogglePlay()
	if a.neteasePlaying() {
		t.Fatal("expected paused after toggle")
	}
	a.neteaseSeekRelative(12 * time.Second)
	if firstAudio.Position() != 12*time.Second {
		t.Fatalf("position after seek = %v, want 12s", firstAudio.Position())
	}
	a.neteaseTogglePlay()
	if !a.neteasePlaying() {
		t.Fatal("expected playing after resume")
	}

	// Open Lyrics overlay and Queue drawer and verify they render cleanly.
	a.netease.lyricsOpen = true
	tt.Frame()
	if !tt.HasText("从出生那年就飘着") || !tt.HasText("Floating since birth") {
		t.Fatalf("lyrics overlay missing bilingual lines: %q", tt.Texts())
	}
	a.netease.queueOpen = true
	tt.Frame()
	if !tt.HasText("播放列表") {
		t.Fatalf("queue drawer missing header: %q", tt.Texts())
	}

	// Escape closes queue first, then lyrics, then pops playlist page.
	a.escape()
	if a.netease.queueOpen || !a.netease.lyricsOpen {
		t.Fatalf("first escape should close queue only: queue=%v lyrics=%v", a.netease.queueOpen, a.netease.lyricsOpen)
	}
	a.escape()
	if a.netease.lyricsOpen || len(a.netease.stack) == 0 {
		t.Fatalf("second escape should close lyrics only: lyrics=%v stack=%d", a.netease.lyricsOpen, len(a.netease.stack))
	}

	// Auto-advance when track ends in list-loop mode.
	firstAudio.triggerEnd()
	waitUntil(t, a, tt, "advanced to track 1", func() bool {
		return a.netease.player.queueIdx == 1 && a.netease.player.current.ID == 1002 && a.netease.player.audio != nil && !a.netease.player.loading
	})
	if !firstAudio.closed {
		t.Fatal("expected previous audio to be closed on advance")
	}

	// Cycle play mode to single-loop and verify SetLoop(true).
	a.neteaseCyclePlayMode()
	if a.netease.player.playMode != neteaseModeSingleLoop {
		t.Fatalf("playMode = %v, want single loop", a.netease.player.playMode)
	}
	secondAudio := (*opened)[1]
	if !secondAudio.loop {
		t.Fatal("expected SetLoop(true) in single-loop mode")
	}

	// Switch to Douyin mode -> audio must pause cleanly.
	a.switchMode(modeDouyin)
	if secondAudio.Playing() {
		t.Fatal("expected NetEase audio paused on mode switch")
	}

	// Check Playlists & Toplists & Search views render cleanly.
	a.switchMode(modeNetease)
	a.neteaseSelectRoot(neteaseRootPlaylists)
	tt.Frame()
	waitUntil(t, a, tt, "playlists cat loaded", func() bool { return a.netease.catList("全部").loaded })
	a.neteaseSelectRoot(neteaseRootToplists)
	tt.Frame()
	waitUntil(t, a, tt, "toplists loaded", func() bool { return a.netease.toplistsLoaded })
	if !tt.HasText("飙升榜") {
		t.Fatalf("toplists missing 飙升榜: %q", tt.Texts())
	}
	a.neteaseSearch("晴天")
	tt.Frame()
	waitUntil(t, a, tt, "search loaded", func() bool { return a.netease.top().songResults.loaded })
	if !tt.HasText("晴天") {
		t.Fatalf("search missing 晴天: %q", tt.Texts())
	}

	// Close cleans up active audio.
	a.neteaseClose()
	if !secondAudio.closed {
		t.Fatal("expected audio closed on neteaseClose")
	}
}

func TestNeteaseQRLoginMineAndHubIntegration(t *testing.T) {
	svc := defaultStubNetease()
	a, tt, _ := newNeteaseTestApp(t, svc)
	a.switchMode(modeNetease)
	a.netease.qrPollInterval = 10 * time.Millisecond
	tt.Frame()

	// Open QR login modal and let stub poll progress Scanned -> Confirmed.
	a.neteaseOpenLogin()
	tt.Frame()
	waitUntil(t, a, tt, "QR login confirmed", func() bool {
		return a.netease.signedIn && !a.netease.loginOpen && a.netease.account.Nickname == "黑胶听友"
	})

	// Switch to Mine root and verify playlists loaded.
	a.neteaseSelectRoot(neteaseRootMine)
	tt.Frame()
	waitUntil(t, a, tt, "mine loaded", func() bool { return a.netease.mineLoaded })
	if !tt.HasText("华语经典夜曲") {
		t.Fatalf("mine view missing playlist: %q", tt.Texts())
	}

	// Cross-mode hub search & open item from hub switches to NetEase and plays.
	a.switchMode(modeDouyin)
	a.hubOpenItem(hub.Item{Source: hub.Netease, ID: "1001", Title: "晴天", Author: "周杰伦"})
	waitUntil(t, a, tt, "hub opened netease track", func() bool {
		return a.mode == modeNetease && a.netease.player.current != nil && a.netease.player.current.ID == 1001 && a.netease.player.audio != nil
	})
}

func TestNeteaseQualityChangeKeepsPauseAndPosition(t *testing.T) {
	svc := defaultStubNetease()
	a, tt, opened := newNeteaseTestApp(t, svc)
	defer a.neteaseClose()
	a.switchMode(modeNetease)
	a.neteasePlayQueue(svc.newSongs, 0)
	waitUntil(t, a, tt, "first track playing", a.neteasePlaying)
	a.neteaseTogglePlay()
	at := 12 * time.Second
	a.neteaseSeek(at)
	a.neteaseSetQuality(netease.QualityLossless)
	waitUntil(t, a, tt, "track reopened with new quality", func() bool {
		return a.netease.player.audio != nil && len(*opened) == 2
	})
	if got := a.neteasePosition(); got != at || a.neteasePlaying() {
		t.Fatalf("quality change should keep track paused at %v, position=%v playing=%v", at, got, a.neteasePlaying())
	}
	a.neteaseSetQuality(netease.QualityExHigh)
	a.neteaseTogglePlay()
	waitUntil(t, a, tt, "play request during reload takes effect", a.neteasePlaying)
	if got := a.neteasePosition(); got != at {
		t.Fatalf("expected playback at %v, got %v", at, got)
	}
	a.neteaseClearQueue()
	if pos, dur := a.neteasePosition(), a.neteaseDuration(); pos != 0 || dur != 0 {
		t.Fatalf("cleared queue still reports position=%v duration=%v", pos, dur)
	}
	a.neteasePlayQueue(svc.newSongs[:1], 0)
	waitUntil(t, a, tt, "lyrics reload when replaying the same track", func() bool {
		return a.neteasePlaying() && len(a.netease.player.lyrics) == 2
	})
	a.neteaseRemoveFromQueue(0)
	a.neteasePlayQueue(svc.newSongs[:1], 0)
	waitUntil(t, a, tt, "lyrics reload after removing the last track", func() bool {
		return a.neteasePlaying() && len(a.netease.player.lyrics) == 2
	})
}

func TestNeteaseTrayHibernateKeepsPosition(t *testing.T) {
	svc := defaultStubNetease()
	a, tt, opened := newNeteaseTestApp(t, svc)
	a.switchMode(modeNetease)
	a.neteasePlayQueue(svc.newSongs, 0)
	waitUntil(t, a, tt, "track playing", a.neteasePlaying)
	a.neteaseSeek(42 * time.Second)

	a.toggleBossHide()
	first := (*opened)[0]
	if !a.inTray || a.neteasePlaying() || a.netease.player.audio != nil || first.Playing() {
		t.Fatalf("boss key did not stop the music: inTray=%v audio=%v", a.inTray, a.netease.player.audio)
	}

	a.toggleBossHide()
	if a.inTray || a.neteasePlaying() || a.neteasePosition() != 42*time.Second {
		t.Fatalf("after restore: inTray=%v pos=%v", a.inTray, a.neteasePosition())
	}
	a.neteaseTogglePlay()
	waitUntil(t, a, tt, "track resumed", a.neteasePlaying)
	if pos := a.neteasePosition(); pos != 42*time.Second {
		t.Fatalf("resumed at %v, want 42s", pos)
	}
}

// Offline failures in NetEase mode must record their error and stop; rendering
// further frames must not loop requests on every frame, while clicking 重试
// explicitly retries once.
func TestNeteaseOfflineDoesNotRetryEveryFrame(t *testing.T) {
	svc := defaultStubNetease()
	svc.failErr = errors.New("network unreachable")
	a, tt, _ := newNeteaseTestApp(t, svc)
	a.switchMode(modeNetease)
	tt.Frame()

	waitUntil(t, a, tt, "discover and hot errors recorded", func() bool {
		return !a.netease.discoverLoading && a.netease.discoverErr != "" &&
			!a.netease.hotLoading && a.netease.hotErr != ""
	})
	drainPosted := func() {
		for {
			select {
			case fn := <-a.posted:
				fn()
			default:
				return
			}
		}
	}
	for range 5 {
		tt.Frame()
		drainPosted()
	}
	if got := svc.discoverCalls.Load(); got != 1 {
		t.Fatalf("discoverCalls = %d after 5 frames, want 1", got)
	}
	if got := svc.hotCalls.Load(); got != 1 {
		t.Fatalf("hotCalls = %d after 5 frames, want 1", got)
	}

	// Switching to Playlists / Toplists also stops after one failed attempt.
	a.neteaseSelectRoot(neteaseRootPlaylists)
	tt.Frame()
	waitUntil(t, a, tt, "playlists error recorded", func() bool {
		l := a.netease.catList("全部")
		return !l.loading && l.err != ""
	})
	for range 5 {
		tt.Frame()
		drainPosted()
	}
	if got := svc.topCalls.Load(); got != 1 {
		t.Fatalf("topCalls = %d after 5 frames, want 1", got)
	}

	a.neteaseSelectRoot(neteaseRootToplists)
	tt.Frame()
	waitUntil(t, a, tt, "toplists error recorded", func() bool {
		return !a.netease.toplistsLoading && a.netease.toplistsErr != ""
	})
	for range 5 {
		tt.Frame()
		drainPosted()
	}
	if got := svc.toplistCalls.Load(); got != 1 {
		t.Fatalf("toplistCalls = %d after 5 frames, want 1", got)
	}

	// Clearing the network error and clicking 重试 recovers cleanly.
	svc.mu.Lock()
	svc.failErr = nil
	svc.mu.Unlock()
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("click 重试: %v", err)
	}
	waitUntil(t, a, tt, "toplists recovered", func() bool {
		return a.netease.toplistsLoaded && a.netease.toplistsErr == ""
	})
}
