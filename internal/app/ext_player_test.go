package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/hg"
	"douyin/internal/media"
)

func TestSplitArgsAndBuildExternalPlayerArgs(t *testing.T) {
	t.Parallel()
	got := splitArgs(`--vo=gpu-next --glsl-shaders="a b.glsl" --vf=scale`)
	want := []string{"--vo=gpu-next", "--glsl-shaders=a b.glsl", "--vf=scale"}
	if !slices.Equal(got, want) {
		t.Fatalf("splitArgs = %#v, want %#v", got, want)
	}

	mpv := externalPlayer{ID: "mpv", Name: "mpv", Path: "/usr/bin/mpv", Args: []string{"--start=65", "--audio-file=http://127.0.0.1:9999/a"}}
	bin, args, err := buildExternalPlayerArgs(mpv, "http://127.0.0.1:9999/v", "我的短剧 第 1 集", nil)
	if err != nil || bin != "/usr/bin/mpv" || !slices.Contains(args, "--force-media-title=我的短剧 第 1 集") || !slices.Contains(args, "--start=65") || args[len(args)-1] != "http://127.0.0.1:9999/v" {
		t.Fatalf("mpv = (%q, %#v, %v)", bin, args, err)
	}

	pot := externalPlayer{ID: "potplayer", Name: "PotPlayer", Path: `C:\PotPlayer.exe`, Args: []string{"/seek=00:01:05"}}
	_, potArgs, err := buildExternalPlayerArgs(pot, "http://127.0.0.1:9999/v", "标题", nil)
	if err != nil || !slices.Equal(potArgs, []string{"http://127.0.0.1:9999/v", "/seek=00:01:05"}) {
		t.Fatalf("potplayer = (%#v, %v)", potArgs, err)
	}

	vlc := externalPlayer{ID: "vlc", Name: "VLC", Path: "/usr/bin/vlc", Args: []string{"--start-time=65"}}
	_, vlcArgs, err := buildExternalPlayerArgs(vlc, "http://127.0.0.1:9999/v", "标题", nil)
	if err != nil || !slices.Contains(vlcArgs, "--meta-title=标题") || !slices.Contains(vlcArgs, "--start-time=65") {
		t.Fatalf("vlc = (%#v, %v)", vlcArgs, err)
	}
}

