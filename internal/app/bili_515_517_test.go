package app

import (
	"context"
	"fmt"
	"image"
	"sync"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/media"

	"github.com/egoist/mygo/ui"
)

// #515: Bilibili left dock offers a direct 稍后再看 entry beside 历史 and 下载列表,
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

// Immersive watch mode shares classic mode's full-width top bar and window theme
// background, without floating a gradient overlay across the video stage or
// crowding narrow-window controls.
func TestBiliImmersiveTopBarAlignsWithClassic(t *testing.T) {
	a, tt := newBiliPlayingApp(t, &stubBiliService{})
	a.theme = "light"
	bp := a.bili.player
	bp.paused = true
	bp.drawerOpen = true
	bp.video.Title = "【原神】女皇主C伤害如何！辅助能进哪些队伍？"

	tt.SetSize(1440, 820)
	a.biliWatchLayout = ""
	tt.Frame()
	tt.Frame()

	classicControls := []string{"返回", "切换深色主题", "窗口置顶", "设置"}
	classicRects := make(map[string]ui.Rect, len(classicControls))
	for _, label := range classicControls {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("classic top bar control %q missing", label)
		}
		classicRects[label] = r
	}
	classicPillLeft, okL := tt.Find("经典布局")
	classicPillRight, okR := tt.Find("沉浸布局")
	if !okL || !okR {
		t.Fatalf("classic layout toggle missing: classic=%v immersive=%v", okL, okR)
	}

	a.biliWatchLayout = "immersive"
	tt.Frame()
	tt.Frame()
	immImg := tt.Image()
	if immImg == nil {
		t.Fatal("expected rendered image")
	}

	for _, label := range classicControls {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("immersive top bar control %q missing", label)
		}
		if r != classicRects[label] {
			t.Fatalf("immersive %q %+v != classic %+v", label, r, classicRects[label])
		}
	}
	immPillLeft, okL := tt.Find("经典布局")
	immPillRight, okR := tt.Find("沉浸布局")
	if !okL || !okR {
		t.Fatalf("immersive layout toggle missing: classic=%v immersive=%v", okL, okR)
	}
	if immPillLeft.X != classicPillLeft.X || immPillLeft.Y != classicPillLeft.Y || immPillRight.Y != classicPillRight.Y ||
		immPillRight.X+immPillRight.W != classicPillRight.X+classicPillRight.W {
		t.Fatalf("immersive layout toggle [%+v..%+v] misaligned with classic [%+v..%+v]", immPillLeft, immPillRight, classicPillLeft, classicPillRight)
	}

	// Light mode top bar keeps the clean light window background instead of a dark gradient over video.
	bg := immImg.RGBAAt(24, 24)
	if bg.R < 220 || bg.G < 220 || bg.B < 220 {
		t.Fatalf("expected clean light top bar background at (24,24), got rgba(%d,%d,%d,%d)", bg.R, bg.G, bg.B, bg.A)
	}

	// Verify no top-bar overlap at both wide (1440x820) and narrow (960x620) widths.
	for _, sz := range [][2]int{{1440, 820}, {960, 620}} {
		tt.SetSize(sz[0], sz[1])
		tt.Frame()
		tt.Frame()
		searchRect, ok := tt.Find("搜索")
		if !ok || searchRect.W < 80 {
			t.Fatalf("immersive search box %+v missing or collapsed at %dx%d", searchRect, sz[0], sz[1])
		}
		for _, neighbor := range []string{"经典布局", "沉浸布局", "切换深色主题"} {
			nr, ok := tt.Find(neighbor)
			if !ok {
				t.Fatalf("%q missing at %dx%d", neighbor, sz[0], sz[1])
			}
			if rectsOverlap(searchRect.X, searchRect.Y, searchRect.W, searchRect.H, nr.X, nr.Y, nr.W, nr.H) {
				t.Fatalf("immersive search %+v overlaps %q %+v at %dx%d", searchRect, neighbor, nr, sz[0], sz[1])
			}
		}
	}
}

