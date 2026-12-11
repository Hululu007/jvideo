package app

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/hg"
)

func TestCloseActionSettingsAndMigration(t *testing.T) {
	dir := t.TempDir()

	// Fresh settings file defaults to asking on close.
	freshFile := filepath.Join(dir, "fresh.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.loadSettings(freshFile)
	if a.closeAction != closeActionAsk || a.closeToTray {
		t.Fatalf("fresh defaults: action=%v closeToTray=%v", a.closeAction, a.closeToTray)
	}

	// Legacy closeToTray=true without closeAction migrates to closeActionTray.
	legacyFile := filepath.Join(dir, "legacy.json")
	if err := os.WriteFile(legacyFile, []byte(`{"closeToTray": true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	legacy := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	legacy.loadSettings(legacyFile)
	if legacy.closeAction != closeActionTray || !legacy.closeToTray {
		t.Fatalf("legacy migration: action=%v closeToTray=%v", legacy.closeAction, legacy.closeToTray)
	}

	// Changing the close action in the settings UI persists to disk and reloads.
	tt := newTester(a)
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("外观与窗口"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	tvClickScrolled(t, a, tt, "保留到后台")
	tt.Frame()
	if a.closeAction != closeActionTray || !a.closeToTray {
		t.Fatalf("after select tray: action=%v closeToTray=%v", a.closeAction, a.closeToTray)
	}
	raw, err := os.ReadFile(freshFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"closeAction": "tray"`) {
		t.Fatalf("saved json missing closeAction=tray: %s", raw)
	}

	reloaded := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	reloaded.loadSettings(freshFile)
	if reloaded.closeAction != closeActionTray {
		t.Fatalf("reloaded action = %v, want tray", reloaded.closeAction)
	}
}

func TestClosePromptDialogChoices(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}})
	a.loadSettings(file)
	defer a.cancelTrayMemoryTrim()

	tt := newTester(a)
	tt.Frame()

	// Closing with ask mode opens the prompt dialog.
	if !a.onWindowCloseRequest() || !a.closePromptOpen {
		t.Fatalf("expected prompt open, got open=%v", a.closePromptOpen)
	}
	tt.Frame()
	if !tt.HasText("关闭主窗口") || !tt.HasText("保留到后台") || !tt.HasText("直接退出") {
		t.Fatalf("missing close prompt texts: %q", tt.Texts())
	}

	// Cancel closes the dialog without hiding or quitting.
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.closePromptOpen || a.inTray || a.quitting {
		t.Fatalf("after cancel: prompt=%v inTray=%v quitting=%v", a.closePromptOpen, a.inTray, a.quitting)
	}

	// One-shot "保留到后台" hides to tray without changing closeAction.
	a.onWindowCloseRequest()
	tt.Frame()
	if err := tt.Click("保留到后台"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.inTray || a.closeAction != closeActionAsk {
		t.Fatalf("one-shot tray: inTray=%v action=%v", a.inTray, a.closeAction)
	}
	a.showFromTray()
	tt.Frame()

	// Remember + "直接退出" persists closeAction=quit and invokes quit.
	quitCalled := false
	a.quitFn = func() { quitCalled = true }
	a.onWindowCloseRequest()
	tt.Frame()
	if err := tt.Click("记住关闭主窗口的选择"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("直接退出"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !quitCalled || !a.quitting || a.closeAction != closeActionQuit {
		t.Fatalf("remember quit: called=%v quitting=%v action=%v", quitCalled, a.quitting, a.closeAction)
	}
	raw, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(raw), `"closeAction": "quit"`) {
		t.Fatalf("persisted quit preference: %s, err=%v", raw, err)
	}
}

func testPNGBytes(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.SetRGBA(x, y, color.RGBA{R: 220, G: 60, B: 80, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestTrayHibernateReleasesResourcesAndResumesCleanly(t *testing.T) {
	pngData := testPNGBytes(t)
	inFlightGate := make(chan struct{})
	inFlightDone := make(chan func(), 4)

	p := stub("推荐", 2)
	s0 := p.list[0]
	vp := &fakeHGVideoPlayer{playing: true, pos: 37 * time.Second, dur: 90 * time.Second}
	s0.players = players{vp: vp}
	s0.resume = 37 * time.Second
	s0.danmaku = []dy.Danmaku{{At: time.Second, Text: "test"}}

	var watchCanceled bool
	var awakeReleased bool
	a := withRoots(&app{
		pages:      []*page{p},
		feed:       p,
		img:        newImages(func(string) ([]byte, error) { <-inFlightGate; return pngData, nil }, func(fn func()) { inFlightDone <- fn }),
		photos:     newImages(func(string) ([]byte, error) { return pngData, nil }, func(fn func()) { fn() }),
		emojiCache: map[emojiKey]emojiCached{{text: "hi"}: {}},
		dmBadges:   map[dmBadgeKey]*dmBadge{{n: 2, size: 18}: {}},
		awake:      func() { awakeReleased = true },
		watchTimer: time.AfterFunc(time.Hour, func() {}),
		mainWatchCancel: func() {
			watchCanceled = true
		},
	})
	defer a.cancelTrayMemoryTrim()

	// Seed cached bitmap in photos and start an in-flight download in img.
	bmp, err := ui.DecodeBitmap(pngData)
	if err != nil {
		t.Fatal(err)
	}
	a.photos.m["cached"] = &picture{bmp: bmp, bytes: 16 * 16 * 4}
	a.photos.bytes = 16 * 16 * 4
	_ = a.img.get("https://example.invalid/inflight.png")
	a.dmSprites.m = map[any]*dmSprite{new(dmShaped): {}}

	// Seed Hongguo and Bilibili players + live WebSocket so hibernation clears all modes.
	hgVP := &fakeHGVideoPlayer{playing: true, pos: 18 * time.Second, dur: 120 * time.Second}
	a.hg = newHGApp(hg.Config{})
	a.hg.img = newImages(nil, func(fn func()) { fn() })
	a.hg.img.m["hg"] = &picture{bmp: bmp, bytes: 1024}
	a.hg.img.bytes = 1024
	a.hg.player = &hgPlayer{
		series:   hg.Series{ID: "s1", Title: "短剧"},
		episodes: []hg.Episode{{ID: "e1", Index: 1}},
		pl:       players{vp: hgVP},
	}

	biliVP := &fakeHGVideoPlayer{playing: true, pos: 52 * time.Second, dur: 300 * time.Second}
	biliLiveVP := &fakeHGVideoPlayer{playing: true}
	wsStopped := false
	a.bili = newBiliApp(bili.Config{})
	a.bili.img = newImages(nil, func(fn func()) { fn() })
	a.bili.img.m["bili"] = &picture{bmp: bmp, bytes: 1024}
	a.bili.img.bytes = 1024
	a.bili.player = &biliPlayer{
		video: bili.Video{BVID: "BV1test"},
		pl:    players{vp: biliVP},
	}
	a.bili.live = &biliLivePlayer{
		room:   bili.LiveRoom{RoomID: 42},
		pl:     players{vp: biliLiveVP},
		wsStop: func() { wsStopped = true },
	}

	tt := newTester(a)
	tt.Frame()

	// Hibernate to background tray.
	a.hideToTray()

	if !a.inTray || !a.inTrayAtom.Load() {
		t.Fatal("expected app to be in tray")
	}
	if !a.paused {
		t.Fatal("expected Douyin paused on tray hibernation")
	}
	if s0.vp != nil || !vp.closed {
		t.Fatalf("Douyin player not released: vp=%v closed=%v", s0.vp, vp.closed)
	}
	if s0.resume != 37*time.Second {
		t.Fatalf("Douyin resume position = %v, want 37s", s0.resume)
	}
	if len(s0.danmaku) != 0 {
		t.Fatalf("Douyin danmaku not cleared: %d", len(s0.danmaku))
	}
	if !hgVP.closed || a.hg.player.pl.vp != nil || a.hg.player.resume != 18*time.Second || !a.hg.player.resumePaused {
		t.Fatalf("Hongguo not suspended cleanly: closed=%v resume=%v resumePaused=%v", hgVP.closed, a.hg.player.resume, a.hg.player.resumePaused)
	}
	if !biliVP.closed || a.bili.player.pl.vp != nil || a.bili.player.resume != 52*time.Second || !a.bili.player.resumePaused {
		t.Fatalf("Bili player not suspended cleanly: closed=%v resume=%v resumePaused=%v", biliVP.closed, a.bili.player.resume, a.bili.player.resumePaused)
	}
	if !biliLiveVP.closed || !wsStopped || !a.bili.live.resumePaused {
		t.Fatalf("Bili live not closed cleanly: closed=%v wsStopped=%v resumePaused=%v", biliLiveVP.closed, wsStopped, a.bili.live.resumePaused)
	}
	if !awakeReleased || a.awake != nil {
		t.Fatal("power wake lock was not released")
	}
	if !watchCanceled || a.mainWatchCancel != nil {
		t.Fatal("main-thread watchdog was not stopped")
	}
	if a.watchTimer != nil {
		t.Fatal("watchTimer was not stopped")
	}
	if len(a.img.m) != 0 || len(a.photos.m) != 0 || a.photos.bytes != 0 || len(a.hg.img.m) != 0 || len(a.bili.img.m) != 0 {
		t.Fatalf("image caches not cleared: img=%d photos=%d(%d) hg=%d bili=%d", len(a.img.m), len(a.photos.m), a.photos.bytes, len(a.hg.img.m), len(a.bili.img.m))
	}
	if len(a.dmSprites.m) != 0 || len(a.dmBadges) != 0 || len(a.emojiCache) != 0 {
		t.Fatalf("danmaku/emoji caches not cleared: sprites=%d badges=%d emoji=%d", len(a.dmSprites.m), len(a.dmBadges), len(a.emojiCache))
	}

	// Unblock in-flight image fetch while hibernated: it must be discarded.
	close(inFlightGate)
	select {
	case fn := <-inFlightDone:
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for in-flight image fetch")
	}
	if len(a.img.m) != 0 || a.img.bytes != 0 {
		t.Fatalf("in-flight download repopulated cleared cache: len=%d bytes=%d", len(a.img.m), a.img.bytes)
	}

	// While hibernated, rendering produces the empty background without page UI text.
	tt.Frame()
	if tt.HasText("推荐") || tt.HasText("设置") {
		t.Fatalf("expected minimal empty view while in tray, got texts: %q", tt.Texts())
	}

	// Waking from tray restores normal rendering and keeps playback paused.
	a.showFromTray()
	if a.inTray || a.inTrayAtom.Load() || !a.paused {
		t.Fatalf("after wake: inTray=%v atom=%v paused=%v", a.inTray, a.inTrayAtom.Load(), a.paused)
	}
	tt.Frame()
	if !tt.HasText("推荐") {
		t.Fatalf("expected normal UI after wake, got texts: %q", tt.Texts())
	}
}

func TestMainWatchStartStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	a := &app{mainWatchCancel: cancel}
	a.stopMainWatch()
	if a.mainWatchCancel != nil {
		t.Fatal("mainWatchCancel not cleared")
	}
	select {
	case <-ctx.Done():
	default:
		t.Fatal("context was not canceled by stopMainWatch")
	}
}

func TestPlayToggleFallsThroughFromDouyinGridAndPausedMode(t *testing.T) {
	a, _ := newFQLifecycleTestApp(t)
	eng := a.fq.tts.engine

	// Put Douyin on a grid page (not playing) while Fanqie TTS is active in background.
	grid := stub("精选", 2)
	grid.grid = true
	a.pages = []*page{grid}
	a.mode = modeDouyin
	a.paused = false

	if a.playToggle() == nil {
		t.Fatal("playToggle returned nil on Douyin grid page while Fanqie TTS is active")
	}

	var awakeHeld bool
	a.keepAwake = func(_ string, display bool) func() {
		if display {
			t.Errorf("expected audio-only keepAwake (display=false)")
		}
		awakeHeld = true
		return func() { awakeHeld = false }
	}
	a.syncAwake()
	if !awakeHeld {
		t.Fatal("syncAwake did not hold wake lock on Douyin grid page while Fanqie TTS is active")
	}

	// blurPause on Douyin grid must pause background audio without flipping a.paused.
	a.blurAction = blurPause
	a.leftApp()
	if a.paused {
		t.Fatal("blurPause on Douyin grid unexpectedly flipped Douyin a.paused")
	}
	if !eng.State().Paused {
		t.Fatalf("blurPause on Douyin grid did not pause background Fanqie TTS: %+v", eng.State())
	}
	a.cameBack()
	if eng.State().Paused {
		t.Fatalf("cameBack did not resume background Fanqie TTS: %+v", eng.State())
	}

	// On a paused Douyin video page, playToggle must still fall through to active background audio.
	vidPage := stub("推荐", 1)
	a.pages = []*page{vidPage}
	a.paused = true
	a.pauseOnScreenLock()
	if !eng.State().Paused {
		t.Fatalf("pauseOnScreenLock on paused Douyin video did not pause background Fanqie TTS: %+v", eng.State())
	}
}
