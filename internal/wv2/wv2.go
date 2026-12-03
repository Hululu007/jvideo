package wv2

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// DownloadURL is Microsoft's official Evergreen WebView2 Runtime Bootstrapper link.
	DownloadURL     = "https://go.microsoft.com/fwlink/p/?LinkId=2124703"
	browserExe      = "msedgewebview2.exe"
	clientDir       = "EBWebView"
	clientDLL       = "EmbeddedBrowserWebView.dll"
	downloadTimeout = 3 * time.Minute
	maxDownloadSize = 256 << 20 // 256 MiB safety cap
)

// Test hooks.
var (
	HTTPClient       *http.Client
	AllowAnyHost     bool
	DownloadAddr     = DownloadURL
	ExecInstaller    = runInstaller
	ExecSilentSetup  = runSilentInstaller
)

// IsRuntimeError reports whether err came from a missing, incomplete, or
// uninitializable Windows Microsoft Edge WebView2 Runtime.
func IsRuntimeError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "webview2 runtime") ||
		strings.Contains(msg, "webview2_browser_executable_folder") ||
		strings.Contains(msg, "linkid=2124703") ||
		strings.Contains(msg, "creating the webview2 environment") ||
		strings.Contains(msg, "msedgewebview2")
}

func archDir(goarch string) string {
	switch goarch {
	case "arm64":
		return "arm64"
	case "386":
		return "x86"
	default:
		return "x64"
	}
}

// ClientDLLPath returns the path to EmbeddedBrowserWebView.dll when dir holds a
// complete WebView2 runtime for goarch (both msedgewebview2.exe and
// EBWebView/<arch>/EmbeddedBrowserWebView.dll). Matching mygo's check ensures
// regular Edge Stable folders are never mistakenly selected.
func ClientDLLPath(dir, goarch string) string {
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	if _, err := os.Stat(filepath.Join(dir, browserExe)); err != nil {
		return ""
	}
	p := filepath.Join(dir, clientDir, archDir(goarch), clientDLL)
	if _, err := os.Stat(p); err != nil {
		return ""
	}
	return p
}

func parseDottedVersion(s string) []int {
	parts := strings.Split(strings.TrimSpace(s), ".")
	if len(parts) == 0 {
		return nil
	}
	v := make([]int, 0, len(parts))
	for _, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return nil
		}
		v = append(v, n)
	}
	return v
}

