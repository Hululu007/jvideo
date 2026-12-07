package app

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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
	waitFor(t, a2, tt2, func() bool {
		return len(a2.dl.jobs) == 1 && a2.dl.jobs[0].Completed && slices.Contains(tt2.Texts(), "已完成")
	})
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
	waitFor(t, a2, tt2, func() bool {
		return len(a2.dl.jobs) == 1 && a2.dl.jobs[0].Completed && slices.Contains(tt2.Texts(), "已完成")
	})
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

func played(id string) dy.Video {
	return dy.Video{ID: id, Author: "作者", Desc: "视频" + id, PlayURL: "https://x.test/aweme/v1/play/?id=" + id}
}

// batchApp shows 我的 tab (喜欢 or 收藏), whose pages are pages, and serves
// downloads through serve. It returns how many pages were read and Downloads.
func batchApp(t *testing.T, tab string, serve func(id string, w http.ResponseWriter, r *http.Request), pages ...[]dy.Video) (*app, *ui.Tester, *atomic.Int32, string) {
	t.Helper()
	shutdown := make(chan struct{})
	t.Cleanup(func() { close(shutdown) })
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		serve(r.URL.Query().Get("id"), w, r)
	})
	home := t.TempDir() // after fakeDouyin's own HOME
	downloads := filepath.Join(home, "Downloads")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	var read atomic.Int32
	p := &page{title: tab, grid: true, done: true, restart: func() dy.Pager[dy.Video] {
		return func() ([]dy.Video, error) {
			n := int(read.Add(1))
			if n > len(pages) {
				return nil, nil
			}
			return pages[n-1], nil
		}
	}}
	if len(pages) > 0 {
		for _, v := range pages[0] {
			p.list = append(p.list, &slot{v: v})
		}
	}
	works := &page{title: "作品", grid: true, done: true, list: []*slot{{v: played("w1")}}}
	a := withRoots(&app{pages: []*page{{title: "推荐", done: true}}, c: c, posted: make(chan func(), 256)})
	t.Cleanup(a.cancelAllDownloads)
	a.mine = map[string]*page{tab: p, "作品": works}
	a.dl.gap = time.Millisecond
	a.showMine(tab)
	tt := newTester(a)
	tt.Frame()
	return a, tt, &read, downloads
}

// 下载全部 on 我的喜欢 saves its posts one at a time, page after page,
// skipping those in Downloads already or saved before (#272).
func TestDownloadAllLikesOneAtATime(t *testing.T) {
	var running, most atomic.Int32
	var order []string
	var mu sync.Mutex
	a, tt, read, downloads := batchApp(t, "喜欢", func(id string, w http.ResponseWriter, _ *http.Request) {
		n := running.Add(1)
		defer running.Add(-1)
		for m := most.Load(); n > m && !most.CompareAndSwap(m, n); m = most.Load() {
		}
		mu.Lock()
		order = append(order, id)
		mu.Unlock()
		time.Sleep(150 * time.Millisecond)
		_, _ = io.WriteString(w, "video "+id)
	}, []dy.Video{played("1"), played("2"), played("3")}, []dy.Video{played("4")})
	_ = os.MkdirAll(downloads, 0o755)
	_ = os.WriteFile(filepath.Join(downloads, "抖音-作者-1.mp4"), []byte("mine"), 0o644)
	a.dl.jobs = []*dyDownloadJob{{Platform: platformDouyin, ID: "3", Dst: filepath.Join(downloads, "elsewhere.mp4"), Completed: true}}

	if err := tt.Click("下载全部"); err != nil {
		t.Fatalf("下载全部: %v (texts %q)", err, tt.Texts())
	}
	waitFor(t, a, tt, func() bool {
		a.pumpBatch() // as a manual save ending meanwhile would
		mu.Lock()
		n := len(order)
		mu.Unlock()
		return tt.HasText("「喜欢」已全部加入：新下载 2 个，跳过 2 个已下载的") && running.Load() == 0 && n == 2
	})
	waitFor(t, a, tt, func() bool {
		return !slices.ContainsFunc(a.dl.jobs, func(j *dyDownloadJob) bool { return j.cancel != nil })
	})
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(order, []string{"2", "4"}) || most.Load() != 1 || read.Load() != 3 {
		t.Fatalf("saved %q, at most %d at once, %d pages read", order, most.Load(), read.Load())
	}
	if len(a.downloads) != 0 {
		t.Fatalf("batch downloads should not create top-right overlay cards, got %d", len(a.downloads))
	}
	if b, _ := os.ReadFile(filepath.Join(downloads, "抖音-作者-1.mp4")); string(b) != "mine" {
		t.Fatalf("the file already there was replaced: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(downloads, "抖音-作者-4.mp4")); string(b) != "video 4" {
		t.Fatalf("page two: %q", b)
	}
}

// 全部取消 stops the post saving, drops those waiting and reads no more pages.
func TestDownloadAllCancelAll(t *testing.T) {
	var asked atomic.Int32
	shutdown := make(chan struct{})
	t.Cleanup(func() { close(shutdown) })
	a, tt, read, downloads := batchApp(t, "喜欢", func(_ string, w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(w, "half")
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		select {
		case <-r.Context().Done():
		case <-shutdown:
		}
	}, []dy.Video{played("1"), played("2"), played("3")}, []dy.Video{played("4")})

	if err := tt.Click("下载全部"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return tt.HasText("等待中") && asked.Load() == 1 })
	if err := tt.Click("全部取消"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return tt.HasText("已中断") })
	for range 5 {
		drain(t, a, func() bool { return true })
		tt.Frame()
		time.Sleep(5 * time.Millisecond)
	}
	if len(a.dl.jobs) != 1 || a.dl.batch != nil || asked.Load() != 1 || read.Load() != 1 {
		t.Fatalf("after 全部取消: %d jobs, batch %v, %d downloads, %d pages", len(a.dl.jobs), a.dl.batch, asked.Load(), read.Load())
	}
	if entries, err := os.ReadDir(downloads); err == nil && len(entries) != 0 {
		t.Fatalf(".part left: %v", entries)
	}
}

