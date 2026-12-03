package app

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"douyin/internal/dy"
)

func TestDownloadFormattingAndETA(t *testing.T) {
	if got := formatBytes(512); got != "512 B" {
		t.Fatalf("formatBytes(512) = %q", got)
	}
	if got := formatBytes(1536); got != "2 KB" {
		t.Fatalf("formatBytes(1536) = %q", got)
	}
	if got := formatBytes(12*1024*1024 + 512*1024); got != "12.5 MB" {
		t.Fatalf("formatBytes(12.5MB) = %q", got)
	}
	if got := formatSpeed(2.5 * 1024 * 1024); got != "2.5 MB/s" {
		t.Fatalf("formatSpeed = %q", got)
	}
	if got := formatETA(500 * time.Millisecond); got != "即将完成" {
		t.Fatalf("formatETA(500ms) = %q", got)
	}
	if got := formatETA(12 * time.Second); got != "约剩 12 秒" {
		t.Fatalf("formatETA(12s) = %q", got)
	}
	if got := formatETA(2*time.Minute + 5*time.Second); got != "约剩 2 分 5 秒" {
		t.Fatalf("formatETA(2m5s) = %q", got)
	}
	if got := formatETA(2 * time.Minute); got != "约剩 2 分钟" {
		t.Fatalf("formatETA(2m) = %q", got)
	}

	base := time.Date(2026, 12, 3, 19, 0, 0, 0, time.UTC)
	task := &downloadTask{
		startedAt: base,
		total:     20 * 1024 * 1024,
		state:     dlRunning,
	}
	task.updateBytes(base, 0, 20*1024*1024)
	task.updateBytes(base.Add(2*time.Second), 4*1024*1024, 20*1024*1024)
	// 4 MB in 2s = 2 MB/s, remaining 16 MB => ~8s.
	eta := task.eta(base.Add(2 * time.Second))
	if eta < 7*time.Second || eta > 9*time.Second {
		t.Fatalf("eta = %v, want ~8s (speed=%.0f)", eta, task.speedBPS)
	}
	left, right := task.summaryLine(base.Add(2 * time.Second))
	if !strings.Contains(left, "4.0 MB / 20.0 MB") || !strings.Contains(left, "2.0 MB/s") {
		t.Fatalf("summary left = %q", left)
	}
	if right != "约剩 8 秒" {
		t.Fatalf("summary right = %q, want 约剩 8 秒", right)
	}
}

func TestDownloadSettingsDirAndConfirmPersistence(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	customDir := filepath.Join(t.TempDir(), "MyDouyinVideos")
	var openedPath string
	var openedReveal bool

	a := withRoots(&app{
		pages:  []*page{stub("推荐", 1)},
		posted: make(chan func(), 8),
		pickDownloadDirFn: func(title, defaultPath string) (string, error) {
			return customDir, nil
		},
		openDownloadPathFn: func(path string, reveal bool) error {
			openedPath, openedReveal = path, reveal
			return nil
		},
	})
	a.loadSettings(file)
	tt := newTester(a)

	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("下载目录") || !tt.HasText("下载前确认") {
		t.Fatalf("settings missing download section: %q", tt.Texts())
	}

	// Pick custom directory.
	if err := tt.Click("选择下载目录"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return a.downloadDir == customDir })

	// Open button targets the custom directory.
	if err := tt.Click("打开下载目录"); err != nil {
		t.Fatal(err)
	}
	if openedPath != customDir || openedReveal {
		t.Fatalf("openDownloadPath = (%q, %v), want (%q, false)", openedPath, openedReveal, customDir)
	}

	// Toggle off download confirmation (scroll settings page if below the fold).
	anchor, _ := tt.Find("清晰度")
	for i := 0; ; i++ {
		err := tt.Click("下载前确认开关")
		if err == nil {
			break
		}
		if i == 10 {
			t.Fatal(err)
		}
		tt.Wheel(anchor.X, anchor.Y, 0, 120)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	tt.Frame()
	if !a.downloadConfirmOff {
		t.Fatal("expected downloadConfirmOff to be true after toggle")
	}

	// Reload settings from disk and verify persistence.
	var reloaded app
	reloaded.loadSettings(file)
	if reloaded.downloadDir != customDir || !reloaded.downloadConfirmOff {
		t.Fatalf("reloaded: dir=%q confirmOff=%v", reloaded.downloadDir, reloaded.downloadConfirmOff)
	}

	// Reset directory back to default.
	for i := 0; ; i++ {
		err := tt.Click("恢复默认下载目录")
		if err == nil {
			break
		}
		if i == 10 {
			t.Fatal(err)
		}
		tt.Wheel(anchor.X, anchor.Y, 0, -120)
		tt.Advance(300 * time.Millisecond)
		tt.Frame()
	}
	tt.Frame()
	if a.downloadDir != "" {
		t.Fatalf("after reset: downloadDir = %q, want empty", a.downloadDir)
	}
}

