package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestPipAlwaysOnTopButtonAndShortcut(t *testing.T) {
	p := stub("推荐", 1)
	ready(t, p.list[0])
	a := withRoots(&app{pages: []*page{p}, pipOn: true, paused: true})
	if !a.pipPinned() {
		t.Fatal("PiP should start pinned by default")
	}

	tt := ui.NewTester(a.pipView, 420, 260)
	tt.Frame()
	if err := tt.Click("取消置顶"); err != nil {
		t.Fatalf("click 取消置顶: %v", err)
	}
	tt.Frame()
	if a.pipPinned() {
		t.Fatal("clicking 取消置顶 did not unpin PiP")
	}
	if err := tt.Click("窗口置顶"); err != nil {
		t.Fatalf("click 窗口置顶: %v", err)
	}
	tt.Frame()
	if !a.pipPinned() {
		t.Fatal("clicking 窗口置顶 did not re-pin PiP")
	}

	tt.Key(ui.Cmd|ui.Shift, ui.KeyT)
	tt.Frame()
	if a.pipPinned() {
		t.Fatal("Cmd/Ctrl+Shift+T did not unpin PiP")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyT)
	tt.Frame()
	if !a.pipPinned() {
		t.Fatal("second Cmd/Ctrl+Shift+T did not re-pin PiP")
	}
}

func TestGlobalPlayKeyRegistrationSwapAndConflict(t *testing.T) {
	active := map[string]func(){}
	var conflict string

	a := withRoots(&app{
		pages: []*page{stub("推荐", 1)},
		registerGlobalKey: func(acc string, fn func()) error {
			if acc == conflict || active[acc] != nil {
				return errors.New("busy")
			}
			active[acc] = fn
			return nil
		},
		unregisterGlobalKey: func(acc string) {
			delete(active, acc)
		},
	})
	ready(t, a.pages[0].list[0])

	// Reject bare key when recording actGlobalPlay.
	a.keyRec = &keyRecording{id: actGlobalPlay, other: actNone}
	a.recordKey(ui.InputEvent{Kind: ui.InputKeyDown, Key: ui.KeyP})
	if a.keyRec == nil || !strings.Contains(a.keyRec.note, "全局播放 / 暂停在别的程序里也生效") {
		t.Fatalf("bare key note = %+v", a.keyRec)
	}

	// Bind F8 to global play/pause and F9 to stealth, then swap them without collision.
	b := a.snapshotBindings()
	b[actGlobalPlay] = bind([]keyCombo{{0, ui.KeyF8}})
	b[actStealth] = bind([]keyCombo{{0, ui.KeyF9}})
	a.setKeyBindings(b)
	if a.globalPlayAcc != "F8" || a.globalPlayErr != "" || a.stealth.acc != "F9" || a.stealth.keyErr != "" {
		t.Fatalf("initial bind: play=%q(%q) stealth=%q(%q)", a.globalPlayAcc, a.globalPlayErr, a.stealth.acc, a.stealth.keyErr)
	}

	// Trigger registered callback to pause and resume Douyin playback.
	active["F8"]()
	if !a.paused {
		t.Fatal("global play/pause did not pause playback")
	}
	active["F8"]()
	if a.paused {
		t.Fatal("second global play/pause did not resume playback")
	}

	// Swapping F8 and F9 must release old accelerators first so neither fails.
	b2 := a.snapshotBindings()
	b2[actGlobalPlay] = bind([]keyCombo{{0, ui.KeyF9}})
	b2[actStealth] = bind([]keyCombo{{0, ui.KeyF8}})
	a.setKeyBindings(b2)
	if a.globalPlayAcc != "F9" || a.globalPlayErr != "" || a.stealth.acc != "F8" || a.stealth.keyErr != "" {
		t.Fatalf("swapped bind: play=%q(%q) stealth=%q(%q)", a.globalPlayAcc, a.globalPlayErr, a.stealth.acc, a.stealth.keyErr)
	}

	// Busy key reports error and clears registered accelerator.
	conflict = "F10"
	b3 := a.snapshotBindings()
	b3[actGlobalPlay] = bind([]keyCombo{{0, ui.KeyF10}})
	a.setKeyBindings(b3)
	if a.globalPlayAcc != "" || a.globalPlayErr == "" {
		t.Fatalf("expected conflict error, got acc=%q err=%q", a.globalPlayAcc, a.globalPlayErr)
	}
}

func TestGlobalPlayPauseMainAndSplitAndHibernation(t *testing.T) {
	p := stub("推荐", 1)
	ready(t, p.list[0])
	a := withRoots(&app{pages: []*page{p}})
	a.hg = &hgApp{player: &hgPlayer{paused: false, pl: players{vp: &fakeHGVideoPlayer{dur: time.Minute}}}}
	a.split.on = true
	a.split.side = modeHongguo

	// Both main and side playing -> both pause together, then both resume together.
	a.globalPlayPause()
	if !a.paused || !a.hg.player.paused || !a.globalPausedBoth {
		t.Fatalf("after pause both: main=%v side=%v both=%v", a.paused, a.hg.player.paused, a.globalPausedBoth)
	}
	a.globalPlayPause()
	if a.paused || a.hg.player.paused || a.globalPausedBoth {
		t.Fatalf("after resume both: main=%v side=%v both=%v", a.paused, a.hg.player.paused, a.globalPausedBoth)
	}

	// Only side playing -> pauses side only, resumes side only.
	a.paused = true
	a.globalPlayPause()
	if !a.paused || !a.hg.player.paused || !a.globalPausedSide {
		t.Fatalf("after pause side: main=%v side=%v sideFlag=%v", a.paused, a.hg.player.paused, a.globalPausedSide)
	}
	a.globalPlayPause()
	if !a.paused || a.hg.player.paused || a.globalPausedSide {
		t.Fatalf("after resume side: main=%v side=%v sideFlag=%v", a.paused, a.hg.player.paused, a.globalPausedSide)
	}

	// While hibernated in tray, global play/pause is a no-op.
	a.trayHibernated = true
	a.hg.player.paused = true
	a.globalPlayPause()
	if !a.paused || !a.hg.player.paused {
		t.Fatal("global play/pause should not resume while hibernated in tray")
	}
}
