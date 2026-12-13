package app

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"douyin/internal/aisub"
)

// fakeWebDAV is an in-memory WebDAV server supporting MKCOL, PROPFIND, PUT, GET, DELETE.
type fakeWebDAV struct {
	mu          sync.Mutex
	user, pass  string
	collections map[string]bool
	files       map[string][]byte
	redirects   map[string]string
	htmlPaths   map[string]bool
}

func newFakeWebDAV(user, pass string) *fakeWebDAV {
	return &fakeWebDAV{
		user:        user,
		pass:        pass,
		collections: map[string]bool{"/": true},
		files:       map[string][]byte{},
		redirects:   map[string]string{},
		htmlPaths:   map[string]bool{},
	}
}

func (f *fakeWebDAV) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.user != "" || f.pass != "" {
		u, p, ok := r.BasicAuth()
		if !ok || u != f.user || p != f.pass {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if dst, ok := f.redirects[r.URL.Path]; ok {
		http.Redirect(w, r, dst, http.StatusTemporaryRedirect)
		return
	}
	if f.htmlPaths[r.URL.Path] {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<html><body>Not WebDAV</body></html>")
		return
	}
	p := r.URL.Path
	switch r.Method {
	case "PROPFIND":
		dir := strings.TrimRight(p, "/") + "/"
		if !f.collections[dir] {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/xml")
		w.WriteHeader(http.StatusMultiStatus)
		_, _ = io.WriteString(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>`+dir+`</d:href></d:response></d:multistatus>`)
	case "MKCOL":
		dir := strings.TrimRight(p, "/") + "/"
		parent := filepath.ToSlash(filepath.Dir(strings.TrimRight(dir, "/")))
		if !strings.HasSuffix(parent, "/") {
			parent += "/"
		}
		if !f.collections[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		if f.collections[dir] {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		f.collections[dir] = true
		w.WriteHeader(http.StatusCreated)
	case http.MethodPut:
		parent := filepath.ToSlash(filepath.Dir(p))
		if !strings.HasSuffix(parent, "/") {
			parent += "/"
		}
		if !f.collections[parent] {
			w.WriteHeader(http.StatusConflict)
			return
		}
		b, _ := io.ReadAll(r.Body)
		f.files[p] = b
		w.WriteHeader(http.StatusCreated)
	case http.MethodGet:
		b, ok := f.files[p]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	case http.MethodDelete:
		if _, ok := f.files[p]; !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		delete(f.files, p)
		w.WriteHeader(http.StatusNoContent)
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// #189 & #185: backup strips device-local fields (keys, tokens, paths) and
// restore preserves the receiving computer's local values (including ExtPlayerPath
// and DownloadDir) while applying portable settings.
func TestSettingsBackupKeepLocalAndRestoreValidation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	srcFile := filepath.Join(dir, "src.json")
	dstFile := filepath.Join(dir, "dst.json")

	src := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	src.loadSettings(srcFile)
	src.autoNext = true
	src.commentsBelow = true
	src.dockAwayMode = dockAwayPlaying
	src.ext.id = "mpv"
	src.ext.path = "/mac/custom/mpv"
	src.ext.args = "--vo=gpu-next"
	src.downloadDir = "/mac/downloads"
	src.hgSignerToken = "secret-token"
	src.hgSourceReader = true
	src.aiSub.cfg = aisub.Config{
		BaseURL:   "https://api.groq.com/openai/v1",
		APIKey:    "sk-secret-stt",
		Model:     "whisper-large-v3-turbo",
		LLMAPIKey: "sk-secret-llm",
		Bilingual: true,
	}

	raw, err := src.settingsBackupJSON(time.Now())
	if err != nil {
		t.Fatalf("settingsBackupJSON: %v", err)
	}
	if strings.Contains(string(raw), "sk-secret") || strings.Contains(string(raw), "secret-token") ||
		strings.Contains(string(raw), "/mac/custom/mpv") || strings.Contains(string(raw), "/mac/downloads") ||
		strings.Contains(string(raw), "MyDouyin") {
		t.Fatalf("backup leaked local/secret or wrong brand: %s", raw)
	}
	if !strings.Contains(string(raw), `"format": "jvideo-settings"`) {
		t.Fatalf("backup missing Jvideo format: %s", raw)
	}

	// Destination machine has its own local ExtPlayerPath, DownloadDir, APIKey, Mode.
	dst := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	dst.loadSettings(dstFile)
	dst.mode = modeBili
	dst.ext.path = `C:\Tools\mpv.exe`
	dst.downloadDir = `D:\Videos`
	dst.hgSignerToken = "dst-token"
	dst.aiSub.cfg = aisub.Config{APIKey: "dst-stt-key", LLMAPIKey: "dst-llm-key"}
	dst.saveSettings()

	bk, err := dst.restoreSettings(raw)
	if err != nil {
		t.Fatalf("restoreSettings: %v", err)
	}
	if bk.Format != settingsBackupFormat || bk.Version != settingsBackupVersion {
		t.Fatalf("unexpected backup header: %+v", bk)
	}
	if !dst.autoNext || !dst.commentsBelow || dst.dockAwayMode != dockAwayPlaying || dst.ext.id != "mpv" || dst.ext.args != "--vo=gpu-next" {
		t.Fatalf("portable settings not restored: autoNext=%v below=%v dockAwayMode=%q ext=%+v",
			dst.autoNext, dst.commentsBelow, dst.dockAwayMode, dst.ext)
	}
	if dst.ext.path != `C:\Tools\mpv.exe` || dst.downloadDir != `D:\Videos` || dst.hgSignerToken != "dst-token" ||
		dst.aiSub.cfg.APIKey != "dst-stt-key" || dst.aiSub.cfg.LLMAPIKey != "dst-llm-key" || dst.mode != modeBili {
		t.Fatalf("local fields overwritten on restore: ext.path=%q dl=%q tok=%q ai=%+v mode=%v",
			dst.ext.path, dst.downloadDir, dst.hgSignerToken, dst.aiSub.cfg, dst.mode)
	}

	// Invalid, corrupt, and future-version backups are rejected cleanly.
	for _, bad := range []string{
		`not json`,
		`{"format":"other","version":1,"settings":{}}`,
		`{"format":"jvideo-settings","version":99,"settings":{}}`,
		`{"format":"jvideo-settings","version":1}`,
	} {
		if _, err := dst.restoreSettings([]byte(bad)); err == nil {
			t.Fatalf("expected error for invalid backup %s", bad)
		}
	}
}

// #214 & #292: WebDAV handles canonical redirects, rejects ordinary HTML pages,
// places Jianguoyun root backups under /dav/Jvideo/, runs a real write probe,
// and supports per-device Dir subfolders while rejecting "..".
func TestWebDAVProbeCanonicalAndCustomDir(t *testing.T) {
	t.Parallel()
	dav := newFakeWebDAV("alice", "app-pass")
	dav.collections["/dav/"] = true
	dav.collections["/dav/Jvideo/"] = true
	dav.redirects["/legacy"] = "/dav/Jvideo/"
	dav.htmlPaths["/not-dav/"] = true

	srv := httptest.NewServer(dav)
	defer srv.Close()

	// 1. Canonical redirect resolves to /dav/Jvideo/ for both upload and download (#214).
	d := davClient{cfg: webdavConfig{URL: srv.URL + "/legacy", User: "alice", Password: "app-pass"}, http: srv.Client()}
	if err := d.check(context.Background()); err != nil {
		t.Fatalf("check redirect: %v", err)
	}
	// Write probe must have cleaned up its test file.
	dav.mu.Lock()
	_, leftover := dav.files["/dav/Jvideo/"+webdavProbeName]
	dav.mu.Unlock()
	if leftover {
		t.Fatal("write probe left test file behind")
	}

	payload := []byte(`{"format":"jvideo-settings","version":1,"settings":{"autoNext":true}}`)
	if err := d.upload(context.Background(), payload); err != nil {
		t.Fatalf("upload via redirect: %v", err)
	}
	got, err := d.download(context.Background())
	if err != nil || string(got) != string(payload) {
		t.Fatalf("download via redirect: err=%v got=%q", err, got)
	}

	// 2. Ordinary HTML page returns a clear error instead of succeeding.
	htmlD := davClient{cfg: webdavConfig{URL: srv.URL + "/not-dav/", User: "alice", Password: "app-pass"}, http: srv.Client()}
	if err := htmlD.check(context.Background()); err == nil {
		t.Fatal("expected ordinary HTML page to fail WebDAV check")
	}

	// 3. Custom Dir creates intermediate folders and isolates device backups (#292).
	dHome := davClient{cfg: webdavConfig{URL: srv.URL + "/dav/Jvideo/", Dir: "devices/home", User: "alice", Password: "app-pass"}, http: srv.Client()}
	if err := dHome.upload(context.Background(), payload); err != nil {
		t.Fatalf("upload custom dir: %v", err)
	}
	dav.mu.Lock()
	_, stored := dav.files["/dav/Jvideo/devices/home/"+webdavBackupName]
	dav.mu.Unlock()
	if !stored {
		t.Fatalf("expected backup under /dav/Jvideo/devices/home/%s, files=%v", webdavBackupName, dav.files)
	}

	// 4. Parent traversal in Dir is rejected.
	if _, err := davDirSegments("../escape"); err == nil {
		t.Fatal("expected .. in WebDAV Dir to be rejected")
	}

	// 5. Jianguoyun root auto-targets /dav/Jvideo/ (not MyDouyin).
	u, segs, err := (davClient{cfg: webdavConfig{URL: "https://dav.jianguoyun.com/dav/"}}).folder()
	if err != nil {
		t.Fatalf("jianguoyun folder: %v", err)
	}
	if u.Path != "/dav/Jvideo/" || len(segs) != 0 {
		t.Fatalf("jianguoyun root = (%q, %v), want (/dav/Jvideo/, [])", u.Path, segs)
	}
}

// #189 & 3bb0f3d: WebDAV upload & restore work end-to-end from 设置 → 通用 → WebDAV 云同步.
func TestWebDAVSettingsDialogFlow(t *testing.T) {
	dav := newFakeWebDAV("u", "p")
	dav.collections["/dav/"] = true
	srv := httptest.NewServer(dav)
	defer srv.Close()

	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}, posted: make(chan func(), 16)})
	a.loadSettings(file)
	a.autoNext = true
	a.backup.dav = webdavConfig{URL: srv.URL + "/dav/", Dir: "desk", User: "u", Password: "p"}
	a.backup.confirmRestore = func() bool { return true }

	tt := newTester(a)
	a.openSettings(settingsGeneral)
	tt.Frame()
	tvClickScrolled(t, a, tt, "WebDAV 云同步")
	tt.Frame()
	tvClickScrolled(t, a, tt, "上传备份")
	waitUntil(t, a, tt, "webdav upload finished", func() bool {
		return a.backup.busy == "" && tt.HasText("已上传设置备份到 WebDAV")
	})

	// Closing settings saves WebDAV credentials beside settings.json.
	a.settingsOpen = false
	tt.Frame()
	if loaded := loadWebDAV(webdavFile(file)); loaded.Dir != "desk" || loaded.User != "u" {
		t.Fatalf("saved webdav = %+v", loaded)
	}

	// Flip autoNext off, then restore from cloud.
	a.autoNext = false
	a.toast = ""
	a.openSettings(settingsGeneral)
	a.settingsDAVOpen = true
	tt.Frame()
	tvClickScrolled(t, a, tt, "从云端恢复")
	waitUntil(t, a, tt, "webdav restore finished", func() bool {
		return a.backup.busy == "" && a.autoNext
	})
	if !a.autoNext {
		t.Fatal("autoNext was not restored from WebDAV")
	}

	var stored backupFile
	dav.mu.Lock()
	raw := dav.files["/dav/desk/"+webdavBackupName]
	dav.mu.Unlock()
	if err := json.Unmarshal(raw, &stored); err != nil || stored.Format != settingsBackupFormat {
		t.Fatalf("stored backup invalid: err=%v stored=%+v", err, stored)
	}
}