func TestDownloadAllFavoritesAlbumOnDiskLiveSkipAndCustomDir(t *testing.T) {
	fullAlb := dy.Video{
		ID: "albFull", Author: "作者", Desc: "已有完整图文", AwemeType: 68,
		Album: &dy.PhotoAlbum{Photos: []dy.Photo{
			{DownloadURL: "https://x.test/img?id=f1"},
			{DownloadURL: "https://x.test/img?id=f2"},
		}},
	}
	partialAlb := dy.Video{
		ID: "albPartial", Author: "作者", Desc: "未完图文", AwemeType: 68,
		Album: &dy.PhotoAlbum{Photos: []dy.Photo{
			{DownloadURL: "https://x.test/img?id=p1"},
			{DownloadURL: "https://x.test/img?id=p2"},
		}},
	}
	livePost := dy.Video{ID: "live1", Author: "主播", Live: &dy.Live{RoomID: "r1"}}

	var imgHits atomic.Int32
	a, tt, _, _ := batchApp(t, "收藏", func(id string, w http.ResponseWriter, r *http.Request) {
		imgHits.Add(1)
		_, _ = w.Write([]byte("\xff\xd8\xff\xe0" + id))
	}, []dy.Video{fullAlb, partialAlb, livePost})

	// 作品 tab does NOT show 下载全部; 收藏 tab DOES.
	a.showMine("作品")
	tt.Frame()
	if tt.HasText("下载全部") {
		t.Fatal("下载全部 should not appear on 作品 tab")
	}
	a.showMine("收藏")
	tt.Frame()
	if !tt.HasText("下载全部") {
		t.Fatalf("下载全部 missing on 收藏 tab: %q", tt.Texts())
	}

	// Use custom downloadDir: fullAlb has 2 photos (skipped), partialAlb has only 1 real photo + .DS_Store + .part (NOT skipped!).
	customDir := filepath.Join(t.TempDir(), "FavExports")
	a.downloadDir = customDir
	fullDir := filepath.Join(customDir, albumDir(platformDouyin, fullAlb))
	_ = os.MkdirAll(fullDir, 0o755)
	_ = os.WriteFile(filepath.Join(fullDir, "01.jpeg"), []byte("ok1"), 0o644)
	_ = os.WriteFile(filepath.Join(fullDir, "02.jpeg"), []byte("ok2"), 0o644)

	partialDir := filepath.Join(customDir, albumDir(platformDouyin, partialAlb))
	_ = os.MkdirAll(partialDir, 0o755)
	_ = os.WriteFile(filepath.Join(partialDir, "01.jpeg"), []byte("old"), 0o644)
	_ = os.WriteFile(filepath.Join(partialDir, ".DS_Store"), []byte("mac"), 0o644)
	_ = os.WriteFile(filepath.Join(partialDir, ".photo-1.part"), []byte("tmp"), 0o644)

	if err := tt.Click("下载全部"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool {
		return tt.HasText("「收藏」已全部加入：新下载 1 个，跳过 1 个已下载的") &&
			len(a.dl.jobs) == 1 && a.dl.jobs[0].Completed
	})
	if imgHits.Load() != 2 {
		t.Fatalf("imgHits = %d, want 2 (only partialAlb downloaded)", imgHits.Load())
	}
	if b, err := os.ReadFile(filepath.Join(partialDir, "02.jpg")); err != nil || !strings.Contains(string(b), "p2") {
		t.Fatalf("partialAlb 02.jpg = %q, %v", b, err)
	}
}

