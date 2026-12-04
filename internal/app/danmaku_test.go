package app

import (
	"fmt"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/hg"
)

func TestDanmakuFieldPruneBounded(t *testing.T) {
	a := &app{}
	var f dmField

	const total = 10000
	list := make([]dy.Danmaku, total)
	for i := range total {
		list[i] = dy.Danmaku{
			At:   time.Duration(i) * 100 * time.Millisecond,
			Text: fmt.Sprintf("弹幕内容-%d", i),
		}
	}

	const flightDur = 8 * time.Second
	for step := 1; step <= total/10; step++ {
		at := time.Duration(step) * time.Second
		flyDanmakuIn(a, &f, list, sameDanmaku, at, 1280, 720, flightDur, dmPointer{})
		if len(f.lane) > dmPruneLaneLimit {
			t.Fatalf("at %v: len(f.lane) = %d, want <= %d", at, len(f.lane), dmPruneLaneLimit)
		}
		if len(f.group) > dmPruneLaneLimit {
			t.Fatalf("at %v: len(f.group) = %d, want <= %d", at, len(f.group), dmPruneLaneLimit)
		}
		if len(f.repeat) > dmPruneRepeatLimit {
			t.Fatalf("at %v: len(f.repeat) = %d, want <= %d", at, len(f.repeat), dmPruneRepeatLimit)
		}
	}

	// Verify held comments are preserved by prune until released.
	heldDM := dy.Danmaku{At: 0, Text: "悬停保留弹幕"}
	f.lane[heldDM] = 0
	f.group[heldDM] = &dmGroup{d: heldDM, n: 1}
	f.held = map[dy.Danmaku]*dmHeld{heldDM: {since: time.Second, still: true}}
	f.prune(2000*time.Second, flightDur)
	if _, ok := f.lane[heldDM]; !ok {
		t.Fatal("prune removed held comment from f.lane")
	}
	if _, ok := f.group[heldDM]; !ok {
		t.Fatal("prune removed held comment from f.group")
	}
	delete(f.held, heldDM)
	f.prune(2000*time.Second, flightDur)
	if _, ok := f.lane[heldDM]; ok {
		t.Fatal("prune failed to remove expired unheld comment from f.lane")
	}
	if _, ok := f.group[heldDM]; ok {
		t.Fatal("prune failed to remove expired unheld comment from f.group")
	}
}

func TestBiliLiveDanmakuTrimPrunesField(t *testing.T) {
	a := &app{}
	lp := &biliLivePlayer{
		startedAt: time.Now().Add(-20 * time.Minute),
	}

	const total = biliLiveMaxMessages * 4
	for i := range total {
		// Advance startedAt backwards so each event has a monotonically increasing `at`.
		lp.startedAt = lp.startedAt.Add(-200 * time.Millisecond)
		a.biliHandleLiveEvent(lp, bili.LiveEvent{
			Kind:  bili.LiveEventDanmaku,
			User:  "观众",
			Text:  fmt.Sprintf("直播弹幕-%d", i),
			Color: 0xFFFFFF,
		})
		if i%20 == 0 {
			at := time.Since(lp.startedAt)
			flyDanmakuArea(a, &lp.dm, lp.screenDMs, func(d bili.Danmaku) dy.Danmaku {
				return dy.Danmaku{At: d.At, Text: d.Text}
			}, at, 1280, 720, dmPointer{})
		}
	}

	if len(lp.screenDMs) > biliLiveMaxMessages {
		t.Fatalf("len(lp.screenDMs) = %d, want <= %d", len(lp.screenDMs), biliLiveMaxMessages)
	}
	if len(lp.dm.lane) > biliLiveMaxMessages {
		t.Fatalf("len(lp.dm.lane) = %d, want <= %d", len(lp.dm.lane), biliLiveMaxMessages)
	}
	if len(lp.dm.group) > biliLiveMaxMessages {
		t.Fatalf("len(lp.dm.group) = %d, want <= %d", len(lp.dm.group), biliLiveMaxMessages)
	}
	if len(lp.dm.repeat) > dmPruneRepeatLimit {
		t.Fatalf("len(lp.dm.repeat) = %d, want <= %d", len(lp.dm.repeat), dmPruneRepeatLimit)
	}
}