func compareDottedVersions(a, b []int) int {
	for i := 0; i < len(a) || i < len(b); i++ {
		var x, y int
		if i < len(a) {
			x = a[i]
		}
		if i < len(b) {
			y = b[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// FindBestInRoot checks root itself (Fixed Version layout) and its immediate
// subdirectories (Evergreen versioned folders), returning the highest-version
// valid WebView2 runtime directory.
func FindBestInRoot(root, goarch string) (string, []int) {
	if strings.TrimSpace(root) == "" {
		return "", nil
	}
	bestDir := ""
	var bestVer []int
	consider := func(dir string) {
		if ClientDLLPath(dir, goarch) == "" {
			return
		}
		v := parseDottedVersion(filepath.Base(dir))
		if bestDir == "" || compareDottedVersions(v, bestVer) > 0 {
			bestDir, bestVer = dir, v
		}
	}
	consider(root)
	entries, err := os.ReadDir(root)
	if err != nil {
		return bestDir, bestVer
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		consider(filepath.Join(root, entry.Name()))
	}
	return bestDir, bestVer
}

// FindFallbackDir locates an installed or app-local WebView2 runtime when
// mygo's default 32-bit ClientState\EBWebView lookup finds none.
func FindFallbackDir(goarch string, getenv func(string) string, exeDir string, regDirs []string) string {
	bestDir := ""
	var bestVer []int
	consider := func(dir string) {
		if dir == "" {
			return
		}
		cand, ver := FindBestInRoot(dir, goarch)
		if cand == "" {
			return
		}
		if bestDir == "" || compareDottedVersions(ver, bestVer) > 0 {
			bestDir, bestVer = cand, ver
		}
	}

	// 1. Prefer an app-local Fixed Version runtime placed beside the executable.
	if exeDir != "" {
		for _, sub := range []string{"WebView2", "EdgeWebView"} {
			if cand, _ := FindBestInRoot(filepath.Join(exeDir, sub), goarch); cand != "" {
				return cand
			}
		}
	}

	// 2. Check explicit directories discovered from registry fallbacks.
	for _, dir := range regDirs {
		consider(dir)
	}
	if bestDir != "" {
		return bestDir
	}

	// 3. Scan standard EdgeWebView (and Beta/Dev/Canary) roots on disk.
	channelSubdirs := []string{
		filepath.Join("Microsoft", "EdgeWebView", "Application"),
		filepath.Join("Microsoft", "Edge Beta", "Application"),
		filepath.Join("Microsoft", "Edge Dev", "Application"),
		filepath.Join("Microsoft", "Edge SxS", "Application"),
	}
	envNames := []string{"ProgramFiles(x86)", "ProgramFiles", "ProgramW6432", "LOCALAPPDATA"}
	if getenv != nil {
		for _, sub := range channelSubdirs {
			seen := map[string]bool{}
			for _, envName := range envNames {
				base := strings.TrimSpace(getenv(envName))
				if base == "" {
					continue
				}
				root := filepath.Join(base, sub)
				key := strings.ToLower(filepath.Clean(root))
				if seen[key] {
					continue
				}
				seen[key] = true
				consider(root)
			}
			if bestDir != "" {
				return bestDir
			}
		}
	}
	return bestDir
}

// IsTrustedDownloadURL verifies that raw is an HTTPS URL hosted on Microsoft's
// official download domains.
func IsTrustedDownloadURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("无效的 WebView2 下载地址：%w", err)
	}
	if !strings.EqualFold(parsed.Scheme, "https") {
		return fmt.Errorf("拒绝非 HTTPS 下载地址：%s", raw)
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return fmt.Errorf("下载地址缺少主机名：%s", raw)
	}
	for _, suffix := range []string{
		"microsoft.com",
		"msedge.net",
		"msecnd.net",
		"windowsupdate.com",
	} {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return nil
		}
	}
	return fmt.Errorf("拒绝非微软官方下载地址：%s", host)
}

// DownloadBootstrapper downloads MicrosoftEdgeWebview2Setup.exe into a fresh
// temporary directory and verifies its PE header.
func DownloadBootstrapper(
	ctx context.Context,
	baseClient *http.Client,
	rawURL string,
	allowAnyHost bool,
	progress func(done, total int64),
) (tmpDir, exePath string, err error) {
	validate := func(u string) error {
		if allowAnyHost {
			parsed, err := url.Parse(strings.TrimSpace(u))
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
				return fmt.Errorf("无效下载地址：%s", u)
			}
			return nil
		}
		return IsTrustedDownloadURL(u)
	}
	if err := validate(rawURL); err != nil {
		return "", "", err
	}

	var client http.Client
	if baseClient != nil {
		client = *baseClient
	}
	prevRedirect := client.CheckRedirect
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("重定向次数过多")
		}
		if err := validate(req.URL.String()); err != nil {
			return err
		}
		if prevRedirect != nil {
			return prevRedirect(req, via)
		}
		return nil
	}

	dlCtx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", "Jvideo/WebView2Bootstrap")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("下载 WebView2 安装程序失败：%w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("下载 WebView2 安装程序失败：HTTP %d", resp.StatusCode)
	}

	dir, err := os.MkdirTemp("", "jvideo-webview2-*")
	if err != nil {
		return "", "", fmt.Errorf("创建临时目录失败：%w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.RemoveAll(dir)
		}
	}()

	dstPath := filepath.Join(dir, "MicrosoftEdgeWebview2Setup.exe")
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return "", "", fmt.Errorf("写入安装程序失败：%w", err)
	}

	buf := make([]byte, 32*1024)
	var written int64
	var head [2]byte
	headN := 0
	total := resp.ContentLength
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if written+int64(n) > maxDownloadSize {
				_ = f.Close()
				return "", "", errors.New("下载的安装程序体积异常")
			}
			if headN < len(head) {
				copied := copy(head[headN:], buf[:n])
				headN += copied
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return "", "", fmt.Errorf("保存安装程序失败：%w", werr)
			}
			written += int64(n)
			if progress != nil {
				progress(written, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = f.Close()
			return "", "", fmt.Errorf("下载 WebView2 安装程序中断：%w", rerr)
		}
	}
	if err := f.Close(); err != nil {
		return "", "", fmt.Errorf("关闭安装程序文件失败：%w", err)
	}
	if headN < 2 || head[0] != 'M' || head[1] != 'Z' {
		return "", "", errors.New("下载的文件不是有效的 Windows 安装程序")
	}

	cleanup = false
	return dir, dstPath, nil
}

// InstallRuntime downloads Microsoft's official Evergreen bootstrapper and
// executes it interactively (for in-app recovery).
func InstallRuntime(ctx context.Context, progress func(stage string, frac float64)) error {
	if progress != nil {
		progress("正在下载微软 Edge WebView2 安装程序…", 0)
	}
	dir, exePath, err := DownloadBootstrapper(ctx, HTTPClient, DownloadAddr, AllowAnyHost, func(done, total int64) {
		if progress == nil {
			return
		}
		frac := 0.0
		if total > 0 {
			frac = float64(done) / float64(total)
			if frac > 0.99 {
				frac = 0.99
			}
		}
		progress("正在下载微软 Edge WebView2 安装程序…", frac)
	})
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	if progress != nil {
		progress("正在运行微软官方安装程序，请在弹出窗口中完成安装…", 1)
	}
	return ExecInstaller(ctx, exePath)
}

// InstallRuntimeSilent downloads and installs the WebView2 Runtime silently
// (for jvideo-setup during Windows installation).
func InstallRuntimeSilent(ctx context.Context, report func(detail string)) error {
	if report != nil {
		report("正在下载微软 Edge WebView2 组件…")
	}
	dir, exePath, err := DownloadBootstrapper(ctx, HTTPClient, DownloadAddr, AllowAnyHost, nil)
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	if report != nil {
		report("正在安装 Microsoft Edge WebView2 Runtime…")
	}
	return ExecSilentSetup(ctx, exePath)
}
