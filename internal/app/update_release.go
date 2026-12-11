package app

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
)

const (
	defaultMirrorFeedURL   = "https://download.imfourj.cn/jvideo/latest.json"
	defaultGitHubFeedURL   = "https://api.github.com/repos/deepfry666/jvideo/releases/latest"
	defaultReleasesPageURL = "https://github.com/deepfry666/jvideo/releases"

	checksumAssetName  = "SHA256SUMS.txt"
	signatureAssetName = "SHA256SUMS.txt.sig"
	// defaultUpdatePublicKey 是用于验证应用内更新 SHA256SUMS.txt.sig 的内置 Ed25519 公钥
	// （32 字节公钥的标准 Base64 编码）。
	// 对应私钥存于仓库 Secret `UPDATE_SIGNING_KEY`，备份在 1Password「Jvideo 更新签名密钥」。
	defaultUpdatePublicKey = "QE57ocltt+c941iv6SYHp0HSxdBaNF07kP9M6nfzFyE="

	updateTempPrefix   = "jvideo-update-"
	maxUpdateFeedBytes = 1 << 20   // 1 MiB
	maxChecksumBytes   = 64 << 10  // 64 KiB
	maxSignatureBytes  = 4 << 10   // 4 KiB
	maxInstallerBytes           = 512 << 20 // 512 MiB
	feedRequestTimeout          = 10 * time.Second
	checksumRequestTimeout      = 30 * time.Second
	updateResponseHeaderTimeout = 30 * time.Second
	updateBodyStallTimeout      = time.Minute
)

type releaseFeed struct {
	TagName    string         `json:"tag_name"`
	Body       string         `json:"body"`
	HTMLURL    string         `json:"html_url"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

type releaseAsset struct {
	Name               string `json:"name"`
	Size               int64  `json:"size"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

type semver struct {
	major int
	minor int
	patch int
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	s = strings.TrimPrefix(s, "V")
	if s == "" || strings.ContainsAny(s, "-+") {
		return semver{}, false
	}
	parts := strings.Split(s, ".")
	if len(parts) != 3 {
		return semver{}, false
	}
	var nums [3]int
	for i, p := range parts {
		if p == "" {
			return semver{}, false
		}
		for _, ch := range p {
			if ch < '0' || ch > '9' {
				return semver{}, false
			}
		}
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, false
		}
		nums[i] = n
	}
	return semver{major: nums[0], minor: nums[1], patch: nums[2]}, true
}

func (v semver) compare(other semver) int {
	switch {
	case v.major != other.major:
		if v.major < other.major {
			return -1
		}
		return 1
	case v.minor != other.minor:
		if v.minor < other.minor {
			return -1
		}
		return 1
	case v.patch != other.patch:
		if v.patch < other.patch {
			return -1
		}
		return 1
	default:
		return 0
	}
}

func (v semver) String() string {
	return fmt.Sprintf("%d.%d.%d", v.major, v.minor, v.patch)
}

func isTrustedUpdateURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("无效下载地址：%w", err)
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return fmt.Errorf("拒绝非 HTTPS 更新地址：%s", u.Scheme)
	}
	if u.User != nil {
		return errors.New("拒绝带凭据的更新地址")
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "download.imfourj.cn",
		host == "api.github.com",
		host == "github.com",
		strings.HasSuffix(host, ".githubusercontent.com") && len(host) > len(".githubusercontent.com"):
		return nil
	default:
		return fmt.Errorf("不受信任的更新域名：%s", host)
	}
}

func parseSHA256Sum(content, filename string) (string, bool) {
	sc := bufio.NewScanner(strings.NewReader(content))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sum := strings.ToLower(fields[0])
		if len(sum) != 64 {
			continue
		}
		if _, err := hex.DecodeString(sum); err != nil {
			continue
		}
		name := strings.TrimPrefix(fields[len(fields)-1], "*")
		if strings.EqualFold(name, filename) {
			return sum, true
		}
	}
	return "", false
}

func parseUpdatePublicKey(b64 string) (ed25519.PublicKey, error) {
	trimmed := strings.TrimSpace(b64)
	if trimmed == "" || strings.HasPrefix(trimmed, "PLACEHOLDER_") {
		return nil, errors.New("更新验签公钥未配置")
	}
	raw, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("更新验签公钥格式无效：%w", err)
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("更新验签公钥长度无效（%d 字节）", len(raw))
	}
	return ed25519.PublicKey(raw), nil
}

