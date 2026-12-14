package app

import (
	"context"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/hg"
)

func TestPortraitGeometry(t *testing.T) {
	// 1080p work area scales proportionally (~78% height, exact 9:16).
	work1080 := mygo.Rectangle{X: 0, Y: 25, Width: 1920, Height: 1055}
	r := portraitDefaultRect(work1080, 0, 0, 1, false)
	wantH := 823 // round(1055 * 0.78)
	wantW := 463 // round(823 * 9 / 16)
	wantMargin := portraitMarginFor(work1080)
	if r.Width != wantW || r.Height != wantH {
		t.Fatalf("1080p size = %dx%d, want %dx%d", r.Width, r.Height, wantW, wantH)
	}
	wantX := work1080.X + work1080.Width - wantW - wantMargin
	wantY := work1080.Y + (work1080.Height-wantH)/2
	if r.X != wantX || r.Y != wantY {
		t.Fatalf("1080p pos = (%d,%d), want (%d,%d)", r.X, r.Y, wantX, wantY)
	}

	left := portraitDefaultRect(work1080, 0, 0, 1, true)
	if left.X != work1080.X+wantMargin || left.Y != wantY {
		t.Fatalf("left-docked = %+v, want X=%d Y=%d", left, work1080.X+wantMargin, wantY)
	}

	// 2K / 4K@150% (2560x1392 work area) scales up cleanly (~611x1086).
	work2K := mygo.Rectangle{X: 0, Y: 0, Width: 2560, Height: 1392}
	r2K := portraitDefaultRect(work2K, 0, 0, 1, false)
	if r2K.Width != 611 || r2K.Height != 1086 {
		t.Fatalf("2K size = %dx%d, want 611x1086", r2K.Width, r2K.Height)
	}

	// Ultrawide 3440x1392 keeps same comfortable height as 2K without over-widening.
	workUW := mygo.Rectangle{X: 0, Y: 0, Width: 3440, Height: 1392}
	rUW := portraitDefaultRect(workUW, 0, 0, 1, false)
	if rUW.Width != r2K.Width || rUW.Height != r2K.Height {
		t.Fatalf("ultrawide size = %dx%d, want %dx%d", rUW.Width, rUW.Height, r2K.Width, r2K.Height)
	}

	// 4K@100% (3840x2112 work area) scales proportionally instead of staying tiny.
	work4K := mygo.Rectangle{X: 0, Y: 0, Width: 3840, Height: 2112}
	r4K := portraitDefaultRect(work4K, 0, 0, 1, false)
	if r4K.Height < 1600 || r4K.Width < 900 || r4K.Width >= r4K.Height {
		t.Fatalf("4K size = %+v, want proportional 9:16 (~926x1647)", r4K)
	}

	// Small 768p laptop (1366x720) preserves baseline floor 340x604.
	work768 := mygo.Rectangle{X: 0, Y: 0, Width: 1366, Height: 720}
	r768 := portraitDefaultRect(work768, 0, 0, 1, false)
	if r768.Width != portraitDefaultW || r768.Height != portraitDefaultH {
		t.Fatalf("768p size = %dx%d, want baseline %dx%d", r768.Width, r768.Height, portraitDefaultW, portraitDefaultH)
	}

	// Vertical / portrait monitors cap width at 42% of work width and preserve 9:16.
	workVert1080 := mygo.Rectangle{X: 0, Y: 0, Width: 1080, Height: 1872}
	rVert := portraitDefaultRect(workVert1080, 0, 0, 1, false)
	if rVert.Width != 454 || rVert.Height != 807 {
		t.Fatalf("vertical 1080p size = %dx%d, want 454x807", rVert.Width, rVert.Height)
	}
	workVert2K := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 2512}
	rVert2K := portraitDefaultRect(workVert2K, 0, 0, 1, false)
	if rVert2K.Width != 605 || rVert2K.Height != 1076 {
		t.Fatalf("vertical 2K size = %dx%d, want 605x1076", rVert2K.Width, rVert2K.Height)
	}

	// Short display clamps height and scales width to keep 9:16.
	shortWork := mygo.Rectangle{X: 0, Y: 0, Width: 1366, Height: 600}
	sr := portraitDefaultRect(shortWork, 0, 0, 1, false)
	if sr.Height != 600-2*portraitMarginFor(shortWork) {
		t.Fatalf("short screen height = %d, want %d", sr.Height, 600-2*portraitMarginFor(shortWork))
	}
	if sr.Width < portraitMinW || sr.Width >= sr.Height {
		t.Fatalf("short screen portrait size invalid: %+v", sr)
	}

	// Non-zero window frame keeps content area at 9:16 and outer height at target.
	framed := portraitDefaultRect(work2K, 16, 8, 1, false)
	if framed.Height != 1086 {
		t.Fatalf("framed outer height = %d, want 1086", framed.Height)
	}
	contentW, contentH := framed.Width-16, framed.Height-8
	if contentW != 606 || contentH != 1078 {
		t.Fatalf("framed content = %dx%d, want 606x1078", contentW, contentH)
	}

	// Secondary monitor offset is respected.
	second := mygo.Rectangle{X: 1920, Y: 0, Width: 1440, Height: 900}
	r2 := portraitDefaultRect(second, 0, 0, 1, false)
	if r2.X != 1920+1440-r2.Width-portraitMarginFor(second) {
		t.Fatalf("secondary monitor X = %d, want %d", r2.X, 1920+1440-r2.Width-portraitMarginFor(second))
	}

	// Zero work area falls back to baseline portraitDefaultW x portraitDefaultH.
	fallback := portraitDefaultRect(mygo.Rectangle{}, 0, 0, 1, false)
	if fallback.Width != portraitDefaultW || fallback.Height != portraitDefaultH {
		t.Fatalf("zero work fallback = %dx%d, want %dx%d", fallback.Width, fallback.Height, portraitDefaultW, portraitDefaultH)
	}

	// Saved bounds on the same display work area are reused.
	saved := mygo.Rectangle{X: 100, Y: 120, Width: 420, Height: 740}
	if got := portraitBoundsFor(work1080, 0, 0, 1, saved, work1080); got != saved {
		t.Fatalf("saved on same display = %+v, want %+v", got, saved)
	}
	// Saved bounds from a different display / resolution recompute for the new work area
	// even when both displays start at (0, 0) (e.g. laptop -> external 2K monitor).
	laptopWork := mygo.Rectangle{X: 0, Y: 0, Width: 1440, Height: 830}
	laptopSaved := mygo.Rectangle{X: 1059, Y: 91, Width: 364, Height: 647}
	if got := portraitBoundsFor(work2K, 0, 0, 1, laptopSaved, laptopWork); got != r2K {
		t.Fatalf("changed display resolution = %+v, want fresh 2K %+v", got, r2K)
	}
	// Off-screen saved bounds fall back to default.
	offscreen := mygo.Rectangle{X: 5000, Y: 100, Width: 360, Height: 640}
	if got := portraitBoundsFor(work1080, 0, 0, 1, offscreen, mygo.Rectangle{}); got != r {
		t.Fatalf("off-screen fallback = %+v, want %+v", got, r)
	}
}