func TestDownloadAllConsecutiveFailuresAndPageError(t *testing.T) {
	// 1. 3 consecutive download failures pause the batch and drop remaining queued jobs.
	a, tt, read, _ := batchApp(t, "喜欢", func(_ string, w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "denied", http.StatusForbidden)
	}, []dy.Video{played("1"), played("2"), played("3"), played("4"), played("5")}, []dy.Video{played("6")})

	if err := tt.Click("下载全部"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool {
		return tt.HasText("连续 3 个下载失败，批量下载已暂停") && a.dl.batch == nil
	})
	if len(a.dl.jobs) != 3 || read.Load() != 1 {
		t.Fatalf("after 3 fails: jobs=%d read=%d (want 3 jobs, 1 page)", len(a.dl.jobs), read.Load())
	}

	// 2. A success resets the consecutive failure counter (2 fails, 1 ok, 2 fails => finishes all 5).
	a2, tt2, _, _ := batchApp(t, "喜欢", func(id string, w http.ResponseWriter, _ *http.Request) {
		if id == "3" {
			_, _ = io.WriteString(w, "ok")
			return
		}
		http.Error(w, "denied", http.StatusForbidden)
	}, []dy.Video{played("1"), played("2"), played("3"), played("4"), played("5")})

	if err := tt2.Click("下载全部"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a2, tt2, func() bool {
		return tt2.HasText("「喜欢」已全部加入：新下载 5 个，跳过 0 个已下载的") && a2.dl.batch == nil
	})

	// 3. Page fetch error (e.g. verification required) pauses the batch with reason.
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "ok")
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	var pageCalls atomic.Int32
	likes := &page{title: "喜欢", grid: true, done: true, list: []*slot{{v: played("1")}}, restart: func() dy.Pager[dy.Video] {
		return func() ([]dy.Video, error) {
			if pageCalls.Add(1) == 1 {
				return []dy.Video{played("1")}, nil
			}
			return nil, errors.New("需要验证")
		}
	}}
	a3 := withRoots(&app{pages: []*page{{title: "推荐", done: true}}, c: c, posted: make(chan func(), 256)})
	t.Cleanup(a3.cancelAllDownloads)
	a3.mine = map[string]*page{"喜欢": likes}
	a3.dl.gap = time.Millisecond
	a3.showMine("喜欢")
	tt3 := newTester(a3)
	tt3.Frame()
	if err := tt3.Click("下载全部"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a3, tt3, func() bool {
		return tt3.HasText("批量下载已暂停：需要验证") && a3.dl.batch == nil
	})
}

func TestDownloadAllCancelSingleQueuedAndAccountSwitchStopsBatch(t *testing.T) {
	var firstStarted atomic.Bool
	releaseFirst := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-releaseFirst:
		default:
			close(releaseFirst)
		}
	})
	a, tt, _, _ := batchApp(t, "喜欢", func(id string, w http.ResponseWriter, r *http.Request) {
		if id == "1" {
			firstStarted.Store(true)
			select {
			case <-releaseFirst:
			case <-r.Context().Done():
				return
			}
		}
		_, _ = io.WriteString(w, "v"+id)
	}, []dy.Video{played("1"), played("2")})

	if err := tt.Click("下载全部"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a, tt, func() bool { return firstStarted.Load() && tt.HasText("等待中") })

	// Cancel the queued job (#2, shown first in newest-first dialog) via its UI button while #1 runs.
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("cancel queued job: %v", err)
	}
	tt.Frame()
	if a.dl.jobs[1].queued || a.dl.jobs[1].state() != "已中断" {
		t.Fatalf("queued job after cancel: queued=%v state=%q", a.dl.jobs[1].queued, a.dl.jobs[1].state())
	}
	close(releaseFirst)
	waitFor(t, a, tt, func() bool {
		return a.dl.batch == nil && a.dl.jobs[0].Completed && a.dl.jobs[1].state() == "已中断"
	})

	// Switching accounts stops an active batch download cleanly.
	stopA2 := make(chan struct{})
	t.Cleanup(func() { close(stopA2) })
	a2, tt2, _, _ := batchApp(t, "喜欢", func(_ string, w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-stopA2:
		}
	}, []dy.Video{played("1"), played("2")})
	if err := tt2.Click("下载全部"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, a2, tt2, func() bool { return a2.dl.batch != nil && tt2.HasText("等待中") })
	a2.resetAccount()
	if a2.dl.batch != nil || slices.ContainsFunc(a2.dl.jobs, func(j *dyDownloadJob) bool { return j.queued }) {
		t.Fatalf("resetAccount did not stop batch: batch=%v jobs=%+v", a2.dl.batch, a2.dl.jobs)
	}
	a2.cancelAllDownloads()
}

