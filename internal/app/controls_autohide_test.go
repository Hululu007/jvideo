package app

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestControlsStayVisibleByDefault(t *testing.T) {
	p := stub("推荐", 2)
	p.list[0].v.Duration = 60 * time.Second
	p.list[0].v.Desc = "第一条长视频标题"
	p.list[1].v.Duration = 60 * time.Second
	p.list[1].v.Desc = "第二条长视频标题"
	a := withRoots(&app{pages: []*page{p}})
	tt := newTester(a)

	settle := func(d time.Duration) {
		tt.Advance(d)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
	}
	assertVisible := func(ctx, desc string) {
		t.Helper()
		if _, ok := tt.Find("进度"); !ok {
			t.Fatalf("%s: controls bar should stay visible", ctx)
		}
		if _, ok := tt.Find("@作者"); !ok {
			t.Fatalf("%s: author caption should stay visible", ctx)
		}
		if !tt.HasText(desc) {
			t.Fatalf("%s: description %q should stay visible", ctx, desc)
		}
		if _, ok := tt.Find("听抖音"); !ok {
			t.Fatalf("%s: rail should stay visible", ctx)
		}
		if tt.Cursor() == ui.CursorNone {
			t.Fatalf("%s: cursor should stay visible", ctx)
		}
	}

	tt.Frame()
	bar, ok := tt.Find("进度")
	if !ok {
		t.Fatal("controls should show initially")
	}
	assertVisible("initial load", "第一条长视频标题")

	// Idle while playing with pointer stationary over the video keeps all overlays and cursor visible.
	videoX, videoY := bar.X+bar.W/2, bar.Y-200
	tt.Move(videoX, videoY)
	settle(controlsHideAfter + 500*time.Millisecond)
	assertVisible("idle over video", "第一条长视频标题")

	// Moving pointer off the stage also keeps all overlays visible.
	tt.Move(10, 10)
	settle(controlsHideAfter + 500*time.Millisecond)
	assertVisible("pointer off stage", "第一条长视频标题")

	// Switching videos and idling keeps all overlays visible.
	a.step(1)
	tt.Frame()
	settle(controlsHideAfter + 500*time.Millisecond)
	assertVisible("idle after video switch", "第二条长视频标题")

	// Enabling 清屏 still hides caption/rail and auto-hides the bottom controls bar when idle.
	a.clear = true
	tt.Move(videoX, videoY)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("进度"); !ok {
		t.Fatal("清屏: moving pointer should reveal controls")
	}
	if _, ok := tt.Find("@作者"); ok {
		t.Fatal("清屏: author caption should stay hidden")
	}
	if tt.HasText("第二条长视频标题") {
		t.Fatal("清屏: description should stay hidden")
	}
	if _, ok := tt.Find("听抖音"); ok {
		t.Fatal("清屏: rail should stay hidden")
	}
	settle(controlsHideAfter + 300*time.Millisecond)
	if _, ok := tt.Find("进度"); ok {
		t.Fatal("清屏 idle: controls bar should auto-hide")
	}
	if tt.Cursor() != ui.CursorNone {
		t.Fatalf("清屏 idle: cursor should hide (CursorNone), got %v", tt.Cursor())
	}

	// Exiting 清屏 immediately restores all overlays.
	a.clear = false
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	assertVisible("exit 清屏", "第二条长视频标题")
}

