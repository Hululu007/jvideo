package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// #485 in Jvideo: 未置顶时也应用透明度, off by default, keeps the old rule —
// an unpinned main window opaque and the keys pinning it first; on, the main
// window takes 透明度 pinned or not and the keys leave the pin alone.
func TestSeeThroughUnpinnedSwitch(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.loadSettings(file)
	if a.seeThroughUnpinned {
		t.Fatal("未置顶时也应用透明度 must default off")
	}
	a.setSeeThrough(0.4)
	if got := a.mainWindowOpacity(); got != 1 {
		t.Fatalf("off, unpinned: opacity %v, want 1", got)
	}
	a.alwaysOnTop = true
	if got := a.mainWindowOpacity(); got != 0.6 {
		t.Fatalf("off, pinned: opacity %v, want 0.6", got)
	}
	a.alwaysOnTop = false

	tt := newTester(a)
	tt.SetSize(1024, 720)
	a.openSettings(settingsLook)
	tt.Frame()
	if !tt.HasText("窗口置顶和小窗时生效，也可按 " + seeThroughKeyName + " 或右键置顶按钮") {
		t.Fatalf("透明度's note with the switch off: %q", tt.Texts())
	}
	tvClickScrolled(t, a, tt, "未置顶时也应用透明度开关")
	tt.Frame()
	if !a.seeThroughUnpinned || a.mainWindowOpacity() != 0.6 {
		t.Fatalf("switch on: unpinned=%v opacity=%v", a.seeThroughUnpinned, a.mainWindowOpacity())
	}
	if !tt.HasText("调节主窗口与小窗透明度，也可按 " + seeThroughKeyName + " 或右键置顶按钮") {
		t.Fatalf("透明度's note with the switch on: %q", tt.Texts())
	}
	a.settingsOpen = false
	tt.Frame()

	// The keys change 透明度 without pinning the window now.
	tt.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	tt.Frame()
	if a.alwaysOnTop || a.seeThrough != 0.5 {
		t.Fatalf("keys with the switch on: pinned=%v see-through=%v", a.alwaysOnTop, a.seeThrough)
	}
	// The pin button's 透明度 menu still pins, being the pin's.
	a.pinSeeThrough(0.2)
	if !a.alwaysOnTop {
		t.Fatal("the pin button's 透明度 menu should pin the window")
	}

	flushTestSettings(t, a)
	raw, err := os.ReadFile(file)
	if err != nil || !strings.Contains(string(raw), `"seeThroughUnpinned": true`) {
		t.Fatalf("seeThroughUnpinned not saved: %s (%v)", raw, err)
	}
	next := &app{}
	next.loadSettings(file)
	if !next.seeThroughUnpinned {
		t.Fatal("reloaded settings lost seeThroughUnpinned")
	}
}
