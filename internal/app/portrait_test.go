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
	work := mygo.Rectangle{X: 0, Y: 25, Width: 1920, Height: 1055}

	r := portraitDefaultRect(work, 0, 0, 1, false)
	if r.Width != portraitDefaultW || r.Height != portraitDefaultH {
		t.Fatalf("default size = %dx%d, want %dx%d", r.Width, r.Height, portraitDefaultW, portraitDefaultH)
	}
	wantX := work.X + work.Width - portraitDefaultW - portraitSideMargin
	wantY := work.Y + (work.Height-portraitDefaultH)/2
	if r.X != wantX || r.Y != wantY {
		t.Fatalf("default pos = (%d,%d), want (%d,%d)", r.X, r.Y, wantX, wantY)
	}

	left := portraitDefaultRect(work, 0, 0, 1, true)
	if left.X != work.X+portraitSideMargin || left.Y != wantY {
		t.Fatalf("left-docked = %+v, want X=%d Y=%d", left, work.X+portraitSideMargin, wantY)
	}

	// Short display clamps height and scales width to keep 9:16.
	shortWork := mygo.Rectangle{X: 0, Y: 0, Width: 1366, Height: 600}
	sr := portraitDefaultRect(shortWork, 0, 0, 1, false)
	if sr.Height != 600-2*portraitSideMargin {
		t.Fatalf("short screen height = %d, want %d", sr.Height, 600-2*portraitSideMargin)
	}
	if sr.Width < portraitMinW || sr.Width >= sr.Height {
		t.Fatalf("short screen portrait size invalid: %+v", sr)
	}

	// Secondary monitor offset is respected.
	second := mygo.Rectangle{X: 1920, Y: 0, Width: 1440, Height: 900}
	r2 := portraitDefaultRect(second, 0, 0, 1, false)
	if r2.X != 1920+1440-portraitDefaultW-portraitSideMargin {
		t.Fatalf("secondary monitor X = %d, want %d", r2.X, 1920+1440-portraitDefaultW-portraitSideMargin)
	}

	// Saved bounds on-screen are reused; off-screen saved bounds fall back to default.
	saved := mygo.Rectangle{X: 100, Y: 120, Width: 360, Height: 640}
	if got := portraitBoundsFor(work, 0, 0, 1, saved); got != saved {
		t.Fatalf("saved on-screen = %+v, want %+v", got, saved)
	}
	offscreen := mygo.Rectangle{X: 5000, Y: 100, Width: 360, Height: 640}
	if got := portraitBoundsFor(work, 0, 0, 1, offscreen); got != r {
		t.Fatalf("off-screen fallback = %+v, want %+v", got, r)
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

	if tt.HasText("设置") {
		t.Fatalf("regular chrome should hide in portrait mode: %q", tt.Texts())
	}
	for _, label := range []string{"播放", "音量", "退出小竖屏", "取消置顶"} {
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
	for _, label := range []string{"播放", "音量", "退出小竖屏"} {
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
