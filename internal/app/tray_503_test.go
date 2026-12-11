package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo"
)

type fakeTray struct {
	onClick      func()
	onRightClick func()
	menu         *mygo.Menu
	tip          string
	popUps       int
	destroyed    bool
}

func (f *fakeTray) OnClick(fn func()) func() {
	f.onClick = fn
	return func() { f.onClick = nil }
}

func (f *fakeTray) OnRightClick(fn func()) func() {
	f.onRightClick = fn
	return func() { f.onRightClick = nil }
}

func (f *fakeTray) SetMenu(m *mygo.Menu)  { f.menu = m }
func (f *fakeTray) SetToolTip(tip string) { f.tip = tip }
func (f *fakeTray) PopUpMenu()            { f.popUps++ }
func (f *fakeTray) Destroy()              { f.destroyed = true }

func fakeTrayFactory() (func() (trayHandle, error), *[]*fakeTray) {
	var created []*fakeTray
	return func() (trayHandle, error) {
		tr := &fakeTray{}
		created = append(created, tr)
		return tr, nil
	}, &created
}

// #503 in Jvideo: 托盘图标常驻 keeps the icon from launch; left off, the
// icon behaves as before — made on going to the tray and kept until quit —
// and only turning the switch off removes it.
func TestAlwaysShowTrayLifecycle(t *testing.T) {
	factory, created := fakeTrayFactory()
	a := withRoots(&app{
		pages:   []*page{stub("推荐", 1)},
		newTray: factory,
	})

	// Default (alwaysShowTray == false): launch sync creates no tray icon.
	a.syncTray()
	if len(*created) != 0 || a.tray != nil {
		t.Fatalf("expected no tray by default, got created=%d tray=%v", len(*created), a.tray)
	}

	// Hide to tray creates an icon; restore keeps it, as Jvideo always did.
	a.hideToTray()
	if len(*created) != 1 || a.tray == nil || !a.inTray {
		t.Fatalf("after hideToTray: created=%d tray=%v inTray=%v", len(*created), a.tray, a.inTray)
	}
	first := (*created)[0]
	if first.tip != "Jvideo（后台运行）" {
		t.Fatalf("tooltip in the tray = %q", first.tip)
	}
	first.onClick()
	if a.inTray || a.tray != first || first.destroyed {
		t.Fatalf("restore with the setting never touched must keep the icon: inTray=%v sameTray=%v destroyed=%v", a.inTray, a.tray == first, first.destroyed)
	}
	if first.tip != "Jvideo" {
		t.Fatalf("tooltip beside a shown window = %q", first.tip)
	}

	// Turning it on reuses the icon there; off while the window shows removes it.
	a.setAlwaysShowTray(true)
	if len(*created) != 1 || a.tray != first {
		t.Fatalf("setAlwaysShowTray(true) should keep the icon: created=%d", len(*created))
	}
	a.setAlwaysShowTray(false)
	if a.tray != nil || !first.destroyed {
		t.Fatalf("setAlwaysShowTray(false) while visible should destroy tray: tray=%v destroyed=%v", a.tray, first.destroyed)
	}

	// On while visible creates it at once; hide and restore keep it.
	a.setAlwaysShowTray(true)
	if len(*created) != 2 || a.tray == nil {
		t.Fatalf("setAlwaysShowTray(true) did not create tray: created=%d tray=%v", len(*created), a.tray)
	}
	resident := (*created)[1]
	a.hideToTray()
	if len(*created) != 2 || resident.destroyed {
		t.Fatalf("hideToTray should reuse resident tray: created=%d destroyed=%v", len(*created), resident.destroyed)
	}
	resident.onClick()
	if a.inTray || a.tray != resident || resident.destroyed {
		t.Fatalf("tray click restore with alwaysShowTray=true failed: inTray=%v sameTray=%v destroyed=%v", a.inTray, a.tray == resident, resident.destroyed)
	}

	// Off while hidden in the tray keeps the icon until the window comes back.
	a.hideToTray()
	a.setAlwaysShowTray(false)
	if a.tray != resident || resident.destroyed {
		t.Fatalf("disabling alwaysShowTray while hidden must keep tray: sameTray=%v destroyed=%v", a.tray == resident, resident.destroyed)
	}
	a.showFromTray()
	if a.tray != nil || !resident.destroyed {
		t.Fatalf("restoring after disabling alwaysShowTray should destroy tray: tray=%v destroyed=%v", a.tray, resident.destroyed)
	}

	// Quit tears down the icon and refuses making a new one.
	a.setAlwaysShowTray(true)
	if len(*created) != 3 || a.tray == nil {
		t.Fatalf("enable before quit failed: created=%d tray=%v", len(*created), a.tray)
	}
	third := (*created)[2]
	a.quitFn = func() {}
	a.quit()
	if a.tray != nil || !third.destroyed {
		t.Fatalf("quit should destroy resident tray: tray=%v destroyed=%v", a.tray, third.destroyed)
	}
	a.syncTray()
	if a.ensureTray() == nil || len(*created) != 3 {
		t.Fatalf("no tray while quitting: created=%d", len(*created))
	}
}

