package app

import (
	"slices"
	"testing"
)

func TestTextInputContextMenuIsModernChinesePopover(t *testing.T) {
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	tt := newTester(a)

	r, ok := tt.Find("搜索")
	if !ok {
		t.Fatalf("search input not found")
	}
	tt.RightClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()

	got := tt.Menu()
	if !slices.Contains(got, "全选") || !slices.Contains(got, "粘贴") {
		t.Fatalf("expected localized Chinese edit menu items, got %q", got)
	}
	// PopoverMenus draws items directly in the window instead of OS popup menus.
	if !tt.HasText("全选") || !tt.HasText("粘贴") {
		t.Fatalf("expected edit context menu to render as in-app popover, texts=%q", tt.Texts())
	}
}

func TestStageContextMenuActions(t *testing.T) {
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, volume: 0.8})
	tt := newTester(a)

	// Right-click the center of the Douyin video stage.
	tt.RightClickAt(640, 410)
	tt.Frame()

	got := tt.Menu()
	for _, want := range []string{"暂停", "静音", "网页全屏", "全屏", "清屏模式", "复制链接", "在浏览器中打开"} {
		if !slices.Contains(got, want) {
			t.Fatalf("stage context menu missing %q: %q", want, got)
		}
	}
	if !tt.HasText("网页全屏") {
		t.Fatalf("stage context menu did not render as in-app popover")
	}
	if err := tt.ChooseMenuItem("清屏模式"); err != nil {
		t.Fatalf("choose 清屏模式: %v", err)
	}
	tt.Frame()
	if !a.clear {
		t.Fatalf("expected clear mode to toggle on")
	}
	if tt.Menu() != nil {
		t.Fatalf("expected menu to close after selection, still has %q", tt.Menu())
	}

	// Mute toggle from right-click menu.
	tt.RightClickAt(640, 410)
	tt.Frame()
	if err := tt.ChooseMenuItem("静音"); err != nil {
		t.Fatalf("choose 静音: %v", err)
	}
	tt.Frame()
	if !a.muted {
		t.Fatalf("expected muted=true after choosing 静音")
	}
}

func TestPinContextMenuDrawsInApp(t *testing.T) {
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	tt := newTester(a)

	if err := tt.RightClick("窗口置顶"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("透明度 40%") {
		t.Fatalf("pin context menu did not render as in-app popover: %q", tt.Texts())
	}
}
