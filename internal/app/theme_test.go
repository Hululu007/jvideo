package app

import (
	"image/color"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func colorLuma(c color.RGBA) int {
	return (299*int(c.R) + 587*int(c.G) + 114*int(c.B)) / 1000
}

func TestThemeRadialRevealFromSettings(t *testing.T) {
	grid := stub("精选", 2)
	grid.grid = true
	a := withRoots(&app{pages: []*page{grid}, theme: "dark"})
	a.openSettings(settingsPlay)
	tt := newTester(a)
	tt.SetSize(1000, 700)
	tt.Frame()
	tt.Frame()

	sel, ok := tt.Access("外观主题选择")
	if !ok {
		t.Fatalf("theme select not found; texts=%q", tt.Texts())
	}
	ox := int(sel.Bounds.X + sel.Bounds.W/2)
	oy := int(sel.Bounds.Y + sel.Bounds.H/2)

	// Before switching: both near the theme select (inside settings panel)
	// and at the far bottom-left corner are dark.
	nearX, nearY := max(0, min(999, ox)), min(699, oy+36)
	farX, farY := 12, 688
	before := tt.Image()
	if l := colorLuma(before.RGBAAt(nearX, nearY)); l > 50 {
		t.Fatalf("before switch: near control luma = %d, want dark (<=50)", l)
	}
	if l := colorLuma(before.RGBAAt(farX, farY)); l > 50 {
		t.Fatalf("before switch: far corner luma = %d, want dark (<=50)", l)
	}

	pickTheme := func(option string) {
		t.Helper()
		if err := tt.Click("外观主题选择"); err != nil {
			t.Fatalf("open theme select: %v", err)
		}
		tt.Frame()
		if err := tt.Click(option); err != nil {
			t.Fatalf("click theme option %q: %v", option, err)
		}
		if a.themeFx.capturePending {
			tt.Advance(16 * time.Millisecond)
		}
	}

	// Switch dark -> light: captures old dark frame into GPU canvas and starts
	// a radial reveal on the immediately following frame.
	pickTheme("浅色")
	if a.isDark() {
		t.Fatal("theme did not switch to light after capture")
	}
	if !a.themeFx.revealing || a.themeFx.snap == nil {
		t.Fatalf("expected active reveal: revealing=%v snap=%v", a.themeFx.revealing, a.themeFx.snap != nil)
	}

	// Partway through the reveal (~45ms): pixels near the control are already
	// light while the far bottom-left corner still shows the frozen dark theme.
	tt.Advance(45 * time.Millisecond)
	mid := tt.Image()
	nearLuma := colorLuma(mid.RGBAAt(nearX, nearY))
	farLuma := colorLuma(mid.RGBAAt(farX, farY))
	if nearLuma < 170 {
		t.Fatalf("mid-transition near control (%d,%d) luma = %d, want light (>=170)", nearX, nearY, nearLuma)
	}
	if farLuma > 60 {
		t.Fatalf("mid-transition far corner (%d,%d) luma = %d, want still dark (<=60)", farX, farY, farLuma)
	}

	// Mid-transition rapid reverse switch reverses cleanly without leaking.
	pickTheme("深色")
	if !a.isDark() {
		t.Fatal("second switch did not switch back to dark")
	}
	if !a.themeFx.revealing || a.themeFx.snap == nil {
		t.Fatal("second switch did not start reverse radial reveal")
	}

	// Advance past full duration: reveal settles cleanly and releases snapshot.
	tt.Advance(themeRevealDuration + 50*time.Millisecond)
	if a.themeFx.revealing || a.themeFx.snap != nil || a.themeFx.capturePending {
		t.Fatalf("after completion: revealing=%v snap=%v pending=%v", a.themeFx.revealing, a.themeFx.snap != nil, a.themeFx.capturePending)
	}
	done := tt.Image()
	if l := colorLuma(done.RGBAAt(nearX, nearY)); l > 50 {
		t.Fatalf("after reverse completion near control luma = %d, want dark (<=50)", l)
	}
	if l := colorLuma(done.RGBAAt(farX, farY)); l > 50 {
		t.Fatalf("after reverse completion far corner luma = %d, want dark (<=50)", l)
	}
}

func TestThemeToggleRespectsReducedMotion(t *testing.T) {
	grid := stub("精选", 2)
	grid.grid = true
	a := withRoots(&app{pages: []*page{grid}, theme: "dark"})
	a.openSettings(settingsPlay)
	tt := newTester(a)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.SetSize(1000, 700)
	tt.Frame()

	if err := tt.Click("外观主题选择"); err != nil {
		t.Fatalf("open theme select: %v", err)
	}
	tt.Frame()
	if err := tt.Click("浅色"); err != nil {
		t.Fatalf("click light option: %v", err)
	}
	if a.isDark() {
		t.Fatal("ReducedMotion should switch theme immediately")
	}
	if a.themeFx.capturePending || a.themeFx.revealing || a.themeFx.snap != nil {
		t.Fatalf("ReducedMotion should skip animation: %+v", a.themeFx)
	}
}
