package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/wv2"
)

func TestOpenLoginWebView2MissingRecoveryAndInstall(t *testing.T) {
	wv2Err := errors.New("mygo: cannot create a web view: mygo: the Microsoft Edge WebView2 Runtime is not installed; get it from https://go.microsoft.com/fwlink/p/?LinkId=2124703")

	a := &app{posted: make(chan func(), 32)}
	a.web.a = a
	installed := false
	a.web.openFn = func(url string) error {
		if !installed {
			return wv2Err
		}
		return nil
	}
	var openedURLs []string
	a.openExternalURL = func(raw string) error {
		openedURLs = append(openedURLs, raw)
		return nil
	}

	a.openLogin()
	if !a.loginOpen || !a.login.webviewMissing {
		t.Fatalf("expected recovery dialog open, got loginOpen=%v webviewMissing=%v toast=%q", a.loginOpen, a.login.webviewMissing, a.toast)
	}
	if a.toast != "" {
		t.Fatalf("expected no truncated toast when recovery dialog opens, got %q", a.toast)
	}

	// Render the recovery dialog to verify layout/UI has no panics.
	tt := ui.NewTester(func(c *ui.Context) { a.loginPanel(c) }, 800, 600)
	tt.Frame()

	// Browser fallback button opens the official Microsoft link.
	a.openWebView2DownloadPage()
	if len(openedURLs) != 1 || openedURLs[0] != wv2.DownloadURL {
		t.Fatalf("openedURLs = %v, want [%s]", openedURLs, wv2.DownloadURL)
	}

	// Retrying before installation keeps the recovery dialog open with guidance.
	a.retryAfterWebView2(a.loginGen, false)
	if !a.loginOpen || !a.login.webviewMissing || !strings.Contains(a.login.webviewInstallErr, "仍未检测到") {
		t.Fatalf("retry before install: open=%v missing=%v err=%q", a.loginOpen, a.login.webviewMissing, a.login.webviewInstallErr)
	}

	// One-click install succeeds and transitions straight into Douyin QR login.
	origInstall := installWebView2Fn
	t.Cleanup(func() { installWebView2Fn = origInstall })
	installWebView2Fn = func(ctx context.Context, progress func(stage string, frac float64)) error {
		progress("正在下载…", 0.5)
		installed = true
		progress("正在安装…", 1)
		return nil
	}

	a.startWebView2Install()
	if !a.login.webviewInstalling {
		t.Fatal("expected webviewInstalling=true")
	}

	deadline := time.After(2 * time.Second)
	for a.login.webviewMissing {
		select {
		case fn := <-a.posted:
			fn()
		case <-deadline:
			t.Fatalf("timed out waiting for WebView2 install recovery; state=%+v", a.login)
		}
	}
	if !a.loginOpen || a.login.webviewMissing || a.login.status != "二维码载入中…" {
		t.Fatalf("after install: open=%v missing=%v status=%q", a.loginOpen, a.login.webviewMissing, a.login.status)
	}
	// Stop background pollLogin goroutine started by openLogin.
	a.loginOpen = false
	a.loginGen++
}

func TestVerifyWebView2MissingQueuesRetry(t *testing.T) {
	wv2Err := errors.New("mygo: the Microsoft Edge WebView2 Runtime is not installed; get it from https://go.microsoft.com/fwlink/p/?LinkId=2124703")

	a := &app{posted: make(chan func(), 16)}
	a.web.a = a
	a.web.openFn = func(url string) error { return wv2Err }

	called := 0
	a.verify("/aweme/v1/web/comment/list/", func() { called++ })
	a.verify("/aweme/v1/web/comment/list/reply/", func() { called++ })
	if !a.loginOpen || !a.login.webviewMissing || a.login.webviewVerifyPath != "/aweme/v1/web/comment/list/" {
		t.Fatalf("verify recovery state = %+v", a.login)
	}
	if len(a.login.retry) != 2 {
		t.Fatalf("queued retries = %d, want 2", len(a.login.retry))
	}
	for _, r := range a.login.retry {
		r.run()
	}
	if called != 2 {
		t.Fatalf("called = %d, want 2", called)
	}
}