func TestDanmakuClearCanvasesOnModeSwitchAndStop(t *testing.T) {
	a, _, _ := newBiliTestApp(t, &stubBiliService{})
	seedCaches := func() {
		sh := a.danmakuText("测试弹幕画布释放")
		if a.dmSprites.m == nil {
			a.dmSprites.m = map[*dmShaped]*dmSprite{}
		}
		a.dmSprites.m[sh] = &dmSprite{sh: sh}
		a.danmakuBadge(2)
		a.danmakuBadge(12)
		if len(a.dmSprites.m) == 0 || len(a.dmBadges) == 0 {
			t.Fatal("failed to seed dmSprites and dmBadges")
		}
	}
	assertCleared := func(what string) {
		t.Helper()
		if len(a.dmSprites.m) != 0 {
			t.Fatalf("%s left %d dmSprites retained", what, len(a.dmSprites.m))
		}
		if len(a.dmBadges) != 0 {
			t.Fatalf("%s left %d dmBadges retained", what, len(a.dmBadges))
		}
	}

	// Direct clearDanmakuCanvases clears both sprites and badges.
	seedCaches()
	a.clearDanmakuCanvases()
	assertCleared("clearDanmakuCanvases")

	// Switching modes clears both sprites and badges.
	seedCaches()
	a.switchMode(modeBili)
	assertCleared("switchMode")

	// Stopping players clears both sprites and badges.
	seedCaches()
	a.biliStopPlayer()
	assertCleared("biliStopPlayer")

	seedCaches()
	a.biliStopLive()
	assertCleared("biliStopLive")

	seedCaches()
	a.hgStopPlayer()
	assertCleared("hgStopPlayer")
}

func TestLongVideoReplayResetsDanmakuLanes(t *testing.T) {
	opening := []dy.Danmaku{{At: 1 * time.Second, Text: "片头弹幕"}}
	ending := make([]dy.Danmaku, 600)
	for i := range ending {
		ending[i] = dy.Danmaku{
			At:   10*time.Minute + time.Duration(i)*200*time.Millisecond,
			Text: fmt.Sprintf("片尾弹幕-%d", i),
		}
	}
	list := append(append([]dy.Danmaku(nil), opening...), ending...)

	// Bilibili replay after finishing.
	bp := &biliPlayer{
		video:    bili.Video{BVID: "BV1replay"},
		pl:       players{vp: &fakeHGVideoPlayer{dur: 12 * time.Minute, pos: 12 * time.Minute}},
		finished: true,
	}
	a := withRoots(&app{mode: modeBili, pages: []*page{stub("feed", 1)}, bili: &biliApp{player: bp}})
	// Simulate pruned field whose laneUntil sits near the end of the video.
	if flying, _ := flyDanmakuIn(a, &bp.dm, list, sameDanmaku, 12*time.Minute, 1280, 720, 8*time.Second, dmPointer{}); len(flying) == 0 {
		t.Fatal("expected ending danmaku to fly")
	}
	a.biliTogglePlay()
	if flying, _ := flyDanmakuIn(a, &bp.dm, list, sameDanmaku, 2*time.Second, 1280, 720, 8*time.Second, dmPointer{}); len(flying) == 0 || flying[0].d.Text != "片头弹幕" {
		t.Fatalf("bili replay opening danmaku missing: %+v", flying)
	}

	// Hongguo replay after finishing.
	hp := &hgPlayer{
		episodes: []hg.Episode{{ID: "ep1", Duration: 12 * time.Minute}},
		pl:       players{vp: &fakeHGVideoPlayer{dur: 12 * time.Minute, pos: 12 * time.Minute}},
		finished: true,
	}
	a.mode, a.hg = modeHongguo, &hgApp{player: hp}
	_, _ = flyDanmakuIn(a, &hp.dm, list, sameDanmaku, 12*time.Minute, 1280, 720, 8*time.Second, dmPointer{})
	a.hgTogglePlay()
	if flying, _ := flyDanmakuIn(a, &hp.dm, list, sameDanmaku, 2*time.Second, 1280, 720, 8*time.Second, dmPointer{}); len(flying) == 0 || flying[0].d.Text != "片头弹幕" {
		t.Fatalf("hg replay opening danmaku missing: %+v", flying)
	}

}
