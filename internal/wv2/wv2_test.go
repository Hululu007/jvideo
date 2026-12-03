package wv2

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func touchFile(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func makeFakeRuntime(t *testing.T, dir, arch string) string {
	t.Helper()
	touchFile(t, filepath.Join(dir, browserExe))
	touchFile(t, filepath.Join(dir, clientDir, arch, clientDLL))
	return dir
}

func TestIsRuntimeError(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("窗口还没打开"), false},
		{errors.New("mygo: cannot create a web view: mygo: the Microsoft Edge WebView2 Runtime is not installed; get it from https://go.microsoft.com/fwlink/p/?LinkId=2124703"), true},
		{errors.New("mygo: the WebView2 Runtime registered at C:\\foo is missing or incomplete; reinstall it from https://go.microsoft.com/fwlink/p/?LinkId=2124703"), true},
		{errors.New("WEBVIEW2_BROWSER_EXECUTABLE_FOLDER=C:\\bad holds no WebView2 Runtime"), true},
		{errors.New("creating the WebView2 environment: 0x80070002"), true},
	}
	for _, tc := range cases {
		if got := IsRuntimeError(tc.err); got != tc.want {
			t.Errorf("IsRuntimeError(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

func TestFindFallbackDir(t *testing.T) {
	t.Run("picks highest version from standard ProgramFiles(x86) root", func(t *testing.T) {
		pf86 := t.TempDir()
		appRoot := filepath.Join(pf86, "Microsoft", "EdgeWebView", "Application")
		makeFakeRuntime(t, filepath.Join(appRoot, "135.0.10.2"), "x64")
		newest := makeFakeRuntime(t, filepath.Join(appRoot, "138.0.3351.83"), "x64")
		// Edge Stable browser layout without msedgewebview2.exe must be ignored even if version is higher.
		touchFile(t, filepath.Join(appRoot, "140.0.0.1", clientDir, "x64", clientDLL))

		env := map[string]string{"ProgramFiles(x86)": pf86}
		got := FindFallbackDir("amd64", func(k string) string { return env[k] }, "", nil)
		if got != newest {
			t.Fatalf("got %q, want %q", got, newest)
		}
	})

	t.Run("prefers app-local Fixed Version runtime beside executable", func(t *testing.T) {
		exeDir := t.TempDir()
		localRT := makeFakeRuntime(t, filepath.Join(exeDir, "WebView2"), "x64")
		pf86 := t.TempDir()
		makeFakeRuntime(t, filepath.Join(pf86, "Microsoft", "EdgeWebView", "Application", "140.0.1.1"), "x64")

		env := map[string]string{"ProgramFiles(x86)": pf86}
		got := FindFallbackDir("amd64", func(k string) string { return env[k] }, exeDir, nil)
		if got != localRT {
			t.Fatalf("got %q, want %q", got, localRT)
		}
	})

	t.Run("falls back to Edge Beta when Evergreen is absent", func(t *testing.T) {
		pf86 := t.TempDir()
		beta := makeFakeRuntime(t, filepath.Join(pf86, "Microsoft", "Edge Beta", "Application", "139.0.1.1"), "x64")
		env := map[string]string{"ProgramFiles(x86)": pf86}
		if got := FindFallbackDir("amd64", func(k string) string { return env[k] }, "", nil); got != beta {
			t.Fatalf("got %q, want %q", got, beta)
		}
	})

	t.Run("uses registry fallback dir when standard roots are empty", func(t *testing.T) {
		custom := makeFakeRuntime(t, filepath.Join(t.TempDir(), "137.0.0.1"), "arm64")
		got := FindFallbackDir("arm64", func(string) string { return "" }, "", []string{custom})
		if got != custom {
			t.Fatalf("got %q, want %q", got, custom)
		}
	})

	t.Run("ignores wrong architecture runtime", func(t *testing.T) {
		pf86 := t.TempDir()
		makeFakeRuntime(t, filepath.Join(pf86, "Microsoft", "EdgeWebView", "Application", "138.0.0.1"), "x86")
		env := map[string]string{"ProgramFiles(x86)": pf86}
		if got := FindFallbackDir("amd64", func(k string) string { return env[k] }, "", nil); got != "" {
			t.Fatalf("got %q, want empty", got)
		}
	})
}

func TestIsTrustedDownloadURL(t *testing.T) {
	good := []string{
		DownloadURL,
		"https://msedge.sf.dl.delivery.mp.microsoft.com/filestreamingservice/files/abc/MicrosoftEdgeWebview2Setup.exe",
		"https://download.windowsupdate.com/foo.exe",
	}
	for _, u := range good {
		if err := IsTrustedDownloadURL(u); err != nil {
			t.Errorf("expected trusted URL %q, got err: %v", u, err)
		}
	}
	bad := []string{
		"http://go.microsoft.com/fwlink/p/?LinkId=2124703",
		"https://evil-microsoft.com/setup.exe",
		"https://example.com/MicrosoftEdgeWebview2Setup.exe",
	}
	for _, u := range bad {
		if err := IsTrustedDownloadURL(u); err == nil {
			t.Errorf("expected untrusted URL %q to be rejected", u)
		}
	}
}

func TestDownloadBootstrapper(t *testing.T) {
	payload := append([]byte("MZ"), bytes.Repeat([]byte{0x90}, 2048)...)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			_, _ = w.Write(payload)
		case "/bad":
			_, _ = w.Write([]byte("not an exe"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	var lastDone, lastTotal int64
	dir, exe, err := DownloadBootstrapper(context.Background(), srv.Client(), srv.URL+"/ok", true, func(done, total int64) {
		lastDone, lastTotal = done, total
	})
	if err != nil {
		t.Fatalf("download ok: %v", err)
	}
	defer os.RemoveAll(dir)
	got, err := os.ReadFile(exe)
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("downloaded payload mismatch: err=%v len=%d", err, len(got))
	}
	if lastDone != int64(len(payload)) || lastTotal != int64(len(payload)) {
		t.Fatalf("progress = %d/%d, want %d/%d", lastDone, lastTotal, len(payload), len(payload))
	}

	if _, _, err := DownloadBootstrapper(context.Background(), srv.Client(), srv.URL+"/bad", true, nil); err == nil {
		t.Fatal("expected non-PE payload to fail")
	}
	if _, _, err := DownloadBootstrapper(context.Background(), srv.Client(), srv.URL+"/missing", true, nil); err == nil {
		t.Fatal("expected HTTP 404 to fail")
	}
}
