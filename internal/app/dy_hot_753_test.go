package app

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

func clickSettingsScrolled(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	for range 50 {
		err := tt.Click(label)
		if err == nil {
			return
		}
		if msg := err.Error(); !strings.Contains(msg, "outside the window") && !strings.Contains(msg, "no visible area") {
			t.Fatal(err)
		}
		dy := float32(120)
		if r, ok := tt.Find(label); ok && r.Y < 300 {
			dy = -120
		}
		tt.Scroll(600, 360, 0, dy)
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	t.Fatalf("could not scroll %q into view", label)
}

// 隐藏抖音热搜 takes 热搜 out of the search dropdown and keeps it out after a
// restart (#753).
func TestHideDouyinHotFromSettingsPersists(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "settings.json")
	feed := stub("推荐", 2)
	a := withRoots(&app{
		feed:  feed,
		picks: stub("精选", 2),
		pages: []*page{feed},
	})
	a.loadSettings(file)
	a.hot = []dy.Hot{{Word: "热搜第一", Value: 120000}}
	tt := newTesterSized(a, 1280, 820)
	tt.Frame()
	if err := tt.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("抖音热搜") || !tt.HasText("热搜第一") {
		t.Fatalf("热搜 missing before hiding: %q", tt.Texts())
	}

	a.openModeSettings(modeDouyin)
	tt.Frame()
	clickSettingsScrolled(t, tt, "隐藏抖音热搜开关")
	tt.Frame()
	if !a.hideDouyinHot || a.hot != nil {
		t.Fatalf("after the switch: hideDouyinHot=%v hot=%v, want true and none", a.hideDouyinHot, a.hot)
	}
	a.settingsOpen = false
	tt.Frame()
	if err := tt.Click("搜索"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if tt.HasText("抖音热搜") || tt.HasText("热搜第一") {
		t.Fatal("热搜 still offered with 热搜 hidden")
	}

	flushTestSettings(t, a)
	reloaded := &app{}
	reloaded.loadSettings(file)
	if !reloaded.hideDouyinHot {
		t.Fatal("hideDouyinHot not kept across a restart")
	}
	reloaded.hot = []dy.Hot{{Word: "热搜第一"}}
	reloaded.loadDouyinHot()
	if reloaded.hot != nil {
		t.Fatalf("hot = %v loaded while hidden", reloaded.hot)
	}
}

// Hiding the sidebar page 抖音 is at takes it to the first page still shown
// (#753).
func TestDouyinDockHidingCurrentPageLeavesIt(t *testing.T) {
	t.Parallel()
	a := fullDouyinDockApp(t, true)
	a.loadSettings(filepath.Join(t.TempDir(), "settings.json"))
	tt := newTesterSized(a, 1100, 820)
	a.openModeSettings(modeDouyin)
	tt.Frame()
	clickSettingsScrolled(t, tt, "显示 推荐")
	tt.Frame()
	if a.pages[0] != a.picks {
		t.Fatalf("root after hiding 推荐 = %q, want 精选", a.pages[0].title)
	}
	clickSettingsScrolled(t, tt, "显示 关注")
	tt.Frame()
	if a.pages[0] != a.picks {
		t.Fatalf("hiding another page moved the root to %q", a.pages[0].title)
	}
}
