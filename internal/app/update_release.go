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
	"log"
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
	defaultWebsiteURL      = "https://jvideo.imfourj.cn/"

	checksumAssetName  = "SHA256SUMS.txt"
	signatureAssetName = "SHA256SUMS.txt.sig"
	// defaultUpdatePublicKey 是用于验证应用内更新 SHA256SUMS.txt.sig 的内置 Ed25519 公钥
	// （32 字节公钥的标准 Base64 编码）。
	// 对应私钥存于仓库 Secret `UPDATE_SIGNING_KEY`，备份在 1Password「Jvideo 更新签名密钥」。
	defaultUpdatePublicKey = "QE57ocltt+c941iv6SYHp0HSxdBaNF07kP9M6nfzFyE="

	updateTempPrefix             = "jvideo-update-"
	maxUpdateFeedBytes           = 1 << 20   // 1 MiB
	maxChecksumBytes             = 64 << 10  // 64 KiB
	maxSignatureBytes            = 4 << 10   // 4 KiB
	maxInstallerBytes            = 512 << 20 // 512 MiB
	feedRequestTimeout           = 10 * time.Second
	secondaryFeedGraceTimeout    = 2 * time.Second
	mirrorRefreshTimeout         = 3 * time.Second
	checksumRequestTimeout       = 30 * time.Second
	updateResponseHeaderTimeout  = 30 * time.Second
	updateBodyStallTimeout       = time.Minute
	defaultUpdateDownloadWorkers = 4
	maxUpdateDownloadWorkers     = 8
	defaultMinRangeDownloadBytes = 2 << 20 // 2 MiB
	maxRangeChunkRetries         = 2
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
		host == "jvideo.imfourj.cn",
		host == "api.github.com",
		host == "github.com",
		strings.HasSuffix(host, ".githubusercontent.com") && len(host) > len(".githubusercontent.com"):
		return nil
	default:
		return fmt.Errorf("不受信任的更新域名：%s", host)
	}
}

func updateSourceLabel(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	switch {
	case host == "download.imfourj.cn", host == "jvideo.imfourj.cn":
		return "国内镜像"
	case host == "github.com", host == "api.github.com", strings.HasSuffix(host, ".githubusercontent.com"):
		return "GitHub"
	default:
		return ""
	}
}

func updateHostForLog(rawURL string) string {
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil && u.Host != "" {
		return u.Host
	}
	return rawURL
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
	feeds                 []string
	currentVersion        func() string
	goos                  string
	goarch                string
	packaged              func() bool
	httpClient            *http.Client
	allowAnyHost          bool
	publicKey             string // base64-encoded 32-byte Ed25519 public key; defaults to defaultUpdatePublicKey
	launchSetup           func(installerPath string) error
	openURL               func(rawURL string) error
	tempDir               string
	bodyStallTimeout      time.Duration // optional override for tests; defaults to updateBodyStallTimeout
	secondaryGrace        time.Duration // optional override for tests; defaults to secondaryFeedGraceTimeout
	mirrorRefreshTimeout  time.Duration // optional override for tests; defaults to mirrorRefreshTimeout
	downloadWorkers       int           // optional override for tests; defaults to defaultUpdateDownloadWorkers
	minRangeDownloadBytes int64         // optional override for tests; defaults to defaultMinRangeDownloadBytes
}