func TestDownloadOverlayRetryReattachesDedupesAndReplacesStaleCards(t *testing.T) {
	var failPlay atomic.Bool
	failPlay.Store(true)
	var playHits atomic.Int32
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/aweme/detail/"):
			id := r.URL.Query().Get("aweme_id")
			_, _ = io.WriteString(w, `{"status_code":0,"aweme_detail":{"aweme_id":"`+id+`","desc":"重试测试","video":{"play_addr":{"url_list":["https://x.test/aweme/v1/play/?id=`+id+`"]}}}}`)
		case strings.Contains(r.URL.Path, "/aweme/v1/play/"):
			playHits.Add(1)
			if failPlay.Load() {
				http.Error(w, "err", http.StatusInternalServerError)
				return
			}
			_, _ = io.WriteString(w, "ok-video")
		default:
			http.NotFound(w, r)
		}
	})
	home := t.TempDir()
	downloads := filepath.Join(home, "Downloads")
	settings := filepath.Join(home, "settings.json")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	// (a) Failed download -> 清除记录 detaches job -> overlay 重试下载 re-attaches it to a.dl.jobs & persists.
	s1 := &slot{v: played("r1")}
	a := withRoots(&app{
		pages:              []*page{{title: "推荐", done: true, list: []*slot{s1}}},
		c:                  c,
		settingsFile:       settings,
		downloadConfirmOff: true,
		posted:             make(chan func(), 64),
	})
	t.Cleanup(a.cancelAllDownloads)
	a.loadDyDownloads()
	ready(t, s1)
	tt := newTester(a)
	tt.Frame()

	tt.Key(ui.Shift, ui.KeyD)
	waitFor(t, a, tt, func() bool { return len(a.downloads) == 1 && a.downloads[0].state == dlFailed })

	a.dl.open = true
	tt.Frame()
	if err := tt.Click("清除记录"); err != nil {
		t.Fatalf("清除记录: %v", err)
	}
	a.dl.open = false
	tt.Frame()
	if len(a.dl.jobs) != 0 {
		t.Fatalf("expected jobs cleared, got %d", len(a.dl.jobs))
	}

	failPlay.Store(false)
	if err := tt.Click("重试下载"); err != nil {
		t.Fatalf("overlay 重试下载: %v", err)
	}
	waitFor(t, a, tt, func() bool {
		return len(a.dl.jobs) == 1 && a.dl.jobs[0].Completed && len(a.downloads) == 1 && a.downloads[0].state == dlDone
	})
	if b, err := os.ReadFile(filepath.Join(downloads, "抖音-作者-r1.mp4")); err != nil || string(b) != "ok-video" {
		t.Fatalf("reattached retry file = %q, %v", b, err)
	}
	reloaded := &app{settingsFile: settings}
	reloaded.loadDyDownloads()
	if len(reloaded.dl.jobs) != 1 || reloaded.dl.jobs[0].ID != "r1" || !reloaded.dl.jobs[0].Completed {
		t.Fatalf("reattached job not persisted: %+v", reloaded.dl.jobs)
	}

	// (b) Overlay 重试下载 refuses duplicate transfer when the same post ID is already queued/active.
	failPlay.Store(true)
	playHits.Store(0)
	s2 := &slot{v: played("r2")}
	a2 := withRoots(&app{
		pages:              []*page{{title: "推荐", done: true, list: []*slot{s2}}},
		c:                  c,
		downloadConfirmOff: true,
		posted:             make(chan func(), 64),
	})
	t.Cleanup(a2.cancelAllDownloads)
	ready(t, s2)
	tt2 := newTester(a2)
	tt2.Frame()

	tt2.Key(ui.Shift, ui.KeyD)
	waitFor(t, a2, tt2, func() bool { return len(a2.downloads) == 1 && a2.downloads[0].state == dlFailed })
	prevSaved := s2.saved
	hitsBefore := playHits.Load()

	// Another job for r2 is now queued (e.g. from batch download).
	a2.dl.jobs = []*dyDownloadJob{{Platform: platformDouyin, ID: "r2", Dst: filepath.Join(downloads, "抖音-作者-r2.mp4"), queued: true, batch: true}}
	if err := tt2.Click("重试下载"); err != nil {
		t.Fatalf("overlay 重试下载 while queued: %v", err)
	}
	tt2.Frame()
	if !tt2.HasText("已在下载列表中") {
		t.Fatalf("duplicate overlay retry missing toast, texts=%q", tt2.Texts())
	}
	if len(a2.downloads) != 0 || s2.saved != prevSaved || playHits.Load() != hitsBefore {
		t.Fatalf("duplicate overlay retry should drop stale card without restarting: downloads=%d saved=%q hits=%d/%d",
			len(a2.downloads), s2.saved, playHits.Load(), hitsBefore)
	}

	// (c) Cross-slot re-download of the same post ID removes the earlier slot's failed overlay card.
	failPlay.Store(true)
	s3a := &slot{v: played("r3")}
	s3b := &slot{v: played("r3")}
	a3 := withRoots(&app{
		pages:              []*page{{title: "推荐", done: true, list: []*slot{s3a, s3b}}},
		c:                  c,
		downloadConfirmOff: true,
		posted:             make(chan func(), 64),
	})
	t.Cleanup(a3.cancelAllDownloads)
	ready(t, s3a)
	ready(t, s3b)
	tt3 := newTester(a3)
	tt3.Frame()

	a3.save(s3a)
	waitFor(t, a3, tt3, func() bool { return len(a3.downloads) == 1 && a3.downloads[0].state == dlFailed })

	failPlay.Store(false)
	a3.save(s3b)
	waitFor(t, a3, tt3, func() bool {
		return len(a3.downloads) == 1 && a3.downloads[0].slot == s3b && a3.downloads[0].state == dlDone
	})
	if len(a3.downloads) != 1 {
		t.Fatalf("expected stale cross-slot failed card removed, got %d cards", len(a3.downloads))
	}
}

