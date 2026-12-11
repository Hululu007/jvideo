package app

import (
	"context"
	"testing"
	"time"

	"douyin/internal/bili"
)

// #515: Bilibili left dock offers a direct 稍后再看 entry beside 历史,
// popping any open sub-page, loading Watch Later directly, and keeping 我的 distinct.
func TestBiliDockWatchLaterEntry(t *testing.T) {
	t.Parallel()
	svc := &stubBiliService{
		loggedIn: true,
		account:  bili.Account{MID: 42, Name: "测试号"},
		watchLaterFn: func(context.Context) ([]bili.Video, error) {
			return []bili.Video{{AID: 901, BVID: "BV1wl0000901", Title: "侧栏稍后再看视频", Duration: 3 * time.Minute}}, nil
		},
		historyFn: func(context.Context, bili.HistoryCursor) (bili.HistoryPage, error) {
			return bili.HistoryPage{Items: []bili.HistoryItem{
				{Video: bili.Video{AID: 902, BVID: "BV1hs0000902", Title: "历史里的视频", Duration: 2 * time.Minute}, Business: "archive"},
			}}, nil
		},
	}
	a, tt, _ := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	tt.SetSize(1440, 900)
	tt.Frame()
	waitUntil(t, a, tt, "auth checked", func() bool { return a.bili.authChecked && a.bili.signedIn })
	tt.Frame()

	histBtn, okH := tt.Access("历史")
	wlBtn, okW := tt.Access("稍后再看")
	homeBtn, okHome := tt.Access("首页")
	if !okH || !okW || !okHome {
		t.Fatalf("dock entries missing: 历史=%v 稍后再看=%v 首页=%v", okH, okW, okHome)
	}
	if wlBtn.Bounds.X != histBtn.Bounds.X || !(histBtn.Bounds.Y < wlBtn.Bounds.Y && wlBtn.Bounds.Y < homeBtn.Bounds.Y) {
		t.Fatalf("expected 稍后再看 right under 历史 in dock: hist=%+v wl=%+v home=%+v", histBtn.Bounds, wlBtn.Bounds, homeBtn.Bounds)
	}

	// Clicking 稍后再看 in the dock opens Watch Later directly and loads items.
	if err := tt.Click("稍后再看"); err != nil {
		t.Fatalf("click dock 稍后再看: %v", err)
	}
	waitUntil(t, a, tt, "watch later loaded via dock", func() bool {
		return a.bili.root == biliRootMine && a.bili.mine != nil && a.bili.mine.tab == biliMineTabWatchLater && tt.HasText("侧栏稍后再看视频")
	})

	// Clicking 我的 from 稍后再看 switches off Watch Later to History so the two dock entries stay distinct.
	if err := tt.Click("我的"); err != nil {
		t.Fatalf("click dock 我的: %v", err)
	}
	waitUntil(t, a, tt, "mine switched to history", func() bool {
		return a.bili.root == biliRootMine && a.bili.mine.tab == biliMineTabHistory && tt.HasText("历史里的视频")
	})

	// Pushing a sub-page (UP Space) and clicking the dock's 稍后再看 pops the stack and returns to Watch Later.
	a.biliOpenSpace(99, "某UP", "")
	tt.Frame()
	if len(a.bili.stack) != 1 {
		t.Fatalf("expected space sub-page on stack, got %d", len(a.bili.stack))
	}
	if err := tt.Click("稍后再看"); err != nil {
		t.Fatalf("click dock 稍后再看 from sub-page: %v", err)
	}
	tt.Frame()
	if len(a.bili.stack) != 0 || a.bili.root != biliRootMine || a.bili.mine.tab != biliMineTabWatchLater {
		t.Fatalf("expected stack cleared and Watch Later active, stack=%d root=%v tab=%d", len(a.bili.stack), a.bili.root, a.bili.mine.tab)
	}
}