func TestAlwaysShowTraySettingAndStartup(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	factory, created := fakeTrayFactory()
	a := withRoots(&app{
		pages:   []*page{stub("推荐", 1)},
		newTray: factory,
	})
	a.loadSettings(file)
	if len(*created) != 0 {
		t.Fatal("no tray at launch by default")
	}
	tt := newTester(a)
	tt.SetSize(1024, 720)
	a.openSettings(settingsLook)
	tt.Frame()
	if !tt.HasText("托盘图标常驻") {
		t.Fatalf("settings look page missing 托盘图标常驻: %q", tt.Texts())
	}
	tvClickScrolled(t, a, tt, "托盘图标常驻开关")
	tt.Frame()
	if !a.alwaysShowTray || len(*created) != 1 || a.tray == nil {
		t.Fatalf("enabling 托盘图标常驻 in settings failed: alwaysShowTray=%v created=%d tray=%v", a.alwaysShowTray, len(*created), a.tray)
	}
	flushTestSettings(t, a)
	raw, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(raw), `"alwaysShowTray": true`) {
		t.Fatalf("expected alwaysShowTray persisted, got %s (%v)", raw, err)
	}

	// The next launch makes the icon as the settings load.
	factory2, created2 := fakeTrayFactory()
	next := withRoots(&app{pages: []*page{stub("推荐", 1)}, newTray: factory2})
	next.loadSettings(file)
	if !next.alwaysShowTray || len(*created2) != 1 || next.tray == nil {
		t.Fatalf("launch with alwaysShowTray: on=%v created=%d", next.alwaysShowTray, len(*created2))
	}

	tvClickScrolled(t, a, tt, "托盘图标常驻开关")
	tt.Frame()
	if a.alwaysShowTray || a.tray != nil || !(*created)[0].destroyed {
		t.Fatalf("disabling 托盘图标常驻 in settings did not tear down tray: alwaysShowTray=%v tray=%v destroyed=%v", a.alwaysShowTray, a.tray, (*created)[0].destroyed)
	}
	flushTestSettings(t, a)
	if raw, _ := os.ReadFile(file); strings.Contains(string(raw), "alwaysShowTray") {
		t.Fatalf("off is the default and left out: %s", raw)
	}
}

func TestTrayMenuActions(t *testing.T) {
	factory, created := fakeTrayFactory()
	p := stub("推荐", 1)
	ready(t, p.list[0])
	quitCalled := false
	a := withRoots(&app{
		pages:   []*page{p},
		volume:  0.8,
		newTray: factory,
		quitFn:  func() { quitCalled = true },
	})
	a.setAlwaysShowTray(true)

	findItem := func(label string) *mygo.MenuItem {
		for _, item := range a.trayMenuItems() {
			if item.Label == label {
				return item
			}
		}
		return nil
	}
	menuLabels := func() []string {
		var out []string
		for _, item := range a.trayMenuItems() {
			if item.Label != "" {
				out = append(out, item.Label)
			}
		}
		return out
	}

	// Visible window: menu offers play/pause, mute, show, hide to tray, and quit.
	labels := menuLabels()
	for _, want := range []string{"暂停", "静音", "打开 Jvideo", "隐藏到托盘", "退出"} {
		if !slices.Contains(labels, want) {
			t.Fatalf("visible trayMenuItems() = %v, missing %q", labels, want)
		}
	}

	findItem("暂停").Click(nil, nil)
	if !a.paused || findItem("播放") == nil {
		t.Fatalf("tray 暂停: paused=%v menu=%v", a.paused, menuLabels())
	}
	findItem("播放").Click(nil, nil)
	if a.paused {
		t.Fatal("clicking tray 播放 did not resume playback")
	}

	findItem("静音").Click(nil, nil)
	if !a.muted || findItem("取消静音") == nil {
		t.Fatalf("tray 静音: muted=%v menu=%v", a.muted, menuLabels())
	}
	findItem("取消静音").Click(nil, nil)
	if a.muted {
		t.Fatal("clicking tray 取消静音 did not unmute")
	}

	// Hide to tray pauses (hibernates) and drops 隐藏到托盘 and 播放 while hidden.
	findItem("隐藏到托盘").Click(nil, nil)
	if !a.inTray || !a.paused {
		t.Fatalf("隐藏到托盘 failed: inTray=%v paused=%v", a.inTray, a.paused)
	}
	if got := menuLabels(); slices.Contains(got, "隐藏到托盘") || slices.Contains(got, "播放") {
		t.Fatalf("hidden tray menu = %v", got)
	}

	findItem("打开 Jvideo").Click(nil, nil)
	if a.inTray || a.tray == nil || (*created)[0].destroyed {
		t.Fatalf("打开 Jvideo failed: inTray=%v tray=%v destroyed=%v", a.inTray, a.tray, (*created)[0].destroyed)
	}

	findItem("退出").Click(nil, nil)
	if !quitCalled || a.tray != nil {
		t.Fatalf("tray 退出: quit=%v tray=%v", quitCalled, a.tray)
	}
}
