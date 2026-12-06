package app

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

// The 下载 shortcut (Shift+D by default) saves the current video as a job in
// 下载列表; triggering it again while running starts no second download. 取消
// stops it, after a restart it appears as 已中断, and 重试 refetches the post
// and saves it (#272).
func TestDownloadKeyCancelRestartRetry(t *testing.T) {
	var slow atomic.Int32
	shutdown := make(chan struct{})
	t.Cleanup(func() { close(shutdown) })
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/aweme/detail/"):
			_, _ = io.WriteString(w, `{"status_code":0,"aweme_detail":{"aweme_id":"9","desc":"标题九","video":{"play_addr":{"url_list":["https://x.test/aweme/v1/play/?id=9"]}}}}`)
		case r.URL.Path == "/slow.mp4":
			slow.Add(1)
			w.Header().Set("Content-Length", "100")
			_, _ = io.WriteString(w, "half")
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
			case <-shutdown:
			}
		default:
			_, _ = io.WriteString(w, "complete")
		}
	})
	home := t.TempDir() // after fakeDouyin's own HOME
	downloads := filepath.Join(home, "Downloads")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	settings := filepath.Join(home, "settings.json")
	s := &slot{v: dy.Video{ID: "9", Author: "作者", Desc: "标题九", PlayURL: "https://x.test/slow.mp4"}}
	a := withRoots(&app{
		pages:        []*page{{title: "推荐", done: true, list: []*slot{s}}},
		c:            c,
		settingsFile: settings,
		posted:       make(chan func(), 256),
	})
	t.Cleanup(a.cancelAllDownloads)
	a.loadDyDownloads()
	ready(t, s)
	tt := newTester(a)
	tt.Frame()

	tt.Key(ui.Shift, ui.KeyD)
	waitFor(t, a, tt, func() bool {
		return len(a.dl.jobs) == 1 && strings.HasPrefix(a.dl.jobs[0].status, "下载中")
	})

	// Duplicate triggers (shortcut, direct save, UI requestDownload on another slot) must not start a second transfer.
	tt.Key(ui.Shift, ui.KeyD)
	a.save(&slot{v: s.v})
	other := &slot{v: s.v}
	ready(t, other)
	a.requestDownload(other, downloadVideo)
	if a.toast != "已在下载列表中" {
		t.Fatalf("duplicate toast = %q, want 已在下载列表中", a.toast)
	}
	tt.Frame()
	if len(a.dl.jobs) != 1 || slow.Load() != 1 || s.saved != "保存中…" || a.dlConfirm != nil {
		t.Fatalf("duplicate triggers: %d jobs, %d downloads, saved %q, confirm %v", len(a.dl.jobs), slow.Load(), s.saved, a.dlConfirm)
	}

	if err := tt.Click("下载列表"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !a.dl.open || !a.mainVideo.off {
		t.Fatalf("downloads dialog open=%v mainVideo.off=%v", a.dl.open, a.mainVideo.off)
	}
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("取消: %v (texts %q)", err, tt.Texts())
	}
	waitFor(t, a, tt, func() bool { return tt.HasText("已中断") })
	dst := filepath.Join(downloads, "抖音-作者-9.mp4")
	if entries, err := os.ReadDir(downloads); err == nil && len(entries) != 0 {
		t.Fatalf("cancelled download left files: %v", entries)
	}
	if s.saved != "" || len(a.downloads) != 0 {
		t.Fatalf("cancelled: saved %q, overlay tasks %d", s.saved, len(a.downloads))
	}

	// Simulate app restart: job reloads as 已中断; 重试 refetches detail and completes.
	var revealedPath string
	var revealedFlag bool
	a2 := withRoots(&app{
		pages:        []*page{{title: "推荐", done: true}},
		c:            c,
		settingsFile: settings,
		posted:       make(chan func(), 256),
		openDownloadPathFn: func(path string, reveal bool) error {
			revealedPath, revealedFlag = path, reveal
			return nil
		},
	})
	a2.loadDyDownloads()
	a2.dl.open = true
	tt2 := newTester(a2)
	tt2.Frame()
	if !tt2.HasText("标题九") || !tt2.HasText("已中断") {
		t.Fatalf("after restart: %q", tt2.Texts())
	}
	if err := tt2.Click("重试"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a2, tt2, func() bool { return tt2.HasText("已完成") })
	if b, err := os.ReadFile(dst); string(b) != "complete" || err != nil {
		t.Fatalf("retried: %q, %v", b, err)
	}
	if err := tt2.Click(revealLabel); err != nil {
		t.Fatalf("%s: %v", revealLabel, err)
	}
	if revealedPath != dst || !revealedFlag {
		t.Fatalf("reveal = (%q, %v), want (%q, true)", revealedPath, revealedFlag, dst)
	}

	a3 := &app{settingsFile: settings}
	a3.loadDyDownloads()
	if len(a3.dl.jobs) != 1 || !a3.dl.jobs[0].Completed {
		t.Fatalf("persisted jobs = %+v", a3.dl.jobs)
	}

	// Clear history removes completed job and persists.
	if err := tt2.Click("清除记录"); err != nil {
		t.Fatalf("清除记录: %v", err)
	}
	tt2.Frame()
	if len(a2.dl.jobs) != 0 || !tt2.HasText("还没有下载任务") {
		t.Fatalf("after clear: jobs=%d texts=%q", len(a2.dl.jobs), tt2.Texts())
	}
	a4 := &app{settingsFile: settings}
	a4.loadDyDownloads()
	if len(a4.dl.jobs) != 0 {
		t.Fatalf("after clear reload: %+v", a4.dl.jobs)
	}
}

