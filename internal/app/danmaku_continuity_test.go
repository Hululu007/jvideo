package app

import (
	"fmt"
	"math"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/dy"
)

func indexFlyingByText(flying []dmFlying) map[string]dmFlying {
	m := make(map[string]dmFlying, len(flying))
	for _, fl := range flying {
		m[fl.bullet.Text] = fl
	}
	return m
}

func assertNearX(t *testing.T, label string, got, want, tol float32) {
	t.Helper()
	if diff := float32(math.Abs(float64(got - want))); diff > tol {
		t.Fatalf("%s: x=%.3f, want %.3f (diff=%.3f > %.3f)", label, got, want, diff, tol)
	}
}

// #511: entering 2x speed (and returning to 1x, or stepping 1x -> 1.5x -> 0.75x)
// must preserve every in-flight bullet's exact lane and pixel position with
// zero layout rebuild, zero resurrected already-exited bullets, smooth
// continued movement, and collision-free lane tails for subsequent bullets.
func TestDanmakuSpeedChangeContinuityDouyinAndBili(t *testing.T) {
	t.Parallel()
	const (
		w float32 = 1280
		h float32 = 720
	)

	t.Run("Douyin_1x_2x_1x_and_no_resurrection", func(t *testing.T) {
		t.Parallel()
		a := &app{mode: modeDouyin, speeds: [modeCount]float64{1}}
		s := &slot{
			danmaku: []dy.Danmaku{
				{At: 1 * time.Second, Text: "早已飞完弹幕"}, // exits at 9s under 1x
				{At: 6 * time.Second, Text: "老弹幕一"},   // 50% across at 10s
				{At: 6500 * time.Millisecond, Text: "重复刷屏"},
				{At: 6700 * time.Millisecond, Text: "重复刷屏"},
				{At: 8 * time.Second, Text: "老弹幕二"},   // 25% across at 10s
				{At: 10500 * time.Millisecond, Text: "二倍速新弹幕"},
				{At: 13500 * time.Millisecond, Text: "切回一倍速新弹幕"},
			},
		}

		// Play at 1x up to 10s so "早已飞完弹幕" crosses and exits while the rest are mid-flight.
		for _, at := range []time.Duration{2 * time.Second, 7 * time.Second, 10 * time.Second} {
			flyDanmakuArea(a, &s.dm, s.danmaku, sameDanmaku, at, w, h, dmPointer{})
		}
		before2x, _ := flyDanmakuArea(a, &s.dm, s.danmaku, sameDanmaku, 10*time.Second, w, h, dmPointer{})
		mBefore := indexFlyingByText(before2x)
		if _, leaked := mBefore["早已飞完弹幕"]; leaked {
			t.Fatalf("at 10s (1x): already-exited bullet still visible: %+v", mBefore["早已飞完弹幕"])
		}
		for _, name := range []string{"老弹幕一", "重复刷屏", "老弹幕二"} {
			if _, ok := mBefore[name]; !ok {
				t.Fatalf("at 10s (1x): missing expected active bullet %q in %+v", name, mBefore)
			}
		}
		if mBefore["重复刷屏"].n != 2 {
			t.Fatalf("at 10s (1x): expected 重复刷屏×2, got %+v", mBefore["重复刷屏"])
		}

		// Switch to 2x at 10s: zero lane change, <0.5px position continuity, zero resurrection.
		a.speeds[modeDouyin] = 2
		at2xSameFrame, _ := flyDanmakuArea(a, &s.dm, s.danmaku, sameDanmaku, 10*time.Second, w, h, dmPointer{})
		m2x := indexFlyingByText(at2xSameFrame)
		if _, resurrected := m2x["早已飞完弹幕"]; resurrected {
			t.Fatalf("1x -> 2x resurrected already-exited bullet: %+v", m2x["早已飞完弹幕"])
		}
		if len(m2x) != len(mBefore) {
			t.Fatalf("1x -> 2x bullet count changed: before=%d after=%d (%+v)", len(mBefore), len(m2x), m2x)
		}
		for name, prev := range mBefore {
			cur, ok := m2x[name]
			if !ok {
				t.Fatalf("1x -> 2x dropped active bullet %q", name)
			}
			if cur.y != prev.y {
				t.Fatalf("1x -> 2x changed lane of %q: y %.1f -> %.1f", name, prev.y, cur.y)
			}
			assertNearX(t, "1x -> 2x "+name, cur.x, prev.x, 0.5)
			if cur.n != prev.n {
				t.Fatalf("1x -> 2x lost repeat count of %q: %d -> %d", name, prev.n, cur.n)
			}
		}

		// Advance 3s video time at 2x (= 1.5s real time) -> 13s: bullets move smoothly left
		// at exact 2x-compensated real speed and "二倍速新弹幕" enters cleanly.
		at13, _ := flyDanmakuArea(a, &s.dm, s.danmaku, sameDanmaku, 13*time.Second, w, h, dmPointer{})
		m13 := indexFlyingByText(at13)
		for _, name := range []string{"老弹幕一", "老弹幕二"} {
			cur, ok := m13[name]
			if !ok {
				t.Fatalf("at 13s (2x): active bullet %q vanished prematurely", name)
			}
			if cur.y != mBefore[name].y {
				t.Fatalf("at 13s (2x): %q changed lane: %.1f -> %.1f", name, mBefore[name].y, cur.y)
			}
			tw := a.danmakuText(name).w
			wantX := mBefore[name].x - float32(3*time.Second)/float32(16*time.Second)*(w+tw)
			assertNearX(t, "at 13s (2x) "+name, cur.x, wantX, 0.5)
		}
		if _, ok := m13["二倍速新弹幕"]; !ok {
			t.Fatalf("at 13s (2x): 二倍速新弹幕 did not enter: %+v", m13)
		}

		// Switch back 2x -> 1x at 13s AND prune expired source entries:
		// Note "老弹幕一" has original b.At=6s <= 13s - 8s (5s) -> would vanish if scan relied on b.At!
		// Wait: at 13s its progress is 50% + 3/16 = 68.75% (still 31.25% left = 2.5s at 1x).
		a.speeds[modeDouyin] = 1
		s.pruneDanmaku(13*time.Second, a.dmVideoFlight())
		at1xBack, _ := flyDanmakuArea(a, &s.dm, s.danmaku, sameDanmaku, 13*time.Second, w, h, dmPointer{})
		m1xBack := indexFlyingByText(at1xBack)
		for name, prev := range m13 {
			cur, ok := m1xBack[name]
			if !ok {
				t.Fatalf("2x -> 1x dropped active bullet %q (even after pruneDanmaku)", name)
			}
			if cur.y != prev.y {
				t.Fatalf("2x -> 1x changed lane of %q: %.1f -> %.1f", name, prev.y, cur.y)
			}
			assertNearX(t, "2x -> 1x "+name, cur.x, prev.x, 0.5)
		}

		// Advance 1s at 1x (13s -> 14s): continues moving smoothly and exits naturally later.
		at14, _ := flyDanmakuArea(a, &s.dm, s.danmaku, sameDanmaku, 14*time.Second, w, h, dmPointer{})
		m14 := indexFlyingByText(at14)
		for _, name := range []string{"老弹幕一", "老弹幕二", "二倍速新弹幕"} {
			cur, ok := m14[name]
			if !ok {
				t.Fatalf("at 14s (1x): bullet %q vanished early", name)
			}
			if cur.y != m13[name].y {
				t.Fatalf("at 14s (1x): %q changed lane: %.1f -> %.1f", name, m13[name].y, cur.y)
			}
			tw := a.danmakuText(name).w
			wantX := m13[name].x - float32(time.Second)/float32(8*time.Second)*(w+tw)
			assertNearX(t, "at 14s (1x) "+name, cur.x, wantX, 0.5)
		}
		if _, ok := m14["切回一倍速新弹幕"]; !ok {
			t.Fatalf("at 14s (1x): 切回一倍速新弹幕 did not enter")
		}

		// After all bullets finish crossing (25s), rescaled maps clean up completely.
		at25, _ := flyDanmakuArea(a, &s.dm, s.danmaku, sameDanmaku, 25*time.Second, w, h, dmPointer{})
		if len(at25) != 0 || len(s.dm.start) != 0 {
			t.Fatalf("at 25s: expected all bullets exited and f.start drained, got flying=%d start=%d", len(at25), len(s.dm.start))
		}
	})

	t.Run("Bili_1x_1.5x_0.75x_scroll_and_pinned_and_tail_spacing", func(t *testing.T) {
		t.Parallel()
		a := &app{mode: modeBili, dmMergeOff: true}
		a.speeds[modeBili] = 1
		var f dmField

		bullets := []dmBullet{
			{At: 1 * time.Second, Text: "已过旧弹幕", Mode: dmModeScroll, Seq: 1},
			{At: 6 * time.Second, Text: "滚动弹幕A", Mode: dmModeScroll, Seq: 2},
			{At: 8 * time.Second, Text: "滚动弹幕B", Mode: dmModeScroll, Seq: 3},
			{At: 8500 * time.Millisecond, Text: "顶部置顶", Mode: dmModeTop, Seq: 4},
			{At: 9 * time.Second, Text: "底部置顶", Mode: dmModeBottom, Seq: 5},
			// Arrives right after 1x -> 1.5x at 10s, immediately behind 滚动弹幕B if tail were lost:
			{At: 10100 * time.Millisecond, Text: "紧随其后的长长长长长长长长弹幕", Mode: dmModeScroll, Seq: 6},
		}

		// Advance at 1x to 10s.
		flyDanmakuBullets(a, &f, bullets, 2*time.Second, w, h, dmPointer{})
		before, _ := flyDanmakuBullets(a, &f, bullets, 10*time.Second, w, h, dmPointer{})
		mBefore := indexFlyingByText(before)
		if _, leaked := mBefore["已过旧弹幕"]; leaked {
			t.Fatalf("at 10s: 已过旧弹幕 should have exited")
		}
		if len(mBefore) != 4 {
			t.Fatalf("at 10s: want 4 active bullets, got %d: %+v", len(mBefore), mBefore)
		}

		// Step 1x -> 1.5x at 10s.
		a.speeds[modeBili] = 1.5
		at15x, _ := flyDanmakuBullets(a, &f, bullets, 10*time.Second, w, h, dmPointer{})
		m15x := indexFlyingByText(at15x)
		if _, resurrected := m15x["已过旧弹幕"]; resurrected {
			t.Fatal("1x -> 1.5x resurrected 已过旧弹幕")
		}
		for name, prev := range mBefore {
			cur, ok := m15x[name]
			if !ok {
				t.Fatalf("1x -> 1.5x dropped %q", name)
			}
			if cur.y != prev.y {
				t.Fatalf("1x -> 1.5x changed lane of %q: %.1f -> %.1f", name, prev.y, cur.y)
			}
			assertNearX(t, "1x -> 1.5x "+name, cur.x, prev.x, 0.5)
		}

		// At 10.2s (1.5x): check new long bullet respects lane tails and never overlaps existing bullets on the same lane.
		at102, _ := flyDanmakuBullets(a, &f, bullets, 10200*time.Millisecond, w, h, dmPointer{})
		m102 := indexFlyingByText(at102)
		newB, ok := m102["紧随其后的长长长长长长长长弹幕"]
		if !ok {
			t.Fatal("new bullet after 1.5x change did not spawn")
		}
		for _, prevName := range []string{"滚动弹幕A", "滚动弹幕B"} {
			prev := m102[prevName]
			if prev.y == newB.y {
				prevRight := prev.x + a.danmakuText(prevName).w
				if prevRight+dmGap > newB.x+0.5 {
					t.Fatalf("new bullet overlapped %q in lane y=%.0f: prevRight=%.1f newX=%.1f", prevName, prev.y, prevRight, newB.x)
				}
			}
		}

		// Step 1.5x -> 0.75x at 10.2s: pinned and scrolling bullets keep exact lanes & x.
		a.speeds[modeBili] = 0.75
		at075x, _ := flyDanmakuBullets(a, &f, bullets, 10200*time.Millisecond, w, h, dmPointer{})
		m075x := indexFlyingByText(at075x)
		for name, prev := range m102 {
			cur, ok := m075x[name]
			if !ok {
				t.Fatalf("1.5x -> 0.75x dropped %q", name)
			}
			if cur.y != prev.y {
				t.Fatalf("1.5x -> 0.75x changed lane of %q: %.1f -> %.1f", name, prev.y, cur.y)
			}
			assertNearX(t, "1.5x -> 0.75x "+name, cur.x, prev.x, 0.5)
		}

		// Advance 0.5s at 0.75x (flightDur=6s): scrolling bullets move smoothly left, pinned stay centered.
		at107, _ := flyDanmakuBullets(a, &f, bullets, 10700*time.Millisecond, w, h, dmPointer{})
		m107 := indexFlyingByText(at107)
		for _, name := range []string{"滚动弹幕A", "滚动弹幕B"} {
			tw := a.danmakuText(name).w
			wantX := m075x[name].x - float32(500*time.Millisecond)/float32(6*time.Second)*(w+tw)
			assertNearX(t, "at 10.7s (0.75x) "+name, m107[name].x, wantX, 0.5)
		}
		for _, pin := range []string{"顶部置顶", "底部置顶"} {
			if m107[pin].y != m075x[pin].y || m107[pin].x != m075x[pin].x {
				t.Fatalf("pinned %q jumped after 0.75x: %+v -> %+v", pin, m075x[pin], m107[pin])
			}
		}
	})

	t.Run("BiliFly_1x_to_2x_frame_stepping_no_stall", func(t *testing.T) {
		t.Parallel()
		vp := &fakeHGVideoPlayer{dur: 2 * time.Minute, pos: 10 * time.Second}
		bp := &biliPlayer{
			video: bili.Video{BVID: "BV1speed"},
			pl:    players{vp: vp},
			danmaku: []bili.Danmaku{
				{At: 6 * time.Second, Text: "B站连续弹幕1"},
				{At: 7 * time.Second, Text: "B站连续弹幕2"},
			},
		}
		a := withRoots(&app{mode: modeBili, pages: []*page{stub("推荐", 1)}, bili: &biliApp{player: bp}})
		a.speeds[modeBili] = 1

		f0, _ := a.biliFly(bp, w, h, 0, dmPointer{})
		m0 := indexFlyingByText(f0)
		if len(m0) != 2 {
			t.Fatalf("initial biliFly: got %d bullets, want 2", len(m0))
		}

		// Enter 2x speed and step 3 frames (16.7ms real = 33.3ms video per frame).
		a.speeds[modeBili] = 2
		prev := m0
		for frame := 1; frame <= 3; frame++ {
			vp.setPos(10*time.Second + time.Duration(frame)*33*time.Millisecond)
			curList, _ := a.biliFly(bp, w, h, 0, dmPointer{})
			cur := indexFlyingByText(curList)
			for name, p := range prev {
				c, ok := cur[name]
				if !ok {
					t.Fatalf("frame %d dropped %q", frame, name)
				}
				if c.y != p.y {
					t.Fatalf("frame %d changed lane of %q: %.1f -> %.1f", frame, name, p.y, c.y)
				}
				// Every frame advances strictly left by ~16.5ms/8s*(w+tw) (~2.8px), never stalled or jumping.
				step := p.x - c.x
				if step <= 0.5 || step > 8 {
					t.Fatalf("frame %d %q abnormal step dx=%.3f (prev=%.2f cur=%.2f)", frame, name, step, p.x, c.x)
				}
			}
			prev = cur
		}
	})

	t.Run("DanmakuStyleSpeedSlider_smooth_without_reset", func(t *testing.T) {
		t.Parallel()
		a := &app{mode: modeDouyin, speeds: [modeCount]float64{1}}
		var f dmField
		list := make([]dy.Danmaku, 4)
		for i := range list {
			list[i] = dy.Danmaku{At: time.Duration(4+i) * time.Second, Text: fmt.Sprintf("调速弹幕-%d", i)}
		}
		before, _ := flyDanmakuArea(a, &f, list, sameDanmaku, 8*time.Second, w, h, dmPointer{})
		mBefore := indexFlyingByText(before)
		st := a.danmakuStyle()
		st.Speed = 1.5
		a.setDanmakuStyle(st)
		after, _ := flyDanmakuArea(a, &f, list, sameDanmaku, 8*time.Second, w, h, dmPointer{})
		mAfter := indexFlyingByText(after)
		if len(mAfter) != len(mBefore) {
			t.Fatalf("danmaku speed slider changed active count: %d -> %d", len(mBefore), len(mAfter))
		}
		for name, prev := range mBefore {
			cur := mAfter[name]
			if cur.y != prev.y {
				t.Fatalf("danmaku speed slider changed lane of %q: %.1f -> %.1f", name, prev.y, cur.y)
			}
			assertNearX(t, "danmaku speed slider "+name, cur.x, prev.x, 0.5)
		}
	})
}