func parseUpdateSignature(raw []byte) ([]byte, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, errors.New("校验签名文件为空，已取消安装")
	}
	sig, err := base64.StdEncoding.DecodeString(trimmed)
	if err != nil {
		return nil, fmt.Errorf("校验签名格式无效：%w", err)
	}
	if len(sig) != ed25519.SignatureSize {
		return nil, fmt.Errorf("校验签名长度无效（%d 字节）", len(sig))
	}
	return sig, nil
}

// releaseUpdater checks Jvideo's own domestic mirror (with GitHub Release
// fallback), verifies Ed25519 signatures over SHA256SUMS.txt and SHA-256
// checksums, and invokes the silent Windows installer for in-app upgrades.
type releaseUpdater struct {
	feeds          []string
	currentVersion func() string
	goos           string
	goarch         string
	packaged       func() bool
	httpClient     *http.Client
	allowAnyHost   bool
	publicKey      string // base64-encoded 32-byte Ed25519 public key; defaults to defaultUpdatePublicKey
	launchSetup      func(installerPath string) error
	openURL          func(rawURL string) error
	tempDir          string
	bodyStallTimeout time.Duration // optional override for tests; defaults to updateBodyStallTimeout
}

var defaultUpdateHTTPClient = sync.OnceValue(func() *http.Client {
	var tr http.RoundTripper
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		cp := dt.Clone()
		cp.ResponseHeaderTimeout = updateResponseHeaderTimeout
		tr = cp
	}
	return &http.Client{Transport: tr}
})

func defaultReleaseUpdater() *releaseUpdater {
	return &releaseUpdater{
		feeds:          []string{defaultMirrorFeedURL, defaultGitHubFeedURL},
		currentVersion: mygo.App.Version,
		goos:           runtime.GOOS,
		goarch:         runtime.GOARCH,
		packaged:       mygo.App.IsPackaged,
		publicKey:      defaultUpdatePublicKey,
		launchSetup:    launchWindowsInstaller,
		openURL:        mygo.Shell.OpenExternal,
	}
}

func (u *releaseUpdater) resolvedPublicKey() (ed25519.PublicKey, error) {
	b64 := strings.TrimSpace(u.publicKey)
	if b64 == "" {
		b64 = defaultUpdatePublicKey
	}
	return parseUpdatePublicKey(b64)
}

func (u *releaseUpdater) validateURL(raw string) error {
	if u.allowAnyHost {
		parsed, err := url.Parse(strings.TrimSpace(raw))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return fmt.Errorf("无效地址：%s", raw)
		}
		return nil
	}
	return isTrustedUpdateURL(raw)
}

func (u *releaseUpdater) client() *http.Client {
	base := u.httpClient
	if base == nil {
		base = defaultUpdateHTTPClient()
	}
	cp := *base
	prevRedirect := base.CheckRedirect
	cp.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("重定向次数过多")
		}
		if err := u.validateURL(req.URL.String()); err != nil {
			return err
		}
		if prevRedirect != nil {
			return prevRedirect(req, via)
		}
		return nil
	}
	return &cp
}

func (u *releaseUpdater) userAgent() string {
	ver := "dev"
	if u.currentVersion != nil {
		if v := strings.TrimSpace(u.currentVersion()); v != "" {
			ver = v
		}
	}
	return "Jvideo/" + ver
}

func (u *releaseUpdater) newRequest(ctx context.Context, rawURL, accept string) (*http.Request, error) {
	if err := u.validateURL(rawURL); err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", u.userAgent())
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	return req, nil
}