// #185: 红果's 外部播放 opens the episode in mpv at the current position with
// configured launch args (including the preset from 设置 → 通用), pauses the
// built-in player, and serves decrypted bytes over localhost.
func TestHGHandoffOpensTheEpisodeInMpv(t *testing.T) {
	const payload = "fake-mp4-bytes-for-mpv"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, payload)
	}))
	defer srv.Close()

	svc := &playerStubHGService{
		resolveFn: func(_ context.Context, epID string) (hg.Playback, error) {
			return hg.Playback{
				EpisodeID: epID,
				Duration:  180 * time.Second,
				ExpiresAt: time.Now().Add(10 * time.Minute),
				Streams:   []hg.Stream{{Definition: "1080p", Codec: "h264", URL: srv.URL + "/ep1.mp4", Height: 1080}},
			}, nil
		},
	}

	var mu sync.Mutex
	var launched externalPlayer
	var launchedURL, launchedTitle string

	a, tt, _, _ := newHGPlayerTestEnv(t, svc, 180*time.Second)
	a.settingsFile = filepath.Join(t.TempDir(), "settings.json")
	a.ext.players = []externalPlayer{{ID: "mpv", Name: "mpv", Path: "/fake/mpv"}}
	a.ext.scanned = true
	a.launchExternalPlayer = func(p externalPlayer, url, title string, _ map[string]string) error {
		mu.Lock()
		launched, launchedURL, launchedTitle = p, url, title
		launched.Args = slices.Clone(p.Args)
		mu.Unlock()
		return nil
	}
	defer func() {
		if a.ext.release != nil {
			a.ext.release()
		}
	}()

	a.switchMode(modeHongguo)
	tt.Frame()
	a.hgOpenPlayer(hg.Series{ID: "ser-ext", Title: "超分短剧"}, []hg.Episode{{ID: "ep-1", Index: 1, Duration: 180 * time.Second}}, 0)
	waitUntil(t, a, tt, "hg episode playing", func() bool {
		return a.hg.player != nil && a.hg.player.pl.vp != nil && !a.hg.player.loading
	})
	hp := a.hg.player
	hp.pl.vp.(*fakeHGVideoPlayer).setPos(65 * time.Second)

	// Configure preset via 设置 → 通用 → 外部播放器高级选项（4K 超分 / 插帧）.
	a.openSettings(settingsGeneral)
	tt.Frame()
	if !tt.HasText("外部播放器") {
		t.Fatalf("设置 → 通用 missing 外部播放器: %q", tt.Texts())
	}
	tvClickScrolled(t, a, tt, "外部播放器高级选项（4K 超分 / 插帧）")
	tt.Frame()
	preset := extPresets(runtime.GOOS)[0]
	tvClickScrolled(t, a, tt, "填入")
	tt.Frame()
	if strings.TrimSpace(a.ext.args) != preset.args {
		t.Fatalf("ext.args = %q, want %q", a.ext.args, preset.args)
	}
	a.saveSettings()
	reloaded := &app{}
	reloaded.loadSettings(a.settingsFile)
	if reloaded.ext.args != preset.args {
		t.Fatalf("reloaded ext.args = %q, want %q", reloaded.ext.args, preset.args)
	}

	a.settingsOpen = false
	tt.Frame()

	// Click 外部播放 in the Hongguo player bar.
	if err := tt.Click("用 mpv 打开"); err != nil {
		t.Fatalf("click ext button: %v; texts=%q", err, tt.Texts())
	}
	waitUntil(t, a, tt, "mpv launched", func() bool {
		mu.Lock()
		done := launchedURL != ""
		mu.Unlock()
		return done && !a.ext.handing
	})

	mu.Lock()
	gotPlayer, gotURL, gotTitle := launched, launchedURL, launchedTitle
	mu.Unlock()
	if gotPlayer.ID != "mpv" || gotTitle != "超分短剧 第1集" {
		t.Fatalf("launched player=%+v title=%q", gotPlayer, gotTitle)
	}
	if !slices.Contains(gotPlayer.Args, "--start=65") {
		t.Fatalf("expected --start=65 in %v", gotPlayer.Args)
	}
	for _, wantArg := range splitArgs(preset.args) {
		if !slices.Contains(gotPlayer.Args, wantArg) {
			t.Fatalf("expected preset arg %q in %v", wantArg, gotPlayer.Args)
		}
	}
	if !hp.paused {
		t.Fatal("built-in Hongguo player was not paused on external handoff")
	}
	resp, err := http.Get(gotURL)
	if err != nil {
		t.Fatalf("GET exposed stream %s: %v", gotURL, err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != payload {
		t.Fatalf("proxy body = %q, want %q", string(body), payload)
	}
}

// #201: B 站's 外部播放 hands DASH video+audio separately to mpv (--audio-file=)
// and via ExposeProxy to players like VLC that take a single stream.
func TestBiliHandoffHandsTheDASHTracksFromWhereItPlays(t *testing.T) {
	var mu sync.Mutex
	var launched []struct {
		id    string
		url   string
		title string
		args  []string
	}
	var exposedOpts []media.StreamOptions

	svc := &stubBiliService{
		playURLFn: func(_ context.Context, _ string, _ int64, _ int) (bili.Playback, error) {
			return bili.Playback{
				BVID:     "BV1ext000001",
				CID:      101,
				Quality:  80,
				Duration: 300 * time.Second,
				DASH: &bili.DASHStream{
					Video: bili.DASHMedia{ID: 80, URLs: []string{"https://cdn.example/v.m4s"}, Codecs: "avc1"},
					Audio: &bili.DASHMedia{ID: 30280, URLs: []string{"https://cdn.example/a.m4s"}, Codecs: "mp4a"},
				},
			}, nil
		},
	}
	a, tt := newBiliPlayingApp(t, svc)
	a.ext.players = []externalPlayer{
		{ID: "mpv", Name: "mpv", Path: "/fake/mpv"},
		{ID: "vlc", Name: "VLC", Path: "/fake/vlc"},
	}
	a.ext.scanned = true
	a.exposeStream = func(_ context.Context, u string, opts media.StreamOptions, _ bool) (string, func(), error) {
		mu.Lock()
		exposedOpts = append(exposedOpts, opts)
		mu.Unlock()
		return "http://127.0.0.1:43210/stream?u=" + u, func() {}, nil
	}
	a.launchExternalPlayer = func(p externalPlayer, url, title string, _ map[string]string) error {
		mu.Lock()
		launched = append(launched, struct {
			id    string
			url   string
			title string
			args  []string
		}{p.ID, url, title, slices.Clone(p.Args)})
		mu.Unlock()
		return nil
	}
	defer func() {
		if a.ext.release != nil {
			a.ext.release()
		}
	}()

	waitUntil(t, a, tt, "bili player ready", func() bool {
		return a.bili != nil && a.bili.player != nil && a.bili.player.pl.vp != nil
	})
	bp := a.bili.player
	bp.pl.vp.(*fakeHGVideoPlayer).setPos(42 * time.Second)
	tt.Frame()

	// mpv gets DASH tracks via ExposeProxy and --start=42.
	a.ext.id = "mpv"
	a.biliHandoff()
	waitUntil(t, a, tt, "mpv bili handoff", func() bool {
		mu.Lock()
		done := len(launched) == 1
		mu.Unlock()
		return done && !a.ext.handing
	})
	mu.Lock()
	mpvCall := launched[0]
	mpvExposed := exposedOpts[0]
	mu.Unlock()
	if !slices.Contains(mpvCall.args, "--start=42") {
		t.Fatalf("mpv missing --start=42: %v", mpvCall.args)
	}
	if mpvExposed.DASH == nil || mpvExposed.DASH.Audio == nil || mpvExposed.DASH.Video.URLs[0] != "https://cdn.example/v.m4s" {
		t.Fatalf("mpv expected DASH ExposeProxy opts, got %+v", mpvExposed)
	}

	// VLC gets a single muxed ExposeProxy URL with opts.DASH set and --start-time=42.
	a.ext.id = "vlc"
	a.biliHandoff()
	waitUntil(t, a, tt, "vlc bili handoff", func() bool {
		mu.Lock()
		done := len(launched) == 2
		mu.Unlock()
		return done && !a.ext.handing
	})
	mu.Lock()
	vlcCall := launched[1]
	lastExposed := exposedOpts[len(exposedOpts)-1]
	mu.Unlock()
	if !slices.Contains(vlcCall.args, "--start-time=42") {
		t.Fatalf("vlc missing --start-time=42: %v", vlcCall.args)
	}
	if lastExposed.DASH == nil || lastExposed.DASH.Audio == nil {
		t.Fatalf("vlc expected muxed DASH ExposeProxy opts, got %+v", lastExposed)
	}
}

// sdrOnlyBili simulates B 站 on Windows where built-in playback is SDR-only
// and HDRPlayURL upgrades 大会员 自动/4K external handoff to 真彩 HDR (#334).
type sdrOnlyBili struct {
	*stubBiliService
	mu       sync.Mutex
	hdrFn    func(ctx context.Context) (bili.Playback, error)
	hdrCalls []string
}

func (s *sdrOnlyBili) SDROnly() bool { return true }

func (s *sdrOnlyBili) HDRPlayURL(ctx context.Context, bvid string, epID, cid int64) (bili.Playback, error) {
	s.mu.Lock()
	s.hdrCalls = append(s.hdrCalls, fmt.Sprintf("%s/%d/%d", bvid, epID, cid))
	s.mu.Unlock()
	return s.hdrFn(ctx)
}

// #334: where built-in playback is SDR-only, 外部播放 upgrades 大会员 on 自动/4K
// to 真彩 HDR and falls back cleanly when HDRPlayURL returns an error or when
// the user explicitly chose a lower quality (e.g. 720P).
func TestBiliHandoffUpgradesToHDRWhereBuiltInIsSDROnly(t *testing.T) {
	base := &stubBiliService{
		loggedIn: true,
		account:  bili.Account{Name: "大会员", VIPType: 2},
		playURLFn: func(_ context.Context, _ string, _ int64, _ int) (bili.Playback, error) {
			return bili.Playback{
				BVID:     "BV1hdr000001",
				CID:      202,
				Quality:  120,
				Duration: 200 * time.Second,
				DASH: &bili.DASHStream{
					Video: bili.DASHMedia{ID: 120, URLs: []string{"https://cdn.example/4k-sdr.m4s"}, Codecs: "hev1"},
					Audio: &bili.DASHMedia{ID: 30280, URLs: []string{"https://cdn.example/audio.m4s"}, Codecs: "mp4a"},
				},
			}, nil
		},
	}
	hdrSvc := &sdrOnlyBili{
		stubBiliService: base,
		hdrFn: func(context.Context) (bili.Playback, error) {
			return bili.Playback{
				BVID:     "BV1hdr000001",
				CID:      202,
				Quality:  125,
				Duration: 200 * time.Second,
				DASH: &bili.DASHStream{
					Video: bili.DASHMedia{ID: 125, URLs: []string{"https://cdn.example/4k-hdr.m4s"}, Codecs: "hev1.2.4.L153"},
					Audio: &bili.DASHMedia{ID: 30280, URLs: []string{"https://cdn.example/audio.m4s"}, Codecs: "mp4a"},
				},
			}, nil
		},
	}

	var mu sync.Mutex
	var gotURLs []string
	a, tt := newBiliPlayingApp(t, base)
	a.bili.svc = hdrSvc
	a.ext.players = []externalPlayer{{ID: "mpv", Name: "mpv", Path: "/fake/mpv"}}
	a.ext.scanned = true
	a.exposeStream = func(_ context.Context, u string, _ media.StreamOptions, _ bool) (string, func(), error) {
		return "http://127.0.0.1:43211/" + filepath.Base(u), func() {}, nil
	}
	a.launchExternalPlayer = func(_ externalPlayer, url, _ string, _ map[string]string) error {
		mu.Lock()
		gotURLs = append(gotURLs, url)
		mu.Unlock()
		return nil
	}
	defer func() {
		if a.ext.release != nil {
			a.ext.release()
		}
	}()

	// 1. VIP on auto (wantQN == 0) upgrades to HDR.
	waitUntil(t, a, tt, "bili player ready", func() bool {
		return a.bili != nil && a.bili.player != nil && a.bili.player.pl.vp != nil
	})
	a.biliHandoff()
	waitUntil(t, a, tt, "hdr handoff", func() bool {
		mu.Lock()
		done := len(gotURLs) == 1
		mu.Unlock()
		return done && !a.ext.handing
	})
	mu.Lock()
	first := gotURLs[0]
	mu.Unlock()
	if !strings.HasSuffix(first, "/4k-hdr.m4s") {
		t.Fatalf("expected HDR stream, got %q", first)
	}

	// 2. When HDRPlayURL returns an error (e.g. ErrNoHDR), falls back to 4K SDR.
	hdrSvc.hdrFn = func(context.Context) (bili.Playback, error) {
		return bili.Playback{}, errors.New("no hdr")
	}
	a.biliHandoff()
	waitUntil(t, a, tt, "sdr fallback handoff", func() bool {
		mu.Lock()
		done := len(gotURLs) == 2
		mu.Unlock()
		return done && !a.ext.handing
	})
	mu.Lock()
	second := gotURLs[1]
	mu.Unlock()
	if !strings.HasSuffix(second, "/4k-sdr.m4s") {
		t.Fatalf("expected SDR fallback stream, got %q", second)
	}

	// 3. Explicit lower quality (720P = 64) skips HDRPlayURL altogether.
	callsBefore := len(hdrSvc.hdrCalls)
	a.bili.player.wantQN = 64
	a.biliHandoff()
	waitUntil(t, a, tt, "720p handoff", func() bool {
		mu.Lock()
		done := len(gotURLs) == 3
		mu.Unlock()
		return done && !a.ext.handing
	})
	if len(hdrSvc.hdrCalls) != callsBefore {
		t.Fatalf("720P should not query HDRPlayURL: calls=%v", hdrSvc.hdrCalls)
	}
}

// #201: B 站 live external handoff passes the live stream without a --start seek.
func TestBiliLiveHandoffJoinsAtTheHead(t *testing.T) {
	var mu sync.Mutex
	var gotURL, gotTitle string
	var gotArgs []string

	room := bili.LiveRoom{RoomID: 777, UID: 88, UName: "主播", Title: "直播间测试", AreaName: "科技", LiveStatus: 1}
	svc := &stubBiliService{
		liveRoomInfoFn: func(context.Context, int64) (bili.LiveRoom, error) {
			return room, nil
		},
		livePlayURLFn: func(context.Context, int64, int) (bili.LivePlayback, error) {
			return bili.LivePlayback{
				RoomID:       777,
				LiveStatus:   1,
				URLs:         []string{"https://live.example/777.flv"},
				Quality:      10000,
				QualityLabel: "原画",
			}, nil
		},
	}
	a, tt, _ := newBiliTestApp(t, svc)
	a.ext.players = []externalPlayer{{ID: "mpv", Name: "mpv", Path: "/fake/mpv"}}
	a.ext.scanned = true
	a.exposeStream = func(_ context.Context, u string, _ media.StreamOptions, _ bool) (string, func(), error) {
		return "http://127.0.0.1:43212/live", func() {}, nil
	}
	a.launchExternalPlayer = func(p externalPlayer, url, title string, _ map[string]string) error {
		mu.Lock()
		gotURL, gotTitle, gotArgs = url, title, slices.Clone(p.Args)
		mu.Unlock()
		return nil
	}
	defer func() {
		if a.ext.release != nil {
			a.ext.release()
		}
	}()

	a.switchMode(modeBili)
	tt.Frame()
	a.biliOpenLive(room)
	waitUntil(t, a, tt, "bili live ready", func() bool {
		return a.bili != nil && a.bili.live != nil && len(a.bili.live.pb.URLs) > 0 && a.bili.live.pl.vp != nil
	})

	a.biliLiveHandoff()
	waitUntil(t, a, tt, "live mpv launched", func() bool {
		mu.Lock()
		done := gotURL != ""
		mu.Unlock()
		return done && !a.ext.handing
	})
	mu.Lock()
	defer mu.Unlock()
	if gotTitle != "直播间测试 - 主播" {
		t.Fatalf("live title = %q, want 直播间测试 - 主播", gotTitle)
	}
	for _, arg := range gotArgs {
		if strings.HasPrefix(arg, "--start=") {
			t.Fatalf("live handoff should not pass --start: %v", gotArgs)
		}
	}
	if !a.bili.live.paused {
		t.Fatal("built-in Bili live player was not paused on external handoff")
	}
}