func TestDownloadConfirmCancelAndChangeDir(t *testing.T) {
	p := stub("推荐", 1)
	s := p.list[0]
	s.v.PlayURL = "https://v.test/video.mp4"
	s.v.Qualities = []dy.Quality{{Name: "1080P", URL: "https://v.test/1080.mp4"}}

	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("video-bytes"))
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	customDir := filepath.Join(t.TempDir(), "PickedFolder")
	settingsPath := filepath.Join(t.TempDir(), "settings.json")

	a := withRoots(&app{
		pages:   []*page{p},
		dir:     t.TempDir(),
		c:       c,
		quality: "1080P",
		posted:  make(chan func(), 16),
		pickDownloadDirFn: func(title, defaultPath string) (string, error) {
			return customDir, nil
		},
	})
	a.loadSettings(settingsPath)
	tt := newTester(a)
	ready(t, s)
	tt.Frame()

	// 1. Clicking 下载 opens confirmation dialog; clicking 取消 aborts without downloading.
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.dlConfirm == nil || !tt.HasText("确认下载视频") {
		t.Fatalf("confirm dialog did not open: %q", tt.Texts())
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.dlConfirm != nil || s.saved != "" {
		t.Fatalf("after cancel: confirm=%v saved=%q", a.dlConfirm, s.saved)
	}

	// 2. Re-open confirmation dialog, change folder, check "同时设为默认下载目录", then confirm.
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("更改保存目录"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return a.dlConfirm != nil && a.dlConfirm.dir == customDir })
	if err := tt.Click("同时设为默认下载目录"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if err := tt.Click("开始下载"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return strings.HasPrefix(s.saved, "已存到") })

	wantPath := filepath.Join(customDir, fileName("抖音", s.v))
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("expected file in custom dir %s: %v", wantPath, err)
	}
	if a.downloadDir != customDir {
		t.Fatalf("downloadDir = %q, want %q", a.downloadDir, customDir)
	}
	if !strings.Contains(s.saved, "PickedFolder") {
		t.Fatalf("saved label = %q, want folder basename PickedFolder", s.saved)
	}
}