// #516 / #564: in immersive watch mode, bili-stage reaches window y=0 under an
// auto-hiding full-width floating top bar so dmOverBars flies top-lane danmaku
// from the window's very top edge (both with drawer closed and open alongside
// Windows caption buttons #530/#540), and theater mode keeps y=0 behavior too.
func TestBiliDanmakuOverBarsTopEdge(t *testing.T) {
	t.Parallel()
	a, tt := newBiliPlayingApp(t, &stubBiliService{})
	a.now = tt.Now // keep danmakuLayer late=0 regardless of CI wall-clock load
	open := a.openBiliStream
	a.openBiliStream = func(ctx context.Context, u string, o media.StreamOptions, f bool) (players, error) {
		p, err := open(ctx, u, o, f)
		p.vp = landscapePlayer{p.vp.(*fakeHGVideoPlayer)}
		return p, err
	}
	bp := a.bili.player
	a.biliLoadStream(bp, bp.currentCID(), 0)
	waitUntil(t, a, tt, "landscape stream ready", func() bool { _, ok := bp.pl.vp.(landscapePlayer); return ok && bp.dmLoaded })

	a.biliWatchLayout = "immersive"
	bp.drawerOpen = false
	tt.SetSize(1600, 1000) // 16:10 window with 16:9 video -> black bars above & below picture
	tt.SetTitleBar(ui.TitleBar{Height: 56, Right: 138, Bottom: 56})
	tt.Frame()
	tt.Frame()

	fp := bp.pl.vp.(landscapePlayer).fakeHGVideoPlayer
	fp.mu.Lock()
	fp.pos, fp.playing = 10*time.Second, true
	fp.mu.Unlock()
	bp.paused, bp.dmLoading, bp.dmLoaded = false, false, true
	bp.danmaku = []bili.Danmaku{{At: 9500 * time.Millisecond, Text: "最顶上弹幕测试最顶上弹幕测试", Color: 0xFFFFFF}}

	// Move pointer away from top bar and let the floating top bar auto-hide.
	tt.Move(800, 500)
	tt.Advance(biliImmTopBarHideDelay + 300*time.Millisecond)
	tt.Frame()
	if _, ok := tt.Access("返回"); ok {
		t.Fatal("expected floating top bar auto-hidden while playing away from top")
	}
	if err := tt.Click("经典布局"); err == nil {
		t.Fatal("expected floating top bar not clickable while auto-hidden")
	}

	// With dmOverBars=true in immersive mode (drawer closed), danmaku reaches window y=0 (<30).
	a.dmOverBars = true
	bp.dm = dmField{}
	tt.Frame()
	if minLitY := firstBrightYInBand(tt.Image(), 20, 1580, 0, int(topBarHeight)); minLitY < 0 || minLitY >= 30 {
		t.Fatalf("with dmOverBars=true in immersive mode, expected danmaku near y=0 (<30), got first bright y=%d", minLitY)
	}
	a.dmOverBars = false
	bp.dm = dmField{}
	tt.Frame()
	if yOff := firstBrightYInBand(tt.Image(), 20, 1580, 0, 30); yOff >= 0 {
		t.Fatalf("with dmOverBars=false in immersive mode, expected top 30px clear, got bright pixel at y=%d", yOff)
	}

	// With drawer OPEN on Windows, stage danmaku STILL reaches window y=0 while
	// drawer tabs and 收起侧栏 stay clear below topBarHeight / Windows caption buttons (#540/#530).
	bp.drawerOpen = true
	a.dmOverBars = true
	bp.dm = dmField{}
	tt.Frame()
	tt.Frame()
	stageRight := int(1600 - 14 - a.biliDrawerSideW(1600) - 14)
	if minLitY := firstBrightYInBand(tt.Image(), 20, stageRight-20, 0, int(topBarHeight)); minLitY < 0 || minLitY >= 30 {
		t.Fatalf("with drawer open and dmOverBars=true, expected stage danmaku near y=0 (<30), got first bright y=%d", minLitY)
	}
	for _, label := range []string{"详情", "评论", "推荐", "弹幕", "收起侧栏"} {
		r, ok := tt.Find(label)
		if !ok {
			t.Fatalf("drawer control %q missing while floating top bar hidden", label)
		}
		if r.Y < topBarHeight {
			t.Fatalf("drawer control %q %+v rose above topBarHeight=%d into Windows caption zone", label, r, topBarHeight)
		}
		if rectsOverlap(r.X, r.Y, r.W, r.H, 1600-144, 0, 144, 56) {
			t.Fatalf("drawer control %q %+v overlaps Windows caption buttons", label, r)
		}
	}

	// Pausing while pointer is still away from top reveals the full-width floating top bar.
	bp.paused = true
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if _, ok := tt.Access("返回"); !ok {
		t.Fatal("expected floating top bar visible when playback is paused")
	}

	// Resume playback, let it hide again, then hover near the top edge to reveal and switch back to classic.
	bp.paused = false
	tt.Move(800, 500)
	tt.Advance(biliImmTopBarHideDelay + 300*time.Millisecond)
	tt.Frame()
	if _, ok := tt.Access("返回"); ok {
		t.Fatal("expected floating top bar hidden again after resuming playback")
	}
	tt.Move(200, 20)
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("经典布局"); err != nil {
		t.Fatalf("expected floating top bar clickable on top hover: %v", err)
	}
	tt.Frame()
	if a.biliImmersiveWatch() {
		t.Fatal("expected classic layout restored via floating top bar")
	}

	// Classic layout keeps its fixed top bar visible even while playing away from top.
	tt.Move(800, 500)
	tt.Advance(biliImmTopBarHideDelay + 300*time.Millisecond)
	tt.Frame()
	if _, ok := tt.Access("返回"); !ok {
		t.Fatal("expected classic layout top bar to remain visible while playing away from top")
	}

	// In theater (网页全屏) mode, dmOverBars also flies danmaku from y=0.
	a.theater = true
	bp.drawerOpen = false
	a.dmOverBars = true
	bp.dm = dmField{}
	tt.Frame()
	tt.Move(800, 500)
	tt.Advance(5 * time.Second)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	tt.Frame()
	if minLitY := firstBrightYInBand(tt.Image(), 20, 1580, 0, int(topBarHeight)); minLitY < 0 || minLitY >= 30 {
		t.Fatalf("with dmOverBars=true in theater mode, expected danmaku near y=0 (<30), got first bright y=%d", minLitY)
	}
	a.dmOverBars = false
	bp.dm = dmField{}
	tt.Frame()
	if yOff := firstBrightYInBand(tt.Image(), 20, 1580, 0, 30); yOff >= 0 {
		t.Fatalf("with dmOverBars=false in theater mode, expected top 30px clear, got bright pixel at y=%d", yOff)
	}
}