func TestDownloadKeyEdgeCasesAndShortcuts(t *testing.T) {
	// Verify default shortcut binding does not conflict with V (小竖屏) and
	// preserves existing custom Shift+D overrides.
	if got := defaultBindings[actPortrait].name; got != "V" {
		t.Fatalf("actPortrait default = %q, want V", got)
	}
	if got := defaultBindings[actDownload].name; got != "Shift + D" {
		t.Fatalf("actDownload default = %q, want Shift + D", got)
	}
	b := resolveKeys(map[string]string{"like": "Shift+D"})
	if b[actLike].name != "Shift + D" || len(b[actDownload].combos) != 0 {
		t.Fatalf("custom Shift+D override: like=%q download=%q", b[actLike].name, b[actDownload].name)
	}

	// Live stream & unloaded video give indicator messages and start no jobs.
	p := stub("推荐", 2)
	s := p.list[0]
	s.v.ID = "unloaded"
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 16)})
	tt := newTester(a)
	tt.Frame()

	tt.Key(ui.Shift, ui.KeyD)
	tt.Frame()
	if len(a.dl.jobs) != 0 || !tt.HasText("视频还没加载好") {
		t.Fatalf("unloaded Shift+D: jobs=%d texts=%q", len(a.dl.jobs), tt.Texts())
	}

	s.v.Live = &dy.Live{RoomID: "live1"}
	tt.Key(ui.Shift, ui.KeyD)
	tt.Frame()
	if len(a.dl.jobs) != 0 || !tt.HasText("直播不能下载") {
		t.Fatalf("live Shift+D: jobs=%d texts=%q", len(a.dl.jobs), tt.Texts())
	}

	// Opening 下载列表 blocks short-video navigation and Esc closes it.
	a.dl.open = true
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if p.idx != 0 {
		t.Fatalf("Down stepped while downloadsDialog open: idx=%d", p.idx)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if a.dl.open {
		t.Fatal("Escape did not close downloadsDialog")
	}
}

func TestDownloadAlbumViaShortcutAndCustomDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	customDir := filepath.Join(t.TempDir(), "MyAlbums")

	a, tt, _ := newAlbumApp(t, albumVideo("alb1", 2, ""))
	a.downloadDir = customDir
	settings := filepath.Join(home, "settings.json")
	a.settingsFile = settings
	a.loadDyDownloads()
	s := a.cur().list[0]
	tt.Frame()

	tt.Key(ui.Shift, ui.KeyD)
	waitFor(t, a, tt, func() bool {
		return len(a.dl.jobs) == 1 && a.dl.jobs[0].Completed && strings.HasPrefix(s.saved, "已存到")
	})

	albumPath := filepath.Join(customDir, albumDir(platformDouyin, s.v))
	if a.dl.jobs[0].Dst != albumPath || !a.dl.jobs[0].Album {
		t.Fatalf("job = %+v, want dst=%q Album=true", a.dl.jobs[0], albumPath)
	}
	es, err := os.ReadDir(albumPath)
	if err != nil {
		t.Fatalf("ReadDir %s: %v", albumPath, err)
	}
	var names []string
	for _, e := range es {
		names = append(names, e.Name())
	}
	if !slices.Equal(names, []string{"01.jpeg", "02.jpeg"}) {
		t.Fatalf("saved album files = %q, want [01.jpeg 02.jpeg]", names)
	}
}