func TestPipGeometry(t *testing.T) {
	// Small laptop keeps 480x270 baseline docked bottom-right.
	work768 := mygo.Rectangle{X: 0, Y: 0, Width: 1366, Height: 720}
	p768 := pipDefaultRect(work768, 1)
	if p768.Width != pipDefaultW || p768.Height != pipDefaultH {
		t.Fatalf("768p pip = %dx%d, want %dx%d", p768.Width, p768.Height, pipDefaultW, pipDefaultH)
	}
	m768 := portraitMarginFor(work768)
	if p768.X != work768.Width-p768.Width-m768 || p768.Y != work768.Height-p768.Height-m768 {
		t.Fatalf("768p pip pos = (%d,%d), want bottom-right", p768.X, p768.Y)
	}

	// 1080p scales up to 28% width (~538x303).
	work1080 := mygo.Rectangle{X: 0, Y: 0, Width: 1920, Height: 1032}
	p1080 := pipDefaultRect(work1080, 1)
	if p1080.Width != 538 || p1080.Height != 303 {
		t.Fatalf("1080p pip = %dx%d, want 538x303", p1080.Width, p1080.Height)
	}

	// 2K / 4K@150% scales up to ~717x403.
	work2K := mygo.Rectangle{X: 0, Y: 0, Width: 2560, Height: 1392}
	p2K := pipDefaultRect(work2K, 1)
	if p2K.Width != 717 || p2K.Height != 403 {
		t.Fatalf("2K pip = %dx%d, want 717x403", p2K.Width, p2K.Height)
	}

	// Ultrawide caps by height ratio so PiP does not blow up horizontally.
	workUW := mygo.Rectangle{X: 0, Y: 0, Width: 5120, Height: 1392}
	pUW := pipDefaultRect(workUW, 1)
	if pUW.Width != 742 || pUW.Height != 417 {
		t.Fatalf("super-ultrawide pip = %dx%d, want 742x417", pUW.Width, pUW.Height)
	}

	// Vertical 2K uses portrait width share (45% -> 648x365).
	workVert2K := mygo.Rectangle{X: 1920, Y: 0, Width: 1440, Height: 2512}
	pVert := pipDefaultRect(workVert2K, 1)
	if pVert.Width != 648 || pVert.Height != 365 {
		t.Fatalf("vertical 2K pip = %dx%d, want 648x365", pVert.Width, pVert.Height)
	}
	if pVert.X < workVert2K.X || pVert.X+pVert.Width > workVert2K.X+workVert2K.Width {
		t.Fatalf("vertical 2K pip out of secondary monitor bounds: %+v", pVert)
	}

	// Zero work area falls back to 480x270.
	pZero := pipDefaultRect(mygo.Rectangle{}, 1)
	if pZero.Width != pipDefaultW || pZero.Height != pipDefaultH {
		t.Fatalf("zero work pip = %dx%d, want %dx%d", pZero.Width, pZero.Height, pipDefaultW, pipDefaultH)
	}
}

