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

func TestThemeRadialRevealFromButton(t *testing.T) {
	grid := stub("精选", 2)
	grid.grid = true
	a := withRoots(&app{pages: []*page{grid}, theme: "dark"})
	tt := newTester(a)
	tt.SetSize(1000, 700)
	tt.Frame()
	tt.Frame()

	btn, ok := tt.Access("切换浅色主题")
	if !ok {
		t.Fatalf("theme toggle button not found; texts=%q", tt.Texts())
	}
	ox := int(btn.Bounds.X + btn.Bounds.W/2)
	oy := int(btn.Bounds.Y + btn.Bounds.H/2)

	// Before clicking: both near the button (just below it on the background)
	// and at the far bottom-left corner are dark.
	nearX, nearY := max(0, min(999, ox)), min(699, oy+40)
	farX, farY := 12, 688
	before := tt.Image()
	if l := colorLuma(before.RGBAAt(nearX, nearY)); l > 40 {
		t.Fatalf("before toggle: near button luma = %d, want dark (<=40)", l)
	}
	if l := colorLuma(before.RGBAAt(farX, farY)); l > 40 {
		t.Fatalf("before toggle: far corner luma = %d, want dark (<=40)", l)
	}

	// Click the theme toggle button: captures old dark frame into GPU canvas
	// and transitions to light on the immediately following frame.
	if err := tt.Click("切换浅色主题"); err != nil {
		t.Fatalf("click theme button: %v", err)
	}
	if a.themeFx.capturePending {
		// Advance one frame to commit the captured snapshot if not already advanced.
		tt.Advance(16 * time.Millisecond)
	}
	if a.isDark() {
		t.Fatal("theme did not switch to light after capture")
	}
	if !a.themeFx.revealing || a.themeFx.snap == nil {
		t.Fatalf("expected active reveal: revealing=%v snap=%v", a.themeFx.revealing, a.themeFx.snap != nil)
	}

	// Partway through the reveal (~60ms): pixels near the button are already
	// light while the far bottom-left corner still shows the frozen dark theme.
	tt.Advance(60 * time.Millisecond)
	mid := tt.Image()
	nearLuma := colorLuma(mid.RGBAAt(nearX, nearY))
	farLuma := colorLuma(mid.RGBAAt(farX, farY))
	if nearLuma < 180 {
		t.Fatalf("mid-transition near button (%d,%d) luma = %d, want light (>=180)", nearX, nearY, nearLuma)
	}
	if farLuma > 60 {
		t.Fatalf("mid-transition far corner (%d,%d) luma = %d, want still dark (<=60)", farX, farY, farLuma)
	}

	// Mid-transition rapid re-click reverses cleanly without panicking or leaking.
	if err := tt.Click("切换深色主题"); err != nil {
		t.Fatalf("second click mid-transition: %v", err)
	}
	tt.Advance(16 * time.Millisecond)
	if !a.isDark() {
		t.Fatal("second click did not switch back to dark")
	}
	if !a.themeFx.revealing || a.themeFx.snap == nil {
		t.Fatal("second click did not start reverse radial reveal")
	}

	// Advance past full duration: reveal settles cleanly and releases snapshot.
	tt.Advance(themeRevealDuration + 50*time.Millisecond)
	if a.themeFx.revealing || a.themeFx.snap != nil || a.themeFx.capturePending {
		t.Fatalf("after completion: revealing=%v snap=%v pending=%v", a.themeFx.revealing, a.themeFx.snap != nil, a.themeFx.capturePending)
	}
	done := tt.Image()
	if l := colorLuma(done.RGBAAt(nearX, nearY)); l > 40 {
		t.Fatalf("after reverse completion near button luma = %d, want dark (<=40)", l)
	}
	if l := colorLuma(done.RGBAAt(farX, farY)); l > 40 {
		t.Fatalf("after reverse completion far corner luma = %d, want dark (<=40)", l)
	}
}

func TestThemeToggleRespectsReducedMotion(t *testing.T) {
	grid := stub("精选", 2)
	grid.grid = true
	a := withRoots(&app{pages: []*page{grid}, theme: "dark"})
	tt := newTester(a)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.SetSize(1000, 700)
	tt.Frame()

	if err := tt.Click("切换浅色主题"); err != nil {
		t.Fatalf("click theme button: %v", err)
	}
	if a.isDark() {
		t.Fatal("ReducedMotion should switch theme immediately")
	}
	if a.themeFx.capturePending || a.themeFx.revealing || a.themeFx.snap != nil {
		t.Fatalf("ReducedMotion should skip animation: %+v", a.themeFx)
	}
}