func TestDownloadProgressOverlayAndCancel(t *testing.T) {
	p := stub("推荐", 1)
	s := p.list[0]
	s.v.PlayURL = "https://v.test/slow.mp4"

	firstChunkSent := make(chan struct{})
	releaseSecond := make(chan struct{})
	totalSize := 1024 * 1024 // 1 MB
	half := bytes.Repeat([]byte("z"), totalSize/2)

	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(totalSize))
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write(half)
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-firstChunkSent:
		default:
			close(firstChunkSent)
		}
		select {
		case <-releaseSecond:
			_, _ = w.Write(half)
		case <-r.Context().Done():
		}
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	var openedPath string
	var openedReveal bool
	a := withRoots(&app{
		pages:              []*page{p},
		dir:                t.TempDir(),
		c:                  c,
		downloadConfirmOff: true,
		posted:             make(chan func(), 16),
		openDownloadPathFn: func(path string, reveal bool) error {
			openedPath, openedReveal = path, reveal
			return nil
		},
	})
	tt := newTester(a)
	ready(t, s)
	tt.Frame()

	// Start download directly (confirm disabled in settings).
	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.dlConfirm != nil {
		t.Fatal("confirm dialog should be skipped when downloadConfirmOff is true")
	}

	<-firstChunkSent
	// Wait for the progress card to receive bytes and show percentage + ETA.
	waitFor(t, a, tt, func() bool {
		return len(a.downloads) == 1 && a.downloads[0].total == int64(totalSize)
	})
	// Simulate elapsed time so speed & ETA are deterministically visible.
	a.downloads[0].startedAt = time.Now().Add(-2 * time.Second)
	a.downloads[0].updateBytes(time.Now(), int64(totalSize/2), int64(totalSize))
	tt.Frame()
	if !tt.HasText("正在下载") || !tt.HasText("50%") {
		t.Fatalf("progress overlay missing running status/percent: %q", tt.Texts())
	}
	hasETA := false
	for _, txt := range tt.Texts() {
		if strings.Contains(txt, "约剩") {
			hasETA = true
			break
		}
	}
	if !hasETA {
		t.Fatalf("progress overlay missing ETA text: %q", tt.Texts())
	}

	// Finish transfer and verify completion card + 打开文件夹 button + auto-dismiss.
	close(releaseSecond)
	waitFor(t, a, tt, func() bool {
		return len(a.downloads) == 1 && a.downloads[0].state == dlDone
	})
	tt.Frame()
	if !tt.HasText("下载完成") {
		t.Fatalf("expected 下载完成 card, got %q", tt.Texts())
	}
	if err := tt.Click("打开文件夹"); err != nil {
		t.Fatalf("missing 打开文件夹 button: %v", err)
	}
	wantFile := filepath.Join(home, "Downloads", fileName("抖音", s.v))
	if openedPath != wantFile || !openedReveal {
		t.Fatalf("open folder = (%q, %v), want (%q, true)", openedPath, openedReveal, wantFile)
	}

	// Advance virtual clock past dismiss timeout -> card auto-dismisses.
	tt.Advance(downloadDoneDismissAfter + time.Second)
	tt.Frame()
	if len(a.downloads) != 0 {
		t.Fatalf("completed download card did not auto-dismiss: %+v", a.downloads)
	}
}

func TestDownloadCancelFromProgressOverlay(t *testing.T) {
	p := stub("推荐", 1)
	s := p.list[0]
	s.v.PlayURL = "https://v.test/cancel.mp4"

	started := make(chan struct{})
	release := make(chan struct{})
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", strconv.Itoa(2*1024*1024))
		_, _ = w.Write(bytes.Repeat([]byte("a"), 8192))
		if flusher, ok := w.(http.Flusher); ok {
			flusher.Flush()
		}
		select {
		case <-started:
		default:
			close(started)
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	a := withRoots(&app{
		pages:              []*page{p},
		dir:                t.TempDir(),
		c:                  c,
		downloadConfirmOff: true,
		posted:             make(chan func(), 16),
	})
	tt := newTester(a)
	ready(t, s)
	tt.Frame()

	if err := tt.Click("下载"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	<-started
	waitFor(t, a, tt, func() bool { return len(a.downloads) == 1 && a.downloads[0].state == dlRunning })

	if err := tt.Click("取消下载"); err != nil {
		t.Fatalf("missing 取消下载 button on progress card: %v", err)
	}
	waitFor(t, a, tt, func() bool { return len(a.downloads) == 0 && s.saved == "" })

	dst := filepath.Join(home, "Downloads", fileName("抖音", s.v))
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("canceled file should not exist: %v", err)
	}
	if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
		t.Fatalf("canceled .part file should be cleaned up: %v", err)
	}
}