func TestControlsAutoHideAndHoverReveal(t *testing.T) {
	p := stub("推荐", 2)
	p.list[0].v.Duration = 60 * time.Second
	p.list[0].v.Desc = "第一条测试视频"
	p.list[1].v.Duration = 60 * time.Second
	p.list[1].v.Desc = "第二条测试视频"
	a := withRoots(&app{pages: []*page{p}, autoHideHUD: true})
	tt := newTester(a)

	settle := func(d time.Duration) {
		tt.Advance(d)
		tt.Frame()
		tt.Advance(250 * time.Millisecond)
		tt.Frame()
	}
	assertVisible := func(ctx, desc string) {
		t.Helper()
		if _, ok := tt.Find("进度"); !ok {
			t.Fatalf("%s: controls bar should be visible", ctx)
		}
		if _, ok := tt.Find("@作者"); !ok {
			t.Fatalf("%s: author caption should be visible", ctx)
		}
		if !tt.HasText(desc) {
			t.Fatalf("%s: description %q should be visible", ctx, desc)
		}
		if _, ok := tt.Find("听抖音"); !ok {
			t.Fatalf("%s: rail should be visible", ctx)
		}
		if tt.Cursor() == ui.CursorNone {
			t.Fatalf("%s: cursor should be visible", ctx)
		}
	}
	assertHidden := func(ctx, desc string, wantCursorNone bool) {
		t.Helper()
		if _, ok := tt.Find("进度"); ok {
			t.Fatalf("%s: controls bar should be hidden", ctx)
		}
		if _, ok := tt.Find("@作者"); ok {
			t.Fatalf("%s: author caption should be hidden", ctx)
		}
		if tt.HasText(desc) {
			t.Fatalf("%s: description %q should be hidden", ctx, desc)
		}
		if _, ok := tt.Find("听抖音"); ok {
			t.Fatalf("%s: rail should be hidden", ctx)
		}
		if got := tt.Cursor(); wantCursorNone && got != ui.CursorNone {
			t.Fatalf("%s: cursor should be hidden (CursorNone), got %v", ctx, got)
		} else if !wantCursorNone && got == ui.CursorNone {
			t.Fatalf("%s: cursor should be visible outside stage", ctx)
		}
	}

	// Initially on load: controls, caption, description, rail, and cursor are visible.
	tt.Frame()
	bar, ok := tt.Find("进度")
	if !ok {
		t.Fatal("controls should show initially")
	}
	assertVisible("initial load", "第一条测试视频")

	// Idle while playing with pointer stationary over the video hides all overlays and cursor.
	videoX, videoY := bar.X+bar.W/2, bar.Y-200
	tt.Move(videoX, videoY)
	settle(controlsHideAfter + 300*time.Millisecond)
	assertHidden("idle over video", "第一条测试视频", true)

	// Moving pointer over the video reveals all overlays and restores cursor.
	tt.Move(videoX+20, videoY)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	assertVisible("pointer move over video", "第一条测试视频")

	// Hovering over the bottom controls bar keeps HUD visible past timeout.
	tt.Move(bar.X+bar.W/2, bar.Y+bar.H/2)
	settle(controlsHideAfter + 500*time.Millisecond)
	assertVisible("hovering controls bar", "第一条测试视频")

	// Hovering over the right action rail keeps HUD visible past timeout.
	railBtn, ok := tt.Find("听抖音")
	if !ok {
		t.Fatal("expected 听抖音 rail button")
	}
	tt.Move(railBtn.X+railBtn.W/2, railBtn.Y+railBtn.H/2)
	settle(controlsHideAfter + 500*time.Millisecond)
	assertVisible("hovering rail", "第一条测试视频")

	// Hovering over the author caption button keeps HUD visible past timeout.
	authorBtn, ok := tt.Find("@作者")
	if !ok {
		t.Fatal("expected @作者 caption button")
	}
	tt.Move(authorBtn.X+authorBtn.W/2, authorBtn.Y+authorBtn.H/2)
	settle(controlsHideAfter + 500*time.Millisecond)
	assertVisible("hovering author button", "第一条测试视频")

	// Opening the share panel pins HUD visible past timeout even with pointer over the video.
	if err := tt.Click("分享"); err != nil {
		t.Fatalf("click 分享: %v", err)
	}
	tt.Frame()
	tt.Move(videoX, videoY)
	settle(controlsHideAfter + 500*time.Millisecond)
	assertVisible("share panel open", "第一条测试视频")
	a.shareOpen = false
	tt.Frame()

	// Moving pointer off the stage hides overlays and keeps cursor visible.
	tt.Move(10, 10)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	assertHidden("pointer off stage", "第一条测试视频", false)

	// Pausing pins HUD visible and restores cursor even after idling over the video.
	tt.Move(videoX, videoY)
	settle(controlsHideAfter + 300*time.Millisecond)
	assertHidden("idle before pause", "第一条测试视频", true)
	a.paused = true
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	assertVisible("paused", "第一条测试视频")

	// Switching videos reveals HUD for the timeout window, then auto-hides.
	a.paused = false
	a.step(1)
	tt.Frame()
	assertVisible("after video switch", "第二条测试视频")
	settle(controlsHideAfter + 300*time.Millisecond)
	assertHidden("idle after video switch", "第二条测试视频", true)

	// With 清屏 enabled, pointer movement reveals controls and cursor while caption and rail stay hidden.
	a.clear = true
	tt.Move(videoX+10, videoY)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("进度"); !ok {
		t.Fatal("清屏: moving pointer should reveal controls")
	}
	if tt.Cursor() == ui.CursorNone {
		t.Fatal("清屏: moving pointer should reveal cursor")
	}
	if _, ok := tt.Find("@作者"); ok {
		t.Fatal("清屏: author caption should stay hidden")
	}
	if tt.HasText("第二条测试视频") {
		t.Fatal("清屏: description should stay hidden")
	}
	if _, ok := tt.Find("听抖音"); ok {
		t.Fatal("清屏: rail should stay hidden")
	}
	settle(controlsHideAfter + 300*time.Millisecond)
	assertHidden("清屏 idle", "第二条测试视频", true)
}