func TestCancelAllActiveTransfersCancelsStandaloneAndListTasks(t *testing.T) {
	listCtx, listCancel := context.WithCancel(context.Background())
	photoCtx, photoCancel := context.WithCancel(context.Background())
	clipCtx, clipCancel := context.WithCancel(context.Background())
	doneCalled := false

	a := &app{
		dl: dyDownloads{
			batch: &dyBatch{platform: platformDouyin, from: "喜欢"},
			jobs: []*dyDownloadJob{
				{Platform: platformDouyin, ID: "running", cancel: listCancel},
				{Platform: platformDouyin, ID: "queued", queued: true, batch: true},
			},
		},
		downloads: []*downloadTask{
			{kind: downloadAlbumCurrent, state: dlRunning, cancel: photoCancel},
			{kind: downloadLiveClip, state: dlRunning, cancel: clipCancel},
			{kind: downloadAlbumCurrent, state: dlDone, cancel: func() { doneCalled = true }},
		},
	}

	a.cancelAllActiveTransfers()

	if listCtx.Err() != context.Canceled {
		t.Fatalf("list job ctx err = %v, want Canceled", listCtx.Err())
	}
	if photoCtx.Err() != context.Canceled {
		t.Fatalf("standalone downloadAlbumCurrent ctx err = %v, want Canceled", photoCtx.Err())
	}
	if clipCtx.Err() != context.Canceled {
		t.Fatalf("standalone downloadLiveClip ctx err = %v, want Canceled", clipCtx.Err())
	}
	if a.dl.batch != nil {
		t.Fatal("cancelAllActiveTransfers did not clear active batch")
	}
	if len(a.dl.jobs) != 1 || a.dl.jobs[0].ID != "running" {
		t.Fatalf("queued batch job should be removed, got jobs=%d", len(a.dl.jobs))
	}
	if doneCalled {
		t.Fatal("cancelAllActiveTransfers should not call cancel on finished tasks")
	}
}