func TestDownloadAlbumRestartRetryAndOverlayRetry(t *testing.T) {
	var failVideo atomic.Bool
	failVideo.Store(true)
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/aweme/detail/"):
			if r.URL.Query().Get("aweme_id") == "flaky" {
				_, _ = io.WriteString(w, `{"status_code":0,"aweme_detail":{"aweme_id":"flaky","desc":"波动视频","video":{"play_addr":{"url_list":["https://x.test/aweme/v1/play/?id=flaky"]}}}}`)
				return
			}
			_, _ = io.WriteString(w, `{"status_code":0,"aweme_detail":{"aweme_id":"alb2","aweme_type":68,"desc":"图文重试","author":{"nickname":"作者"},"images":[{"download_url_list":["https://x.test/pic1.jpeg"],"url_list":["https://x.test/pic1.jpeg"]}]}}`)
		case r.URL.Path == "/pic1.jpeg":
			_, _ = w.Write([]byte("\xff\xd8\xff\xe0jpeg-bytes"))
		case strings.Contains(r.URL.Path, "/aweme/v1/play/"):
			if failVideo.Load() {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			_, _ = io.WriteString(w, "recovered-mp4")
		default:
			http.NotFound(w, r)
		}
	})
	home := t.TempDir()
	downloads := filepath.Join(home, "Downloads")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	// 1. Persisted interrupted album job reloads as 已中断, refetches on 重试, and completes.
	settings := filepath.Join(home, "settings.json")
	albumDst := filepath.Join(downloads, "抖音-作者-alb2")
	a := withRoots(&app{
		pages:        []*page{{title: "推荐", done: true}},
		c:            c,
		settingsFile: settings,
		posted:       make(chan func(), 64),
	})
	a.loadDyDownloads()
	a.dl.jobs = []*dyDownloadJob{{
		Platform: platformDouyin,
		ID:       "alb2",
		Author:   "作者",
		Title:    "图文重试",
		Album:    true,
		Dst:      albumDst,
	}}
	a.persistDownloads()

	a2 := withRoots(&app{
		pages:        []*page{{title: "推荐", done: true}},
		c:            c,
		settingsFile: settings,
		posted:       make(chan func(), 64),
	})
	a2.loadDyDownloads()
	a2.dl.open = true
	tt2 := newTester(a2)
	tt2.Frame()
	if !tt2.HasText("图文重试") || !tt2.HasText("已中断") {
		t.Fatalf("album after restart: %q", tt2.Texts())
	}
	if err := tt2.Click("重试"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a2, tt2, func() bool { return tt2.HasText("已完成") })
	if b, err := os.ReadFile(filepath.Join(albumDst, "01.jpeg")); err != nil || !strings.Contains(string(b), "jpeg-bytes") {
		t.Fatalf("retried album file: %q, %v", b, err)
	}

	// 2. Failed video download retried via top-right overlay card updates the same job in 下载列表.
	s := &slot{v: dy.Video{ID: "flaky", Author: "作者", Desc: "波动视频", PlayURL: "https://x.test/aweme/v1/play/?id=flaky"}}
	a3 := withRoots(&app{
		pages:              []*page{{title: "推荐", done: true, list: []*slot{s}}},
		c:                  c,
		downloadConfirmOff: true,
		posted:             make(chan func(), 64),
	})
	ready(t, s)
	tt3 := newTester(a3)
	tt3.Frame()
	tt3.Key(ui.Shift, ui.KeyD)
	waitFor(t, a3, tt3, func() bool { return len(a3.downloads) == 1 && a3.downloads[0].state == dlFailed })
	if len(a3.dl.jobs) != 1 || a3.dl.jobs[0].Error == "" {
		t.Fatalf("failed job = %+v", a3.dl.jobs)
	}
	failVideo.Store(false)
	if err := tt3.Click("重试下载"); err != nil {
		t.Fatalf("overlay 重试下载: %v", err)
	}
	waitFor(t, a3, tt3, func() bool { return len(a3.dl.jobs) == 1 && a3.dl.jobs[0].Completed })
	if b, err := os.ReadFile(filepath.Join(downloads, "抖音-作者-flaky.mp4")); err != nil || string(b) != "recovered-mp4" {
		t.Fatalf("overlay retried file: %q, %v", b, err)
	}
}

func TestDockDownloadsEntryFitsStackedAtMinWinH(t *testing.T) {
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, dockLabels: true, signedIn: true, me: dy.User{Name: "测试用户"}})
	tt := ui.NewTester(a.view, 1280, minWinH)
	tt.Frame()
	tt.Frame()
	for _, name := range []string{"历史", "下载列表", "私信", "通知"} {
		box, ok := tt.Find(name)
		if !ok {
			t.Fatalf("missing dock entry %q", name)
		}
		if box.Y < topBarHeight || box.Y+box.H > minWinH {
			t.Fatalf("stacked dock entry %q outside [topBarHeight=%v, minWinH=%v]: %+v", name, topBarHeight, minWinH, box)
		}
	}
}