func (u *releaseUpdater) fetchFeed(ctx context.Context, feedURL string) (*releaseFeed, error) {
	reqCtx, cancel := context.WithTimeout(ctx, feedRequestTimeout)
	defer cancel()
	req, err := u.newRequest(reqCtx, feedURL, "application/vnd.github+json, application/json")
	if err != nil {
		return nil, err
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxUpdateFeedBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxUpdateFeedBytes {
		return nil, errors.New("更新清单体积超出限制")
	}
	var feed releaseFeed
	if err := json.Unmarshal(body, &feed); err != nil {
		return nil, fmt.Errorf("解析更新清单失败：%w", err)
	}
	return &feed, nil
}

type releaseCandidate struct {
	installer releaseAsset
	checksum  releaseAsset
	signature releaseAsset
}

type installerLaunchError struct {
	err error
}

func (e *installerLaunchError) Error() string {
	return fmt.Sprintf("启动安装程序失败：%v", e.err)
}

func (e *installerLaunchError) Unwrap() error { return e.err }

func (u *releaseUpdater) Check(ctx context.Context) (*release, error) {
	curRaw := ""
	if u.currentVersion != nil {
		curRaw = strings.TrimSpace(u.currentVersion())
	}
	var curVer semver
	hasCur := curRaw != ""
	if hasCur {
		var ok bool
		curVer, ok = parseSemver(curRaw)
		if !ok {
			return nil, fmt.Errorf("当前版本号无法解析：%s", curRaw)
		}
	}

	var lastErr, assetErr error
	var checked bool
	var best *release
	var bestVer semver
	var bestNotes, bestPageURL string
	var bestDirectAsset bool
	var bestCandidates []releaseCandidate
	for _, feedURL := range u.feeds {
		feed, err := u.fetchFeed(ctx, feedURL)
		if err != nil {
			lastErr = err
			continue
		}
		if feed.Draft || feed.Prerelease {
			lastErr = errors.New("未找到正式版发布记录")
			continue
		}
		remoteVer, ok := parseSemver(feed.TagName)
		if !ok {
			lastErr = fmt.Errorf("无效发布版本号：%q", feed.TagName)
			continue
		}
		if hasCur && remoteVer.compare(curVer) <= 0 {
			checked = true
			continue
		}

		inApp := u.goos == "windows" && (u.packaged == nil || u.packaged())
		hasBest := best != nil || len(bestCandidates) > 0
		cmpVer := 1
		if hasBest {
			cmpVer = remoteVer.compare(bestVer)
			if cmpVer < 0 {
				continue
			}
		}

		pageURL := fmt.Sprintf("%s/tag/v%s", defaultReleasesPageURL, remoteVer.String())
		if strings.TrimSpace(feed.HTMLURL) != "" && u.validateURL(feed.HTMLURL) == nil {
			pageURL = strings.TrimSpace(feed.HTMLURL)
		}

		if !inApp {
			targetURL := pageURL
			directAsset := false
			if u.goos == "darwin" {
				arch := u.goarch
				if arch == "" {
					arch = runtime.GOARCH
				}
				wantDMG := fmt.Sprintf("jvideo-%s-%s.dmg", remoteVer.String(), arch)
				if dmgAsset, ok := findAsset(feed.Assets, wantDMG); ok && u.validateURL(dmgAsset.BrowserDownloadURL) == nil {
					targetURL = strings.TrimSpace(dmgAsset.BrowserDownloadURL)
					directAsset = true
				}
			}
			notes := strings.TrimSpace(feed.Body)
			if hasBest && cmpVer == 0 {
				if bestDirectAsset || !directAsset {
					if best != nil && best.Notes == "" && notes != "" {
						best.Notes = notes
					}
					continue
				}
				if notes == "" && best != nil {
					notes = best.Notes
				}
			}
			openFn := u.openURL
			if openFn == nil {
				openFn = mygo.Shell.OpenExternal
			}
			openTarget := targetURL
			best = &release{
				Version:  remoteVer.String(),
				Notes:    notes,
				openOnly: true,
				pageURL:  openTarget,
				install: func(context.Context, func(int64, int64)) error {
					return openFn(openTarget)
				},
			}
			bestVer = remoteVer
			bestDirectAsset = directAsset
			bestCandidates = nil
			continue
		}

		arch := u.goarch
		if arch == "" {
			arch = runtime.GOARCH
		}
		wantInstaller := fmt.Sprintf("jvideo-setup-%s-%s.exe", remoteVer.String(), arch)
		installerAsset, okInst := findAsset(feed.Assets, wantInstaller)
		checksumAsset, okSum := findAsset(feed.Assets, checksumAssetName)
		signatureAsset, okSig := findAsset(feed.Assets, signatureAssetName)
		var missing []string
		if !okInst {
			missing = append(missing, wantInstaller)
		}
		if !okSum {
			missing = append(missing, checksumAssetName)
		}
		if !okSig {
			missing = append(missing, signatureAssetName)
		}
		if len(missing) > 0 {
			assetErr = fmt.Errorf("发布清单缺少 %s", strings.Join(missing, "、"))
			continue
		}
		if err := u.validateURL(installerAsset.BrowserDownloadURL); err != nil {
			assetErr = err
			continue
		}
		if err := u.validateURL(checksumAsset.BrowserDownloadURL); err != nil {
			assetErr = err
			continue
		}
		if err := u.validateURL(signatureAsset.BrowserDownloadURL); err != nil {
			assetErr = err
			continue
		}
		if !hasBest || remoteVer.compare(bestVer) > 0 {
			best = nil
			bestVer = remoteVer
			bestNotes = strings.TrimSpace(feed.Body)
			bestPageURL = pageURL
			bestCandidates = nil
		} else if bestNotes == "" {
			bestNotes = strings.TrimSpace(feed.Body)
		}
		bestCandidates = append(bestCandidates, releaseCandidate{
			installer: installerAsset,
			checksum:  checksumAsset,
			signature: signatureAsset,
		})
	}
	if len(bestCandidates) > 0 {
		candidates := append([]releaseCandidate(nil), bestCandidates...)
		best = &release{
			Version: bestVer.String(),
			Notes:   bestNotes,
			pageURL: bestPageURL,
			install: func(ctx context.Context, progress func(done, total int64)) error {
				return u.downloadAndInstallCandidates(ctx, candidates, progress)
			},
		}
	}
	if best != nil {
		return best, nil
	}
	if assetErr != nil {
		return nil, assetErr
	}
	if checked {
		return nil, nil
	}
	if lastErr == nil {
		lastErr = errors.New("未配置更新源")
	}
	return nil, lastErr
}

func (u *releaseUpdater) downloadAndInstallCandidates(ctx context.Context, candidates []releaseCandidate, progress func(done, total int64)) error {
	var lastErr error
	for _, cand := range candidates {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := u.downloadAndInstall(ctx, cand.installer, cand.checksum, cand.signature, progress)
		if err == nil {
			return nil
		}
		if ctx.Err() != nil {
			return err
		}
		var launchErr *installerLaunchError
		if errors.As(err, &launchErr) {
			return err
		}
		lastErr = err
	}
	if lastErr == nil {
		return errors.New("没有可用的更新源")
	}
	return lastErr
}

func findAsset(assets []releaseAsset, name string) (releaseAsset, bool) {
	for _, a := range assets {
		if strings.EqualFold(strings.TrimSpace(a.Name), name) && strings.TrimSpace(a.BrowserDownloadURL) != "" {
			return a, true
		}
	}
	return releaseAsset{}, false
}

func (u *releaseUpdater) fetchLimitedBytes(ctx context.Context, rawURL string, maxBytes int64, label string) ([]byte, error) {
	reqCtx, cancel := context.WithTimeout(ctx, checksumRequestTimeout)
	defer cancel()
	req, err := u.newRequest(reqCtx, rawURL, "text/plain, */*")
	if err != nil {
		return nil, err
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("获取%s失败：%w", label, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("获取%s失败：HTTP %d", label, resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("读取%s失败：%w", label, err)
	}
	if int64(len(raw)) > maxBytes {
		return nil, fmt.Errorf("%s体积异常", label)
	}
	return raw, nil
}

func (u *releaseUpdater) fetchChecksum(ctx context.Context, checksumAsset, signatureAsset releaseAsset, installerName string) (string, error) {
	pub, err := u.resolvedPublicKey()
	if err != nil {
		return "", err
	}
	raw, err := u.fetchLimitedBytes(ctx, checksumAsset.BrowserDownloadURL, maxChecksumBytes, "校验文件")
	if err != nil {
		return "", err
	}
	sigRaw, err := u.fetchLimitedBytes(ctx, signatureAsset.BrowserDownloadURL, maxSignatureBytes, "校验签名文件")
	if err != nil {
		return "", err
	}
	sig, err := parseUpdateSignature(sigRaw)
	if err != nil {
		return "", err
	}
	if !ed25519.Verify(pub, raw, sig) {
		return "", errors.New("校验文件签名验证失败，已取消安装")
	}
	sum, ok := parseSHA256Sum(string(raw), installerName)
	if !ok {
		return "", fmt.Errorf("校验文件缺少 %s 的 SHA-256 记录", installerName)
	}
	return sum, nil
}

func (u *releaseUpdater) downloadAndInstall(ctx context.Context, installerAsset, checksumAsset, signatureAsset releaseAsset, progress func(done, total int64)) error {
	expectedSum, err := u.fetchChecksum(ctx, checksumAsset, signatureAsset, installerAsset.Name)
	if err != nil {
		return err
	}

	stallTimeout := u.bodyStallTimeout
	if stallTimeout <= 0 {
		stallTimeout = updateBodyStallTimeout
	}
	dlCtx, dlCancel := context.WithCancel(ctx)
	defer dlCancel()

	req, err := u.newRequest(dlCtx, installerAsset.BrowserDownloadURL, "application/octet-stream, */*")
	if err != nil {
		return err
	}
	resp, err := u.client().Do(req)
	if err != nil {
		return fmt.Errorf("下载安装包失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载安装包失败：HTTP %d", resp.StatusCode)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = installerAsset.Size
	}
	if total > maxInstallerBytes {
		return errors.New("安装包体积超出限制")
	}

	tmpDir, err := os.MkdirTemp(u.tempDir, updateTempPrefix+"*")
	if err != nil {
		return fmt.Errorf("创建临时目录失败：%w", err)
	}
	keepTmp := false
	defer func() {
		if !keepTmp {
			_ = os.RemoveAll(tmpDir)
		}
	}()

	dstPath := filepath.Join(tmpDir, filepath.Base(installerAsset.Name))
	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return fmt.Errorf("创建安装包临时文件失败：%w", err)
	}

	var stalled atomic.Bool
	stallTimer := time.AfterFunc(stallTimeout, func() {
		stalled.Store(true)
		dlCancel()
	})
	defer stallTimer.Stop()

	hasher := sha256.New()
	var written int64
	buf := make([]byte, 64*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			stallTimer.Reset(stallTimeout)
			written += int64(n)
			if written > maxInstallerBytes {
				_ = f.Close()
				return errors.New("安装包体积超出限制")
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return fmt.Errorf("写入安装包失败：%w", werr)
			}
			_, _ = hasher.Write(buf[:n])
			if progress != nil && total > 0 {
				// Reserve 100% until SHA-256 verification completes so the UI
				// switches to "安装中…" only when launching the installer.
				reported := written
				if reported >= total {
					reported = total - 1
				}
				if reported > 0 {
					progress(reported, total)
				}
			}
		}
		if errors.Is(rerr, io.EOF) {
			break
		}
		if rerr != nil {
			_ = f.Close()
			if stalled.Load() {
				return fmt.Errorf("下载安装包超时（%s 未收到新数据）", stallTimeout)
			}
			return fmt.Errorf("下载安装包中断：%w", rerr)
		}
	}
	stallTimer.Stop()
	if err := f.Close(); err != nil {
		return fmt.Errorf("保存安装包失败：%w", err)
	}
	if written == 0 {
		return errors.New("下载的安装包为空")
	}
	if installerAsset.Size > 0 && written != installerAsset.Size {
		return fmt.Errorf("安装包大小不匹配（实际 %d 字节，预期 %d 字节）", written, installerAsset.Size)
	}
	actualSum := hex.EncodeToString(hasher.Sum(nil))
	if actualSum != expectedSum {
		return errors.New("安装包 SHA-256 校验失败，已取消安装")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	if progress != nil {
		done := total
		if done <= 0 {
			done = written
		}
		progress(done, done)
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	launch := u.launchSetup
	if launch == nil {
		launch = launchWindowsInstaller
	}
	if err := launch(dstPath); err != nil {
		return &installerLaunchError{err: err}
	}
	keepTmp = true
	return nil
}

func cleanupStaleUpdateDirs(delay time.Duration) {
	if delay > 0 {
		time.Sleep(delay)
	}
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), updateTempPrefix) {
			_ = os.RemoveAll(filepath.Join(os.TempDir(), e.Name()))
		}
	}
}