// #247: 清屏模式 can be toggled in 设置 → 播放 or with J, persists across
// restarts, immediately hides overlays and the bottom controls bar even when
// 自动隐藏界面 is off, and keeps the bar hidden across video switches until the
// pointer moves or hovers the bottom edge.
func TestClearScreenPurePictureAndSetting(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	p := stub("推荐", 2)
	p.list[0].v.Duration = 60 * time.Second
	p.list[0].v.Desc = "纯画面第一条"
	p.list[1].v.Duration = 60 * time.Second
	p.list[1].v.Desc = "纯画面第二条"
	a := withRoots(&app{pages: []*page{p}})
	a.loadSettings(file)
	a.autoHideHUD = false // even with 自动隐藏界面 off, 清屏模式 must hide overlays
	tt := newTester(a)

	// Open settings and toggle 清屏模式 on.
	a.openSettings(settingsPlay)
	tt.Frame()
	anchor, _ := tt.Find("调速步进")
	for i := 0; ; i++ {
		err := tt.Click("清屏模式开关")
		if err == nil {
			break
		}
		if i == 10 {
			t.Fatalf("清屏模式开关 not found: %v", err)
		}
		tt.Wheel(anchor.X, anchor.Y, 0, 120)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	tt.Frame()
	if !a.clear {
		t.Fatal("清屏模式开关 did not enable clear screen")
	}
	a.settingsOpen = false
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	for _, name := range []string{"进度", "@作者", "纯画面第一条", "听抖音"} {
		if _, ok := tt.Find(name); ok {
			t.Fatalf("clear screen enabled: %s should be hidden", name)
		}
	}

	// Switching to the next video keeps pure picture without flashing the controls bar.
	a.step(1)
	tt.Frame()
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	for _, name := range []string{"进度", "@作者", "纯画面第二条", "听抖音"} {
		if _, ok := tt.Find(name); ok {
			t.Fatalf("after video switch in clear screen: %s should stay hidden", name)
		}
	}

	// Moving pointer over the stage still reveals the controls bar on demand.
	tt.Move(650, 400)
	tt.Advance(250 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("进度"); !ok {
		t.Fatal("clear screen: moving pointer should reveal controls bar")
	}

	// Persists across restart and starts cleanly with no controls bar shown.
	a.saveSettings()
	p2 := stub("推荐", 2)
	p2.list[0].v.Duration = 60 * time.Second
	p2.list[0].v.Desc = "重启后第一条"
	reloaded := withRoots(&app{pages: []*page{p2}})
	reloaded.loadSettings(file)
	if !reloaded.clear {
		t.Fatal("reloaded settings lost clearScreen")
	}
	tt2 := newTester(reloaded)
	tt2.Frame()
	for _, name := range []string{"进度", "@作者", "重启后第一条", "听抖音"} {
		if _, ok := tt2.Find(name); ok {
			t.Fatalf("reloaded in clear screen: %s should stay hidden on startup", name)
		}
	}

	// Pressing J toggles clear screen off and restores overlays immediately.
	tt2.Key(0, ui.KeyJ)
	tt2.Frame()
	if reloaded.clear {
		t.Fatal("pressing J did not turn off clear screen")
	}
	tt2.Key(0, ui.KeyJ)
	tt2.Frame()
	tt2.Advance(250 * time.Millisecond)
	tt2.Frame()
	if !reloaded.clear {
		t.Fatal("pressing J again did not turn on clear screen")
	}
	if _, ok := tt2.Find("进度"); ok {
		t.Fatal("pressing J on: controls bar should hide immediately")
	}
}