var defaultUpdateHTTPClient = sync.OnceValue(func() *http.Client {
	var tr http.RoundTripper
	if dt, ok := http.DefaultTransport.(*http.Transport); ok {
		cp := dt.Clone()
		cp.ResponseHeaderTimeout = updateResponseHeaderTimeout
		cp.MaxIdleConnsPerHost = maxUpdateDownloadWorkers
		cp.ReadBufferSize = 128 << 10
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
	return u.fetchFeedWithTimeout(ctx, feedURL, feedRequestTimeout)
}

func (u *releaseUpdater) fetchFeedWithTimeout(ctx context.Context, feedURL string, timeout time.Duration) (*releaseFeed, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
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

type feedFetchResult struct {
	feed *releaseFeed
	err  error
	dur  time.Duration
}

func (u *releaseUpdater) resolvedSecondaryGrace() time.Duration {
	if u.secondaryGrace > 0 {
		return u.secondaryGrace
	}
	return secondaryFeedGraceTimeout
}

func (u *releaseUpdater) resolvedMirrorRefreshTimeout() time.Duration {
	if u.mirrorRefreshTimeout > 0 {
		return u.mirrorRefreshTimeout
	}
	return mirrorRefreshTimeout
}

func (u *releaseUpdater) resolvedDownloadWorkers() int {
	if u.downloadWorkers > 0 {
		if u.downloadWorkers > maxUpdateDownloadWorkers {
			return maxUpdateDownloadWorkers
		}
		return u.downloadWorkers
	}
	return defaultUpdateDownloadWorkers
}

func (u *releaseUpdater) resolvedMinRangeBytes() int64 {
	if u.minRangeDownloadBytes > 0 {
		return u.minRangeDownloadBytes
	}
	return defaultMinRangeDownloadBytes
}

func isUsableFeed(feed *releaseFeed, err error) bool {
	if err != nil || feed == nil || feed.Draft || feed.Prerelease {
		return false
	}
	_, ok := parseSemver(feed.TagName)
	return ok
}

// fetchFeeds queries all configured feeds concurrently. Once the primary feed
// (index 0, the domestic mirror) returns a valid release manifest, secondary
// feeds (GitHub) are given a short grace period so domestic users without a
// proxy never block for the full 10s GitHub timeout on every check.
func (u *releaseUpdater) fetchFeeds(ctx context.Context) []feedFetchResult {
	n := len(u.feeds)
	if n == 0 {
		return nil
	}
	results := make([]feedFetchResult, n)
	if n == 1 {
		start := time.Now()
		results[0].feed, results[0].err = u.fetchFeed(ctx, u.feeds[0])
		results[0].dur = time.Since(start)
		return results
	}

	secondaryCtx, secondaryCancel := context.WithCancel(ctx)
	defer secondaryCancel()

	primaryDone := make(chan struct{})
	allDone := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(n)
	for i, rawURL := range u.feeds {
		idx := i
		feedURL := rawURL
		go func() {
			defer wg.Done()
			if idx == 0 {
				defer close(primaryDone)
			}
			fctx := secondaryCtx
			if idx == 0 {
				fctx = ctx
			}
			start := time.Now()
			feed, err := u.fetchFeed(fctx, feedURL)
			results[idx] = feedFetchResult{
				feed: feed,
				err:  err,
				dur:  time.Since(start),
			}
		}()
	}
	go func() {
		wg.Wait()
		close(allDone)
	}()

	select {
	case <-allDone:
		return results
	case <-primaryDone:
	}

	if isUsableFeed(results[0].feed, results[0].err) {
		grace := u.resolvedSecondaryGrace()
		timer := time.NewTimer(grace)
		select {
		case <-allDone:
			timer.Stop()
		case <-timer.C:
			secondaryCancel()
			<-allDone
		case <-ctx.Done():
			timer.Stop()
			secondaryCancel()
			<-allDone
		}
		return results
	}

	<-allDone
	return results
}

type releaseCandidate struct {
	installer   releaseAsset
	checksum    releaseAsset
	signature   releaseAsset
	fromPrimary bool
}

type installerLaunchError struct {
	err error
}

func (e *installerLaunchError) Error() string {
	return fmt.Sprintf("启动安装程序失败：%v", e.err)
}

func (e *installerLaunchError) Unwrap() error { return e.err }

func (u *releaseUpdater) resolvedArch() string {
	if u.goarch != "" {
		return u.goarch
	}
	return runtime.GOARCH
}

func (u *releaseUpdater) extractWindowsCandidate(feed *releaseFeed, remoteVer semver, fromPrimary bool) (releaseCandidate, error) {
	wantInstaller := fmt.Sprintf("jvideo-setup-%s-%s.exe", remoteVer.String(), u.resolvedArch())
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
		return releaseCandidate{}, fmt.Errorf("发布清单缺少 %s", strings.Join(missing, "、"))
	}
	if err := u.validateURL(installerAsset.BrowserDownloadURL); err != nil {
		return releaseCandidate{}, err
	}
	if err := u.validateURL(checksumAsset.BrowserDownloadURL); err != nil {
		return releaseCandidate{}, err
	}
	if err := u.validateURL(signatureAsset.BrowserDownloadURL); err != nil {
		return releaseCandidate{}, err
	}
	return releaseCandidate{
		installer:   installerAsset,
		checksum:    checksumAsset,
		signature:   signatureAsset,
		fromPrimary: fromPrimary,
	}, nil
}

func (u *releaseUpdater) findDarwinDMGURL(feed *releaseFeed, remoteVer semver) (string, bool) {
	if u.goos != "darwin" {
		return "", false
	}
	wantDMG := fmt.Sprintf("jvideo-%s-%s.dmg", remoteVer.String(), u.resolvedArch())
	if dmgAsset, ok := findAsset(feed.Assets, wantDMG); ok && u.validateURL(dmgAsset.BrowserDownloadURL) == nil {
		return strings.TrimSpace(dmgAsset.BrowserDownloadURL), true
	}
	return "", false
}

// probePrimaryCandidate re-checks u.feeds[0] right before downloading so a
// release initially discovered from GitHub (e.g. during a mirror sync lag)
// automatically upgrades to the fast domestic mirror once it catches up.
func (u *releaseUpdater) probePrimaryCandidate(ctx context.Context, wantVer semver) (releaseCandidate, bool) {
	if len(u.feeds) < 2 {
		return releaseCandidate{}, false
	}
	feed, err := u.fetchFeedWithTimeout(ctx, u.feeds[0], u.resolvedMirrorRefreshTimeout())
	if !isUsableFeed(feed, err) {
		return releaseCandidate{}, false
	}
	remoteVer, ok := parseSemver(feed.TagName)
	if !ok || remoteVer.compare(wantVer) != 0 {
		return releaseCandidate{}, false
	}
	cand, err := u.extractWindowsCandidate(feed, remoteVer, true)
	if err != nil {
		return releaseCandidate{}, false
	}
	log.Printf("jvideo: update: refreshed primary mirror %s for v%s", updateHostForLog(u.feeds[0]), wantVer.String())
	return cand, true
}

func (u *releaseUpdater) probePrimaryDMG(ctx context.Context, wantVer semver) (string, bool) {
	if len(u.feeds) < 2 || u.goos != "darwin" {
		return "", false
	}
	feed, err := u.fetchFeedWithTimeout(ctx, u.feeds[0], u.resolvedMirrorRefreshTimeout())
	if !isUsableFeed(feed, err) {
		return "", false
	}
	remoteVer, ok := parseSemver(feed.TagName)
	if !ok || remoteVer.compare(wantVer) != 0 {
		return "", false
	}
	dmgURL, ok := u.findDarwinDMGURL(feed, remoteVer)
	if ok {
		log.Printf("jvideo: update: refreshed primary mirror DMG %s for v%s", updateHostForLog(dmgURL), wantVer.String())
	}
	return dmgURL, ok
}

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

	fetched := u.fetchFeeds(ctx)
	var lastErr, assetErr error
	var checked bool
	var best *release
	var bestVer semver
	var bestNotes, bestPageURL string
	var bestDirectAsset bool
	var bestCandidates []releaseCandidate
	for idx, feedURL := range u.feeds {
		res := fetched[idx]
		if res.err != nil {
			log.Printf("jvideo: update: feed %s failed in %dms: %v", updateHostForLog(feedURL), res.dur.Milliseconds(), res.err)
			lastErr = res.err
			continue
		}
		feed := res.feed
		if feed.Draft || feed.Prerelease {
			lastErr = errors.New("未找到正式版发布记录")
			continue
		}
		remoteVer, ok := parseSemver(feed.TagName)
		if !ok {
			lastErr = fmt.Errorf("无效发布版本号：%q", feed.TagName)
			continue
		}
		log.Printf("jvideo: update: feed %s -> v%s in %dms", updateHostForLog(feedURL), remoteVer.String(), res.dur.Milliseconds())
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
			if dmgURL, ok := u.findDarwinDMGURL(feed, remoteVer); ok {
				targetURL = dmgURL
				directAsset = true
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
			targetVer := remoteVer
			fromPrimary := idx == 0
			isDirect := directAsset
			best = &release{
				Version:  remoteVer.String(),
				Notes:    notes,
				openOnly: true,
				pageURL:  openTarget,
				install: func(installCtx context.Context, _ func(int64, int64)) error {
					finalURL := openTarget
					if u.goos == "darwin" && (!fromPrimary || !isDirect) {
						if refreshed, ok := u.probePrimaryDMG(installCtx, targetVer); ok {
							finalURL = refreshed
						}
					}
					return openFn(finalURL)
				},
			}
			bestVer = remoteVer
			bestDirectAsset = directAsset
			bestCandidates = nil
			continue
		}

		cand, err := u.extractWindowsCandidate(feed, remoteVer, idx == 0)
		if err != nil {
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
		bestCandidates = append(bestCandidates, cand)
	}
	if len(bestCandidates) > 0 {
		candidates := append([]releaseCandidate(nil), bestCandidates...)
		targetVer := bestVer
		best = &release{
			Version: bestVer.String(),
			Notes:   bestNotes,
			pageURL: bestPageURL,
			install: func(ctx context.Context, progress func(done, total int64)) error {
				return u.downloadAndInstallCandidates(ctx, targetVer, candidates, progress, nil)
			},
			installEx: func(ctx context.Context, progress func(done, total int64), onSource func(source string)) error {
				return u.downloadAndInstallCandidates(ctx, targetVer, candidates, progress, onSource)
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

func (u *releaseUpdater) downloadAndInstallCandidates(
	ctx context.Context,
	targetVer semver,
	candidates []releaseCandidate,
	progress func(done, total int64),
	onSource func(source string),
) error {
	ordered := append([]releaseCandidate(nil), candidates...)
	if len(ordered) > 0 && !ordered[0].fromPrimary {
		if refreshed, ok := u.probePrimaryCandidate(ctx, targetVer); ok {
			ordered = append([]releaseCandidate{refreshed}, ordered...)
		}
	}

	var lastErr error
	for idx, cand := range ordered {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		srcLabel := updateSourceLabel(cand.installer.BrowserDownloadURL)
		if onSource != nil {
			onSource(srcLabel)
		}
		log.Printf("jvideo: update: downloading %s from %s (attempt %d/%d)",
			cand.installer.Name, updateHostForLog(cand.installer.BrowserDownloadURL), idx+1, len(ordered))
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
		log.Printf("jvideo: update: source %s failed: %v", updateHostForLog(cand.installer.BrowserDownloadURL), err)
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

var errRangeUnsupported = errors.New("range download unsupported")

type byteChunk struct {
	start int64
	end   int64 // inclusive
}

func splitByteRanges(total int64, workers int) []byteChunk {
	if total <= 0 || workers <= 1 {
		return nil
	}
	if int64(workers) > total {
		workers = int(total)
	}
	chunks := make([]byteChunk, 0, workers)
	base := total / int64(workers)
	rem := total % int64(workers)
	var offset int64
	for i := 0; i < workers; i++ {
		sz := base
		if int64(i) < rem {
			sz++
		}
		chunks = append(chunks, byteChunk{start: offset, end: offset + sz - 1})
		offset += sz
	}
	return chunks
}

func parseContentRange(header string) (start, end, total int64, ok bool) {
	raw := strings.TrimSpace(header)
	if len(raw) < len("bytes ") || !strings.EqualFold(raw[:6], "bytes ") {
		return 0, 0, 0, false
	}
	rest := strings.TrimSpace(raw[6:])
	rangePart, totalPart, found := strings.Cut(rest, "/")
	if !found || totalPart == "" || totalPart == "*" {
		return 0, 0, 0, false
	}
	startStr, endStr, found := strings.Cut(rangePart, "-")
	if !found || startStr == "" || endStr == "" {
		return 0, 0, 0, false
	}
	s, err1 := strconv.ParseInt(startStr, 10, 64)
	e, err2 := strconv.ParseInt(endStr, 10, 64)
	t, err3 := strconv.ParseInt(totalPart, 10, 64)
	if err1 != nil || err2 != nil || err3 != nil || s < 0 || e < s || t <= e {
		return 0, 0, 0, false
	}
	return s, e, t, true
}

func startStallWatchdog(dlCtx context.Context, dlCancel context.CancelFunc, stallTimeout time.Duration) (lastProgress *atomic.Int64, stalled *atomic.Bool, stop func()) {
	lastProgress = &atomic.Int64{}
	lastProgress.Store(time.Now().UnixNano())
	stalled = &atomic.Bool{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		timer := time.NewTimer(stallTimeout)
		defer timer.Stop()
		for {
			select {
			case <-dlCtx.Done():
				return
			case <-timer.C:
				elapsed := time.Since(time.Unix(0, lastProgress.Load()))
				if elapsed >= stallTimeout {
					stalled.Store(true)
					dlCancel()
					return
				}
				timer.Reset(stallTimeout - elapsed)
			}
		}
	}()
	stop = func() {
		dlCancel()
		<-done
	}
	return lastProgress, stalled, stop
}

func hashFileSHA256(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, fmt.Errorf("校验安装包失败：%w", err)
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.CopyBuffer(h, f, make([]byte, 128*1024))
	if err != nil {
		return "", 0, fmt.Errorf("校验安装包失败：%w", err)
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func (u *releaseUpdater) consumeSingleStream(
	resp *http.Response,
	expectedSize int64,
	dstPath string,
	stallTimeout time.Duration,
	lastProgress *atomic.Int64,
	stalled *atomic.Bool,
	progress func(done, total int64),
) (int64, string, error) {
	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}
	if total > maxInstallerBytes {
		return 0, "", errors.New("安装包体积超出限制")
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		return 0, "", fmt.Errorf("创建安装包临时文件失败：%w", err)
	}

	hasher := sha256.New()
	var written int64
	buf := make([]byte, 128*1024)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			lastProgress.Store(time.Now().UnixNano())
			written += int64(n)
			if written > maxInstallerBytes {
				_ = f.Close()
				return 0, "", errors.New("安装包体积超出限制")
			}
			if _, werr := f.Write(buf[:n]); werr != nil {
				_ = f.Close()
				return 0, "", fmt.Errorf("写入安装包失败：%w", werr)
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
				return 0, "", fmt.Errorf("下载安装包超时（%s 未收到新数据）", stallTimeout)
			}
			return 0, "", fmt.Errorf("下载安装包中断：%w", rerr)
		}
	}
	if err := f.Close(); err != nil {
		return 0, "", fmt.Errorf("保存安装包失败：%w", err)
	}
	return written, hex.EncodeToString(hasher.Sum(nil)), nil
}

func (u *releaseUpdater) downloadSingleStream(
	ctx context.Context,
	installerAsset releaseAsset,
	dstPath string,
	stallTimeout time.Duration,
	progress func(done, total int64),
) (int64, string, error) {
	dlCtx, dlCancel := context.WithCancel(ctx)
	lastProgress, stalled, stopWatch := startStallWatchdog(dlCtx, dlCancel, stallTimeout)
	defer stopWatch()

	req, err := u.newRequest(dlCtx, installerAsset.BrowserDownloadURL, "application/octet-stream, */*")
	if err != nil {
		return 0, "", err
	}
	resp, err := u.client().Do(req)
	if err != nil {
		if stalled.Load() {
			return 0, "", fmt.Errorf("下载安装包超时（%s 未收到新数据）", stallTimeout)
		}
		return 0, "", fmt.Errorf("下载安装包失败：%w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, "", fmt.Errorf("下载安装包失败：HTTP %d", resp.StatusCode)
	}
	lastProgress.Store(time.Now().UnixNano())
	return u.consumeSingleStream(resp, installerAsset.Size, dstPath, stallTimeout, lastProgress, stalled, progress)
}

func (u *releaseUpdater) downloadRangeParallel(
	ctx context.Context,
	installerAsset releaseAsset,
	dstPath string,
	stallTimeout time.Duration,
	workers int,
	progress func(done, total int64),
) (int64, string, bool, error) {
	total := installerAsset.Size
	chunks := splitByteRanges(total, workers)
	if len(chunks) < 2 {
		return 0, "", false, errRangeUnsupported
	}

	dlCtx, dlCancel := context.WithCancel(ctx)
	lastProgress, stalled, stopWatch := startStallWatchdog(dlCtx, dlCancel, stallTimeout)
	defer stopWatch()

	req0, err := u.newRequest(dlCtx, installerAsset.BrowserDownloadURL, "application/octet-stream, */*")
	if err != nil {
		return 0, "", false, err
	}
	req0.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", chunks[0].start, chunks[0].end))
	resp0, err := u.client().Do(req0)
	if err != nil {
		if stalled.Load() {
			return 0, "", false, fmt.Errorf("下载安装包超时（%s 未收到新数据）", stallTimeout)
		}
		return 0, "", false, fmt.Errorf("下载安装包失败：%w", err)
	}
	if resp0.StatusCode == http.StatusOK {
		// Server ignored Range: stream this response directly without wasting a request.
		defer resp0.Body.Close()
		lastProgress.Store(time.Now().UnixNano())
		written, sum, serr := u.consumeSingleStream(resp0, total, dstPath, stallTimeout, lastProgress, stalled, progress)
		return written, sum, false, serr
	}
	if resp0.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		_ = resp0.Body.Close()
		return 0, "", false, errRangeUnsupported
	}
	if resp0.StatusCode != http.StatusPartialContent {
		_ = resp0.Body.Close()
		return 0, "", false, fmt.Errorf("下载安装包失败：HTTP %d", resp0.StatusCode)
	}

	crStart, crEnd, crTotal, ok := parseContentRange(resp0.Header.Get("Content-Range"))
	if !ok || crStart != chunks[0].start || crEnd != chunks[0].end || crTotal != total {
		_ = resp0.Body.Close()
		return 0, "", false, errRangeUnsupported
	}

	etag := strings.TrimSpace(resp0.Header.Get("ETag"))
	resolvedURL := installerAsset.BrowserDownloadURL
	if resp0.Request != nil && resp0.Request.URL != nil {
		if candURL := resp0.Request.URL.String(); u.validateURL(candURL) == nil {
			resolvedURL = candURL
		}
	}

	f, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o700)
	if err != nil {
		_ = resp0.Body.Close()
		return 0, "", false, fmt.Errorf("创建安装包临时文件失败：%w", err)
	}
	if err := f.Truncate(total); err != nil {
		_ = resp0.Body.Close()
		_ = f.Close()
		return 0, "", false, fmt.Errorf("预分配安装包临时文件失败：%w", err)
	}

	lastProgress.Store(time.Now().UnixNano())

	var (
		totalDone    atomic.Int64
		progressMu   sync.Mutex
		lastReported int64
		errMu        sync.Mutex
		firstErr     error
	)
	recordErr := func(e error) {
		if e == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = e
		}
		errMu.Unlock()
		dlCancel()
	}
	report := func(n int64) {
		done := totalDone.Add(n)
		if progress == nil || total <= 0 {
			return
		}
		reported := done
		if reported >= total {
			reported = total - 1
		}
		if reported <= 0 {
			return
		}
		progressMu.Lock()
		if reported > lastReported {
			lastReported = reported
			progress(reported, total)
		}
		progressMu.Unlock()
	}

	readChunkBody := func(body io.Reader, offset *int64, end int64, buf []byte) error {
		for *offset <= end {
			remain := end - *offset + 1
			readBuf := buf
			if int64(len(readBuf)) > remain {
				readBuf = buf[:remain]
			}
			n, rerr := body.Read(readBuf)
			if n > 0 {
				lastProgress.Store(time.Now().UnixNano())
				if _, werr := f.WriteAt(readBuf[:n], *offset); werr != nil {
					return fmt.Errorf("写入安装包失败：%w", werr)
				}
				*offset += int64(n)
				report(int64(n))
			}
			if errors.Is(rerr, io.EOF) {
				if *offset <= end {
					return io.ErrUnexpectedEOF
				}
				return nil
			}
			if rerr != nil {
				return rerr
			}
		}
		return nil
	}

	downloadChunk := func(idx int, ch byteChunk, initialResp *http.Response) error {
		buf := make([]byte, 128*1024)
		offset := ch.start
		if initialResp != nil {
			err := readChunkBody(initialResp.Body, &offset, ch.end, buf)
			_ = initialResp.Body.Close()
			if err == nil {
				return nil
			}
			if dlCtx.Err() != nil {
				return err
			}
		}

		for attempt := 0; attempt <= maxRangeChunkRetries && offset <= ch.end; attempt++ {
			if dlCtx.Err() != nil {
				return dlCtx.Err()
			}
			targetURL := resolvedURL
			if attempt > 0 {
				targetURL = installerAsset.BrowserDownloadURL
			}
			req, rerr := u.newRequest(dlCtx, targetURL, "application/octet-stream, */*")
			if rerr != nil {
				return rerr
			}
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", offset, ch.end))
			resp, derr := u.client().Do(req)
			if derr != nil {
				if attempt == maxRangeChunkRetries || dlCtx.Err() != nil {
					return fmt.Errorf("下载安装包分片 %d 失败：%w", idx+1, derr)
				}
				continue
			}
			if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
				_ = resp.Body.Close()
				return errRangeUnsupported
			}
			if resp.StatusCode != http.StatusPartialContent {
				_ = resp.Body.Close()
				return fmt.Errorf("下载安装包失败：HTTP %d", resp.StatusCode)
			}
			s, e, t, ok := parseContentRange(resp.Header.Get("Content-Range"))
			if !ok || s != offset || e != ch.end || t != total {
				_ = resp.Body.Close()
				return errRangeUnsupported
			}
			if respETag := strings.TrimSpace(resp.Header.Get("ETag")); etag != "" && respETag != "" && respETag != etag {
				_ = resp.Body.Close()
				return errors.New("安装包文件在下载期间发生变化，请重试")
			}

			rerr = readChunkBody(resp.Body, &offset, ch.end, buf)
			_ = resp.Body.Close()
			if rerr == nil {
				return nil
			}
			if attempt == maxRangeChunkRetries || dlCtx.Err() != nil {
				return fmt.Errorf("下载安装包中断：%w", rerr)
			}
		}
		if offset <= ch.end {
			return io.ErrUnexpectedEOF
		}
		return nil
	}

	var wg sync.WaitGroup
	wg.Add(len(chunks))
	for i, ch := range chunks {
		idx := i
		chunk := ch
		var initResp *http.Response
		if idx == 0 {
			initResp = resp0
		}
		go func() {
			defer wg.Done()
			if err := downloadChunk(idx, chunk, initResp); err != nil {
				recordErr(err)
			}
		}()
	}
	wg.Wait()
	stopWatch()
	closeErr := f.Close()

	if firstErr != nil {
		if stalled.Load() {
			return 0, "", false, fmt.Errorf("下载安装包超时（%s 未收到新数据）", stallTimeout)
		}
		if ctx.Err() != nil {
			return 0, "", false, ctx.Err()
		}
		return 0, "", false, firstErr
	}
	if closeErr != nil {
		return 0, "", false, fmt.Errorf("保存安装包失败：%w", closeErr)
	}

	actualSum, fileSize, err := hashFileSHA256(dstPath)
	if err != nil {
		return 0, "", false, err
	}
	return fileSize, actualSum, true, nil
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
	workers := u.resolvedDownloadWorkers()
	minRange := u.resolvedMinRangeBytes()
	startAt := time.Now()
	var (
		written   int64
		actualSum string
		usedRange bool
	)
	if workers > 1 && installerAsset.Size >= minRange && installerAsset.Size <= maxInstallerBytes {
		written, actualSum, usedRange, err = u.downloadRangeParallel(ctx, installerAsset, dstPath, stallTimeout, workers, progress)
		if errors.Is(err, errRangeUnsupported) {
			usedRange = false
			written, actualSum, err = u.downloadSingleStream(ctx, installerAsset, dstPath, stallTimeout, progress)
		}
	} else {
		written, actualSum, err = u.downloadSingleStream(ctx, installerAsset, dstPath, stallTimeout, progress)
	}
	if err != nil {
		return err
	}
	if written == 0 {
		return errors.New("下载的安装包为空")
	}
	if installerAsset.Size > 0 && written != installerAsset.Size {
		return fmt.Errorf("安装包大小不匹配（实际 %d 字节，预期 %d 字节）", written, installerAsset.Size)
	}
	if actualSum != expectedSum {
		return errors.New("安装包 SHA-256 校验失败，已取消安装")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	elapsed := time.Since(startAt)
	if elapsed > 0 {
		mbps := float64(written) / (1 << 20) / elapsed.Seconds()
		mode := "single"
		if usedRange {
			mode = fmt.Sprintf("range×%d", workers)
		}
		log.Printf("jvideo: update: verified %s (%d bytes, %s) from %s in %s (%.2f MB/s)",
			installerAsset.Name, written, mode, updateHostForLog(installerAsset.BrowserDownloadURL),
			elapsed.Round(time.Millisecond), mbps)
	}

	if progress != nil {
		done := installerAsset.Size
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