func TestDouyinPortraitMode(t *testing.T) {
	p := stub("推荐", 2)
	p.list[0].v.Author = "竖屏作者"
	p.list[0].v.Desc = "一条测试竖屏播放的短视频"
	p.list[0].v.Duration = 45 * time.Second
	a := withRoots(&app{pages: []*page{p}})
	tt := newTester(a)
	ready(t, p.list[0])
	a.fill()
	tt.Frame()

	// Shortcut V enters 小竖屏模式 and pins window on top.
	tt.Key(0, ui.KeyV)
	tt.Frame()
	if !a.portrait || !a.theater || !a.alwaysOnTop {
		t.Fatalf("after V: portrait=%v theater=%v pin=%v, want all true", a.portrait, a.theater, a.alwaysOnTop)
	}
	if a.canFit() {
		t.Fatal("去黑边 should not show in 小竖屏模式")
	}

	// Resize tester to default 9:16 portrait dimensions and inspect overlays.
	a.paused = true // keep HUD pinned so controls and top overlay render
	tt.SetSize(portraitDefaultW, portraitDefaultH)
	tt.SetTitleBar(ui.TitleBar{Height: 56, Left: 78, Bottom: 34})
	tt.Frame()
	tt.Frame()

	if _, ok := tt.Find("设置"); ok {
		t.Fatalf("regular chrome should hide in portrait mode: %q", tt.Texts())
	}
	for _, label := range []string{"播放", "取消静音", "退出小竖屏", "取消置顶"} {
		ai, ok := tt.Access(label)
		if !ok {
			t.Fatalf("%q missing at %dx%d; texts=%q", label, portraitDefaultW, portraitDefaultH, tt.Texts())
		}
		if ai.Bounds.X < 0 || ai.Bounds.X+ai.Bounds.W > portraitDefaultW+1 {
			t.Fatalf("%q overflows %d px width: %+v", label, portraitDefaultW, ai.Bounds)
		}
	}

	// Minimum portrait width (270px) still keeps essential controls in bounds.
	tt.SetSize(portraitMinW, portraitMinH)
	tt.Frame()
	tt.Frame()
	for _, label := range []string{"播放", "取消静音", "退出小竖屏"} {
		ai, ok := tt.Access(label)
		if !ok {
			t.Fatalf("%q missing at min width %d", label, portraitMinW)
		}
		if ai.Bounds.X+ai.Bounds.W > portraitMinW+1 {
			t.Fatalf("%q overflows min width %d: %+v", label, portraitMinW, ai.Bounds)
		}
	}

	// First Esc closes floating comments sheet; second Esc exits portrait mode
	// and restores previous alwaysOnTop (false) and theater (false).
	a.sheet = &sheet{v: p.list[0].v}
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.sheet != nil || !a.portrait {
		t.Fatalf("first Esc: sheet=%v portrait=%v, want nil and true", a.sheet != nil, a.portrait)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.portrait || a.theater || a.alwaysOnTop {
		t.Fatalf("second Esc: portrait=%v theater=%v pin=%v, want all false", a.portrait, a.theater, a.alwaysOnTop)
	}

	// Entering portrait while already pinned preserves pin on exit, and closes PiP.
	a.alwaysOnTop = true
	a.pipOn = true
	a.enterPortrait()
	if !a.portrait || a.pipOn {
		t.Fatalf("enterPortrait with pipOn: portrait=%v pipOn=%v", a.portrait, a.pipOn)
	}
	a.exitPortrait()
	if a.portrait || !a.alwaysOnTop {
		t.Fatalf("exitPortrait should preserve prior alwaysOnTop: portrait=%v pin=%v", a.portrait, a.alwaysOnTop)
	}
}

func TestPortraitIgnoredWhenNotPlaying(t *testing.T) {
	grid := stub("精选", 2)
	grid.grid = true
	a := withRoots(&app{pages: []*page{grid}})
	tt := newTester(a)
	tt.Frame()

	a.togglePortrait()
	if a.portrait {
		t.Fatal("portrait mode should not activate on a non-playing grid page")
	}
	if a.toast != "请先打开一个视频播放" {
		t.Fatalf("toast = %q, want prompt to play a video", a.toast)
	}
}

func TestHongguoPortraitMode(t *testing.T) {
	svc := &playerStubHGService{
		resolveFn: func(_ context.Context, epID string) (hg.Playback, error) {
			return hg.Playback{
				EpisodeID: epID,
				Duration:  90 * time.Second,
				ExpiresAt: time.Now().Add(10 * time.Minute),
				Streams:   []hg.Stream{{Definition: "1080p", Codec: "h264", URL: "https://cdn.example/" + epID + ".mp4", Height: 1080}},
			}, nil
		},
	}
	a, tt, _, _ := newHGPlayerTestEnv(t, svc, 90*time.Second)
	a.switchMode(modeHongguo)
	tt.Frame()
	a.hgOpenPlayer(
		hg.Series{ID: "ser-portrait", Title: "竖屏爆款短剧"},
		[]hg.Episode{
			{ID: "ep-1", Index: 1, Duration: 90 * time.Second},
			{ID: "ep-2", Index: 2, Duration: 90 * time.Second},
		},
		0,
	)
	tt.Frame()
	waitUntil(t, a, tt, "hg player ready", func() bool {
		return a.hg.player != nil && a.hg.player.pl.vp != nil && !a.hg.player.loading
	})
	hp := a.hg.player
	hp.paused = true
	hp.drawerOpen = true

	tt.Key(0, ui.KeyV)
	tt.Frame()
	if !a.portrait || hp.drawerOpen || !a.alwaysOnTop {
		t.Fatalf("after V in Hongguo: portrait=%v drawerOpen=%v pin=%v", a.portrait, hp.drawerOpen, a.alwaysOnTop)
	}

	tt.SetSize(portraitDefaultW, portraitDefaultH)
	tt.Frame()
	tt.Frame()
	for _, label := range []string{"播放", "上一集", "下一集", "选集", "退出小竖屏", "取消置顶"} {
		ai, ok := tt.Access(label)
		if !ok {
			t.Fatalf("Hongguo portrait missing %q; texts=%q", label, tt.Texts())
		}
		if ai.Bounds.X+ai.Bounds.W > portraitDefaultW+1 {
			t.Fatalf("Hongguo portrait %q overflows %d: %+v", label, portraitDefaultW, ai.Bounds)
		}
	}

	// Opening episodes drawer floats inside portrait width and Esc closes drawer first.
	hp.drawerOpen = true
	tt.Frame()
	tt.Frame()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if hp.drawerOpen || !a.portrait {
		t.Fatalf("first Esc in Hongguo portrait: drawerOpen=%v portrait=%v", hp.drawerOpen, a.portrait)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.portrait {
		t.Fatal("second Esc should exit Hongguo portrait mode")
	}
}

func TestBiliPortraitMode(t *testing.T) {
	a, tt := newBiliPlayingApp(t, &stubBiliService{})
	bp := a.bili.player
	bp.paused = true
	bp.drawerOpen = true
	tt.Frame()

	tt.Key(0, ui.KeyV)
	tt.Frame()
	if !a.portrait || bp.drawerOpen || !a.alwaysOnTop {
		t.Fatalf("after V in Bili: portrait=%v drawerOpen=%v pin=%v", a.portrait, bp.drawerOpen, a.alwaysOnTop)
	}

	tt.SetSize(portraitDefaultW, portraitDefaultH)
	tt.Frame()
	tt.Frame()
	for _, label := range []string{"播放", "音量", "退出小竖屏", "取消置顶"} {
		ai, ok := tt.Access(label)
		if !ok {
			t.Fatalf("Bili portrait missing %q; texts=%q", label, tt.Texts())
		}
		if ai.Bounds.X+ai.Bounds.W > portraitDefaultW+1 {
			t.Fatalf("Bili portrait %q overflows %d: %+v", label, portraitDefaultW, ai.Bounds)
		}
	}

	if err := tt.Click("退出小竖屏"); err != nil {
		t.Fatalf("click 退出小竖屏: %v", err)
	}
	tt.Frame()
	if a.portrait || a.alwaysOnTop {
		t.Fatalf("after clicking 退出小竖屏: portrait=%v pin=%v", a.portrait, a.alwaysOnTop)
	}
}

func TestPortraitShortcutListedInSettings(t *testing.T) {
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.openSettings(settingsKeys)
	tt := newTester(a)
	tt.Frame()
	if !tt.HasText("小竖屏") {
		t.Fatalf("小竖屏 shortcut missing from settings: %q", tt.Texts())
	}
}
