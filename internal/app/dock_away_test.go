package app

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// #331: 播放时隐藏侧栏 puts the dock past the window's left edge while a video
// plays, and the video takes its room; the pointer at that edge brings the
// dock back over the page, rather than the mode dock (#197), and leaving it
// puts it away again.
func TestDockAwayWhilePlaying(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 2)}})
	a.loadSettings(file)
	tt := newTester(a)
	settle := func() {
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
	}
	dockButton := func() ui.Rect {
		t.Helper()
		return railButton(t, tt, "下载列表")
	}
	settle()
	caption, _ := tt.Find("@作者")
	if r := dockButton(); r.W == 0 || r.X < dockLeft {
		t.Fatalf("off: the dock at %+v", r)
	}

	for _, label := range []string{"设置", "外观与窗口", "仅播放"} {
		if err := tt.Click(label); err != nil {
			t.Fatalf("%s: %v; %q", label, err, tt.Texts())
		}
		tt.Frame()
	}
	a.settingsOpen = false
	settle()
	moved, _ := tt.Find("@作者")
	if r := dockButton(); r.W > 0 {
		t.Fatalf("on: the dock still at %+v while the video plays", r)
	}
	if got := caption.X - moved.X; got != contentLeft-dockAwayLeft {
		t.Fatalf("on: the video moved %v px left, want the dock's %v", got, contentLeft-dockAwayLeft)
	}

	tt.Move(4, 400)
	settle()
	tt.Move(4, 400)
	settle()
	if r := dockButton(); r.W == 0 || r.X < dockLeft {
		t.Fatalf("pointer at the left edge: the dock at %+v", r)
	}
	if a.edge.open {
		t.Fatal("pointer at the left edge: the mode dock came out over the page's dock")
	}
	tt.Move(600, 400)
	settle()
	if r := dockButton(); r.W > 0 {
		t.Fatalf("pointer gone: the dock still at %+v", r)
	}

	flushTestSettings(t, a)
	next := &app{}
	next.loadSettings(file)
	if next.dockAwayMode != dockAwayPlaying || !next.current().DockAway {
		t.Fatal("仅播放 not read back")
	}
}

func TestDockAwayBrowse(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(file, []byte(`{"dockAway":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := stub("搜索结果", 6)
	p.grid = true
	a := withRoots(&app{pages: []*page{p}})
	a.loadSettings(file)
	tt := ui.NewTester(a.view, 1280, 900)
	settle := func() {
		tt.Frame()
		tt.Advance(time.Second)
		tt.Frame()
	}
	settle()
	if a.dockAwayMode != dockAwayPlaying || a.pageLeft() != contentLeft || railButton(t, tt, "下载列表").W == 0 {
		t.Fatal("legacy dockAway should keep the sidebar visible on grids")
	}
	a.openSettings(settingsLook)
	settle()
	if err := tt.Click("始终"); err != nil {
		t.Fatal(err)
	}
	a.settingsOpen = false
	tt.Move(600, 400)
	settle()
	if a.pageLeft() != dockAwayLeft || railButton(t, tt, "下载列表").W > 0 {
		t.Fatal("始终 left the dock or its space on the grid")
	}
	tt.Move(4, 400)
	settle()
	tt.Move(4, 400)
	settle()
	if railButton(t, tt, "下载列表").W == 0 || a.edge.open || a.pageLeft() != dockAwayLeft {
		t.Fatal("hover should show only the page dock over the grid")
	}
	tt.Move(600, 400)
	settle()
	if railButton(t, tt, "下载列表").W > 0 {
		t.Fatal("the dock did not retract after leaving the edge")
	}
	flushTestSettings(t, a)
	next := &app{}
	next.loadSettings(file)
	if next.dockAwayMode != dockAwayAlways || !next.current().DockAway {
		t.Fatal("始终 not read back")
	}
	for _, mode := range []appMode{modeDouyin, modeHongguo, modeBili, modeNetease, modeFanqie} {
		next.mode = mode
		if next.pageLeft() != dockAwayLeft || !next.dockAway() {
			t.Errorf("%v browse page did not collapse dock", mode)
		}
	}
	next.mode = modeFanqie
	next.fq = &fqApp{stack: []*fqPage{{kind: fqPageReader}}}
	if next.dockAway() {
		t.Fatal("Fanqie reader has no page dock")
	}
	next.fq = nil
	next.split.on, next.split.side = true, modeFanqie
	if next.dockAway() {
		t.Fatal("Fanqie side pane has no page dock")
	}
	next.mode, next.split.zoomed = modeDouyin, true
	if next.dockAway() {
		t.Fatal("zoomed side pane must not reveal the main dock")
	}

	p.playing = true
	if !a.dockAway() || a.pageLeft() != dockAwayLeft {
		t.Fatal("始终 must also hide the dock during playback")
	}
	a.openSettings(settingsLook)
	settle()
	row, ok := tt.Find("自动隐藏侧栏选择")
	if !ok {
		t.Fatal("missing sidebar setting")
	}
	tt.ClickAt(row.X+row.W/6, row.Y+row.H/2)
	tt.Frame()
	flushTestSettings(t, a)
	off := &app{}
	off.loadSettings(file)
	if off.dockAwayMode != dockAwayOff || off.current().DockAway || a.pageLeft() != contentLeft {
		t.Fatal("关闭 did not clear both auto-hide settings")
	}
}

func TestDockAwayBiliImmersiveKeepsEdgeDock(t *testing.T) {
	t.Parallel()
	a, tt, _ := newBiliTestApp(t, &stubBiliService{})
	a.switchMode(modeBili)
	a.biliWatchLayout = "immersive"
	a.dockAwayMode = dockAwayAlways
	a.bili.player = &biliPlayer{pl: players{vp: &fakeHGVideoPlayer{dur: time.Minute}}}
	a.bili.stack = []*biliPage{{kind: biliPagePlayer}}
	tt.SetSize(1280, 900)
	tt.Frame()
	if !a.biliImmersiveStage(nil) {
		t.Fatal("expected immersive Bili stage")
	}
	tt.Move(4, 400)
	tt.Frame()
	tt.Advance(dockDwell + 50*time.Millisecond)
	tt.Frame()
	if !a.edge.open {
		t.Fatal("left edge did not open mode dock in Bili immersive watch with dockAwayAlways")
	}
}
