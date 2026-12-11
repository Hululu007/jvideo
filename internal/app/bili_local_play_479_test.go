package app

import (
	"context"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/media"
)

// writeLocalBiliVideo makes a downloaded video with zh-CN and en-US .srt
// sidecars in a test directory.
func writeLocalBiliVideo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	videoPath := filepath.Join(dir, "离线视频.mp4")
	if err := os.WriteFile(videoPath, []byte("fake-mp4-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeSRTSidecar(videoPath, "zh-CN", []subtitleSRTCue{{From: time.Second, To: 4 * time.Second, Text: "中文字幕"}})
	writeSRTSidecar(videoPath, "en-US", []subtitleSRTCue{{From: time.Second, To: 4 * time.Second, Text: "English line"}})
	return videoPath
}

func localTrackIndex(t *testing.T, bp *biliPlayer, lang string) int {
	t.Helper()
	for i, tr := range bp.subtitles {
		if tr.Lang == lang {
			return i
		}
	}
	t.Fatalf("no %s track in %+v", lang, bp.subtitles)
	return -1
}

// A local player's subtitle tracks are its .srt sidecars: switching, turning
// off and turning back on use their cues and never ask Bilibili (#479).
func TestBiliLocalSubtitleSwitchNeverFetches(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var fetches atomic.Int32
	svc := &stubBiliService{
		fetchSubtitleFn: func(context.Context, string) ([]bili.SubtitleCue, error) {
			fetches.Add(1)
			return []bili.SubtitleCue{{From: 0, To: time.Minute, Text: "远程字幕"}}, nil
		},
	}
	a, tt, opened := newBiliTestApp(t, svc)
	videoPath := writeLocalBiliVideo(t)
	a.biliPlayLocalFile(videoPath, "离线视频", "离线UP", "BV1local01")
	waitUntil(t, a, tt, "local player opened", func() bool { return opened.len() == 1 && a.bili.player.pl.vp != nil })

	bp := a.bili.player
	if len(bp.subtitles) != 2 || len(bp.localSubCues) != 2 {
		t.Fatalf("tracks=%+v local cues=%d", bp.subtitles, len(bp.localSubCues))
	}
	first := bp.activeSubIdx
	firstText := bp.subCues[0].Text
	en, zh := localTrackIndex(t, bp, "en-US"), localTrackIndex(t, bp, "zh-CN")
	other := en
	if first == en {
		other = zh
	}
	wantText := map[int]string{en: "English line", zh: "中文字幕"}

	a.biliSelectSubtitle(bp, other)
	if bp.activeSubIdx != other || bp.subLoading || len(bp.subCues) != 1 || bp.subCues[0].Text != wantText[other] {
		t.Fatalf("switch: active=%d loading=%v cues=%+v", bp.activeSubIdx, bp.subLoading, bp.subCues)
	}
	a.biliSelectSubtitle(bp, -1)
	if bp.activeSubIdx != -1 || bp.subCues != nil {
		t.Fatalf("off: active=%d cues=%+v", bp.activeSubIdx, bp.subCues)
	}
	a.biliSelectSubtitle(bp, first)
	if bp.activeSubIdx != first || bp.subLoading || len(bp.subCues) != 1 || bp.subCues[0].Text != firstText {
		t.Fatalf("back on: active=%d loading=%v cues=%+v", bp.activeSubIdx, bp.subLoading, bp.subCues)
	}
	// Anything a goroutine would have posted has run by now.
	for range 5 {
		tt.Frame()
	}
	if n := fetches.Load(); n != 0 {
		t.Fatalf("local subtitle selection fetched remotely %d times", n)
	}
	if bp.activeSubIdx != first || bp.subCues[0].Text != firstText {
		t.Fatalf("cues changed after frames: active=%d cues=%+v", bp.activeSubIdx, bp.subCues)
	}
}

// Going to the tray releases a local player; coming back reopens the same
// file where it was, paused, instead of waiting for a CID it never has.
func TestBiliLocalPlaybackResumesAfterTrayAndModeSwitch(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, tt, opened := newBiliTestApp(t, &stubBiliService{})
	factory, _ := fakeTrayFactory()
	a.newTray = factory
	videoPath := writeLocalBiliVideo(t)
	a.biliPlayLocalFile(videoPath, "离线视频", "离线UP", "")
	waitUntil(t, a, tt, "local player opened", func() bool { return opened.len() == 1 && a.bili.player.pl.vp != nil })
	bp := a.bili.player
	firstURL := opened.at(0).url
	opened.at(0).Seek(42 * time.Second)

	a.hideToTray()
	if !a.inTray || bp.pl.vp != nil {
		t.Fatalf("hibernate: inTray=%v vp=%v", a.inTray, bp.pl.vp)
	}
	if !opened.at(0).closed {
		t.Fatal("hibernating did not close the local player")
	}
	a.showFromTray()
	waitUntil(t, a, tt, "local player reopened after tray", func() bool { return opened.len() == 2 && bp.pl.vp != nil })
	re := opened.at(1)
	if re.url != firstURL {
		t.Fatalf("reopened %q, want %q", re.url, firstURL)
	}
	re.mu.Lock()
	seeks, playing := append([]time.Duration(nil), re.seeks...), re.playing
	re.mu.Unlock()
	if len(seeks) == 0 || seeks[len(seeks)-1] != 42*time.Second {
		t.Fatalf("reopened without the position: seeks=%v", seeks)
	}
	if playing || !bp.paused {
		t.Fatalf("returning from the tray must stay paused: playing=%v paused=%v", playing, bp.paused)
	}

	// Leaving Bilibili while paused and coming back reopens it paused at the same position.
	re.Seek(50 * time.Second)
	a.switchMode(modeDouyin)
	if bp.pl.vp != nil || !re.closed {
		t.Fatalf("suspend kept the local player: vp=%v closed=%v", bp.pl.vp, re.closed)
	}
	a.switchMode(modeBili)
	waitUntil(t, a, tt, "local player reopened after mode switch", func() bool { return opened.len() == 3 && bp.pl.vp != nil })
	third := opened.at(2)
	third.mu.Lock()
	seeks, playing = append([]time.Duration(nil), third.seeks...), third.playing
	third.mu.Unlock()
	if third.url != firstURL || len(seeks) == 0 || seeks[len(seeks)-1] != 50*time.Second {
		t.Fatalf("mode switch reopen: url=%q seeks=%v", third.url, seeks)
	}
	if playing || !bp.paused {
		t.Fatalf("mode switch from paused must stay paused: playing=%v paused=%v", playing, bp.paused)
	}

	// Resuming playback, leaving Bilibili and coming back resumes playing from the new position.
	bp.paused = false
	bp.playMedia(a.sound(modeBili))
	third.Seek(65 * time.Second)
	a.switchMode(modeDouyin)
	a.switchMode(modeBili)
	waitUntil(t, a, tt, "local player reopened playing after mode switch", func() bool { return opened.len() == 4 && bp.pl.vp != nil })
	fourth := opened.at(3)
	fourth.mu.Lock()
	seeks, playing = append([]time.Duration(nil), fourth.seeks...), fourth.playing
	fourth.mu.Unlock()
	if fourth.url != firstURL || len(seeks) == 0 || seeks[len(seeks)-1] != 65*time.Second || !playing || bp.paused {
		t.Fatalf("mode switch from playing: url=%q seeks=%v playing=%v paused=%v", fourth.url, seeks, playing, bp.paused)
	}
}

// A local open that finishes after Bilibili was suspended has its player
// closed instead of attached.
func TestBiliLocalOpenLateResultIsClosed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, tt, _ := newBiliTestApp(t, &stubBiliService{})
	gate := make(chan struct{})
	var late atomic.Pointer[fakeHGVideoPlayer]
	a.openBiliStream = func(_ context.Context, rawURL string, _ media.StreamOptions, _ bool) (players, error) {
		<-gate
		fp := &fakeHGVideoPlayer{url: rawURL, dur: 3 * time.Minute, volume: 1, speed: 1}
		late.Store(fp)
		return players{vp: fp}, nil
	}
	videoPath := writeLocalBiliVideo(t)
	a.biliPlayLocalFile(videoPath, "离线视频", "", "")
	bp := a.bili.player
	if !bp.loading {
		t.Fatal("expected the local open in flight")
	}
	a.switchMode(modeDouyin) // suspending Bilibili cancels the open
	close(gate)
	lateClosed := func() bool {
		fp := late.Load()
		if fp == nil {
			return false
		}
		fp.mu.Lock()
		defer fp.mu.Unlock()
		return fp.closed
	}
	waitUntil(t, a, tt, "late local player closed", lateClosed)
	closed := lateClosed()
	if !closed || bp.pl.vp != nil || bp.loading {
		t.Fatalf("late local open: closed=%v vp=%v loading=%v", closed, bp.pl.vp, bp.loading)
	}
}

// The picker's quality choice belongs to the Bilibili state, so closing the
// module drops it with the rest.
func TestBiliPickerQNGoesWithBiliState(t *testing.T) {
	a, _, _ := newBiliTestApp(t, &stubBiliService{})
	b := a.ensureBili()
	biliSetPickerQN(b, 80)
	if got := biliGetPickerQN(b); got != 80 {
		t.Fatalf("picker QN = %d", got)
	}
	a.biliClose()
	if a.bili != nil {
		t.Fatal("biliClose kept the state")
	}
	if got := biliGetPickerQN(a.ensureBili()); got != 0 {
		t.Fatalf("a fresh Bilibili state inherited picker QN %d", got)
	}
}