func firstBrightYInBand(img *image.RGBA, x0, x1, y0, y1 int) int {
	if img == nil {
		return -1
	}
	b := img.Bounds()
	x0 = max(b.Min.X, x0)
	x1 = min(b.Max.X, x1)
	y0 = max(b.Min.Y, y0)
	y1 = min(b.Max.Y, y1)
	for y := y0; y < y1; y++ {
		for x := x0; x < x1; x++ {
			c := img.RGBAAt(x, y)
			if c.R >= 180 && c.G >= 180 && c.B >= 180 {
				return y
			}
		}
	}
	return -1
}

// #517: 排行榜, 观看历史, and 稍后再看 share an adaptive compact multi-column grid
// that scales to 5+ columns on wide screens (2560px) while keeping cover badges,
// watch progress, and 稍后再看's remove button working without opening the video.
func TestBiliCompactGridMultiColumnAndActions(t *testing.T) {
	t.Parallel()

	if got := biliWideCols(500, biliFeedInset(500)); got != 1 {
		t.Fatalf("biliWideCols(500) = %d, want 1", got)
	}
	if got := biliWideCols(1440, biliFeedInset(1440)); got < 4 {
		t.Fatalf("biliWideCols(1440) = %d, want >= 4", got)
	}
	if got := biliWideCols(2560, biliFeedInset(2560)); got < 5 {
		t.Fatalf("biliWideCols(2560) = %d, want >= 5", got)
	}

	var (
		mu         sync.Mutex
		removedAID int64
	)
	rankVideos := make([]bili.Video, 8)
	histItems := make([]bili.HistoryItem, 7)
	wlVideos := make([]bili.Video, 7)
	for i := range rankVideos {
		rankVideos[i] = bili.Video{
			AID: int64(100 + i), BVID: fmt.Sprintf("BV1rk00000%02d", i),
			Title:    fmt.Sprintf("排行紧凑卡%d", i+1),
			Duration: 3 * time.Minute,
			Owner:    bili.Author{Name: fmt.Sprintf("榜单UP%d", i+1)},
			Stat:     bili.Stat{View: 120000},
		}
	}
	for i := range histItems {
		histItems[i] = bili.HistoryItem{
			Video: bili.Video{
				AID: int64(200 + i), BVID: fmt.Sprintf("BV1hs00000%02d", i), CID: int64(2000 + i),
				Title: fmt.Sprintf("历史紧凑卡%d", i+1), Duration: 10 * time.Minute,
				Owner: bili.Author{Name: fmt.Sprintf("历史UP%d", i+1)},
			},
			Progress: 4 * time.Minute,
			Business: "archive",
		}
	}
	for i := range wlVideos {
		wlVideos[i] = bili.Video{
			AID: int64(300 + i), BVID: fmt.Sprintf("BV1wl00000%02d", i), CID: int64(3000 + i),
			Title: fmt.Sprintf("稍后紧凑卡%d", i+1), Duration: 5 * time.Minute,
			Owner: bili.Author{Name: fmt.Sprintf("稍后UP%d", i+1)},
		}
	}

	svc := &stubBiliService{
		loggedIn: true,
		account:  bili.Account{MID: 42, Name: "测试号"},
		rankingFn: func(context.Context, int) ([]bili.Video, error) {
			return rankVideos, nil
		},
		historyFn: func(context.Context, bili.HistoryCursor) (bili.HistoryPage, error) {
			return bili.HistoryPage{Items: histItems}, nil
		},
		watchLaterFn: func(context.Context) ([]bili.Video, error) {
			return wlVideos, nil
		},
		remWatchLaterFn: func(_ context.Context, aid int64) error {
			mu.Lock()
			removedAID = aid
			mu.Unlock()
			return nil
		},
	}

	a, tt, _ := newBiliTestApp(t, svc)
	a.switchMode(modeBili)
	tt.SetSize(2560, 1440)
	tt.Frame()
	waitUntil(t, a, tt, "auth checked", func() bool { return a.bili.authChecked && a.bili.signedIn })

	// 1. 排行榜 at 2560px places 6 cards across row 0 and wraps the 7th to row 1.
	a.biliSelectRoot(biliRootRank)
	waitUntil(t, a, tt, "rank loaded", func() bool { return a.bili.rankList(0).loaded })
	tt.Frame()
	tt.Frame()
	wantCols := biliWideCols(2560, biliFeedInset(2560))
	if wantCols < 5 {
		t.Fatalf("expected >= 5 columns at 2560px, got %d", wantCols)
	}
	first, ok0 := tt.Access("排行紧凑卡1")
	lastInRow, okLast := tt.Access(fmt.Sprintf("排行紧凑卡%d", wantCols))
	nextRow, okNext := tt.Access(fmt.Sprintf("排行紧凑卡%d", wantCols+1))
	if !ok0 || !okLast || !okNext {
		t.Fatalf("rank compact cards missing: first=%v last=%v next=%v", ok0, okLast, okNext)
	}
	if first.Bounds.Y != lastInRow.Bounds.Y {
		t.Fatalf("expected cards 1..%d on same row: #1=%+v #%d=%+v", wantCols, first.Bounds, wantCols, lastInRow.Bounds)
	}
	if nextRow.Bounds.Y <= first.Bounds.Y {
		t.Fatalf("expected card %d wrapped onto row 2: #1=%+v #%d=%+v", wantCols+1, first.Bounds, wantCols+1, nextRow.Bounds)
	}

	// 2. 观看历史 at 2560px shares the same multi-column compact grid and keeps progress text.
	a.biliOpenMineTab(biliMineTabHistory)
	waitUntil(t, a, tt, "history loaded", func() bool { return a.bili.mine.history.loaded })
	tt.Frame()
	tt.Frame()
	h1, okH1 := tt.Access("历史紧凑卡1")
	h5, okH5 := tt.Access("历史紧凑卡5")
	if !okH1 || !okH5 || h1.Bounds.Y != h5.Bounds.Y {
		t.Fatalf("expected >=5 history cards on first row at 2560px: h1=%+v(%v) h5=%+v(%v)", h1.Bounds, okH1, h5.Bounds, okH5)
	}
	if !tt.HasText("看到 04:00") {
		t.Fatalf("expected history progress text shown: %q", tt.Texts())
	}

	// 3. 稍后再看 at 2560px shares the multi-column compact grid; clicking 移除
	// removes the video without opening the player, while clicking a card opens it.
	a.biliOpenMineTab(biliMineTabWatchLater)
	waitUntil(t, a, tt, "watch later loaded", func() bool { return a.bili.mine.watchLaterLoaded })
	tt.Frame()
	tt.Frame()
	w1, okW1 := tt.Access("稍后紧凑卡1")
	w5, okW5 := tt.Access("稍后紧凑卡5")
	if !okW1 || !okW5 || w1.Bounds.Y != w5.Bounds.Y {
		t.Fatalf("expected >=5 watch-later cards on first row at 2560px: w1=%+v(%v) w5=%+v(%v)", w1.Bounds, okW1, w5.Bounds, okW5)
	}
	if err := tt.Click("从稍后再看移除"); err != nil {
		t.Fatalf("click 从稍后再看移除: %v", err)
	}
	waitUntil(t, a, tt, "watch later item removed", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return removedAID == 300
	})
	if a.bili.player != nil {
		t.Fatal("clicking 从稍后再看移除 unexpectedly opened the video player")
	}

	if err := tt.Click("稍后紧凑卡2"); err != nil {
		t.Fatalf("click 稍后紧凑卡2: %v", err)
	}
	tt.Frame()
	if a.bili.player == nil || a.bili.player.video.BVID != "BV1wl0000001" {
		t.Fatalf("expected clicking card 2 to open BV1wl0000001, got %+v", a.bili.player)
	}
}
