package app

import (
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
	"douyin/internal/portabledata"
)

const (
	portableFlagFileName = portabledata.FlagName
	portableDataDirName  = portabledata.DataDirName
)

type portablePaths struct {
	active     bool
	anchorDir  string
	flagPath   string
	dataDir    string
	configRoot string
	cacheRoot  string
	webviewDir string
}

var (
	portableState          atomic.Pointer[portablePaths]
	portableExecutablePath = os.Executable
	portableGOOS           = runtime.GOOS
	portableSetMygoPath    = func(name mygo.PathName, path string) {
		mygo.App.SetPath(name, path)
	}
)

// portableAnchorDir resolves the directory next to the executable (or next to
// the .app bundle on macOS) where portable.flag and data/ live (#479).
func portableAnchorDir(exePath string) string {
	if exePath == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exePath); err == nil && resolved != "" {
		exePath = resolved
	}
	dir := filepath.Clean(filepath.Dir(exePath))
	// On macOS, an app bundle runs from <parent>/Jvideo.app/Contents/MacOS/Jvideo.
	// Place portable.flag & data beside Jvideo.app rather than inside the signed bundle.
	norm := strings.ReplaceAll(dir, `\`, "/")
	if strings.HasSuffix(norm, ".app/Contents/MacOS") {
		appBundle := filepath.Dir(filepath.Dir(dir))
		return filepath.Clean(filepath.Dir(appBundle))
	}
	return dir
}

// isReadOnlyInstallDir reports whether dir is a system-managed read-only
// installation directory where portable data must not be created (#479).
func isReadOnlyInstallDir(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return true
	}
	norm := strings.ToLower(strings.TrimRight(strings.ReplaceAll(filepath.Clean(dir), `\`, "/"), "/"))
	if norm == "" || norm == "/" {
		return true
	}
	prefixes := []string{
		"/applications",
		"/system",
		"/usr",
		"/library",
		"c:/program files",
		"c:/program files (x86)",
		"c:/windows",
	}
	for _, envKey := range []string{"ProgramFiles", "ProgramFiles(x86)", "SystemRoot"} {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			p := strings.ToLower(strings.TrimRight(strings.ReplaceAll(filepath.Clean(v), `\`, "/"), "/"))
			if p != "" {
				prefixes = append(prefixes, p)
			}
		}
	}
	for _, p := range prefixes {
		if norm == p || strings.HasPrefix(norm, p+"/") {
			return true
		}
	}
	return false
}

func portableDirWritable(dir string) bool {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	f, err := os.CreateTemp(dir, ".jvideo-portable-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// initPortablePaths runs at the very start of app.Run() before any config,
// cache, logger, or WebView initialization (#479). When portable.flag exists
// beside the executable in a writable non-system directory, all app config,
// cache, mygo paths, and Windows WebView2 data are redirected into <dir>/data.
//
// Unlike upstream, Jvideo leaves AppData / LocalAppData (and XDG) alone: the
// WebView2 Runtime installed per user and the external players (PotPlayer,
// mpv) are looked up under LocalAppData, and child processes would inherit
// the change. Its own paths go through portableConfigRoot / appUserCacheDir
// instead, and on Windows only WebView2's own WEBVIEW2_USER_DATA_FOLDER,
// which mygo reads for the browser profile, points into data/.
func initPortablePaths() portablePaths {
	exe, err := portableExecutablePath()
	if err != nil || strings.TrimSpace(exe) == "" {
		st := portablePaths{}
		portableState.Store(&st)
		return st
	}
	anchor := portableAnchorDir(exe)
	st := portablePaths{
		anchorDir: anchor,
		flagPath:  filepath.Join(anchor, portableFlagFileName),
		dataDir:   filepath.Join(anchor, portableDataDirName),
	}
	if isReadOnlyInstallDir(anchor) || !onDiskFile(st.flagPath) {
		portableState.Store(&st)
		return st
	}
	if !portableDirWritable(st.dataDir) {
		log.Printf("portable: %s is not writable; falling back to default paths", st.dataDir)
		portableState.Store(&st)
		return st
	}

	// Jvideo keeps all of it in the two folders it alone names
	// (portabledata.OwnedDirs), laid out as the per-user defaults are, so
	// the uninstaller can remove them without touching the rest of data/.
	st.active = true
	st.configRoot = portabledata.ConfigRoot(anchor)
	st.cacheRoot = portabledata.CacheRoot(anchor)
	appConfig := filepath.Join(st.configRoot, portabledata.AppDirName)
	appCache := filepath.Join(st.cacheRoot, portabledata.AppDirName)
	logsDir := filepath.Join(appConfig, "logs")
	st.webviewDir = filepath.Join(appCache, "WebView2")

	for _, d := range []string{appConfig, appCache, logsDir} {
		_ = os.MkdirAll(d, 0o755)
	}

	portableSetMygoPath(mygo.PathUserData, appConfig)
	portableSetMygoPath(mygo.PathCache, appCache)
	portableSetMygoPath(mygo.PathLogs, logsDir)

	if portableGOOS == "windows" && strings.TrimSpace(os.Getenv("WEBVIEW2_USER_DATA_FOLDER")) == "" {
		_ = os.Setenv("WEBVIEW2_USER_DATA_FOLDER", st.webviewDir)
	}

	portableState.Store(&st)
	return st
}

func currentPortablePaths() portablePaths {
	if p := portableState.Load(); p != nil {
		return *p
	}
	exe, err := portableExecutablePath()
	if err != nil || strings.TrimSpace(exe) == "" {
		return portablePaths{}
	}
	anchor := portableAnchorDir(exe)
	return portablePaths{
		anchorDir: anchor,
		flagPath:  filepath.Join(anchor, portableFlagFileName),
		dataDir:   filepath.Join(anchor, portableDataDirName),
	}
}

func portableConfigRoot() string {
	if p := portableState.Load(); p != nil && p.active {
		return p.configRoot
	}
	return ""
}

func portableCacheRoot() string {
	if p := portableState.Load(); p != nil && p.active {
		return p.cacheRoot
	}
	return ""
}

func appUserCacheDir() (string, error) {
	if dir := portableCacheRoot(); dir != "" {
		return dir, nil
	}
	return os.UserCacheDir()
}

// newDouyinClientAt is Run's Douyin client constructor: dy.New, or with
// 便携数据模式 the same client keeping its cookies under configRoot (#479).
func newDouyinClientAt(configRoot string) func() (*dy.Client, error) {
	if configRoot == "" {
		return dy.New
	}
	return func() (*dy.Client, error) {
		tr := &http.Transport{}
		if dt, ok := http.DefaultTransport.(*http.Transport); ok && dt != nil {
			tr = dt.Clone()
		}
		tr.MaxIdleConns = 32 // as dy.New's
		tr.MaxIdleConnsPerHost = 16
		return dy.NewAt(filepath.Join(configRoot, "Jvideo"), tr)
	}
}

func setPortableModeFlag(enable bool) (string, error) {
	st := currentPortablePaths()
	if st.anchorDir == "" || isReadOnlyInstallDir(st.anchorDir) || !portableDirWritable(st.anchorDir) {
		return "程序位于只读目录，请先将 Jvideo 移至可写文件夹后再开启便携模式", os.ErrPermission
	}
	if enable {
		if err := os.MkdirAll(st.dataDir, 0o755); err != nil {
			return "无法创建便携数据目录：" + err.Error(), err
		}
		if err := os.WriteFile(st.flagPath, []byte("portable=1\n"), 0o644); err != nil {
			return "无法写入便携模式标记：" + err.Error(), err
		}
		return "已开启便携数据模式，重启 Jvideo 后生效", nil
	}
	if err := os.Remove(st.flagPath); err != nil && !os.IsNotExist(err) {
		return "无法关闭便携模式：" + err.Error(), err
	}
	return "已关闭便携数据模式，重启 Jvideo 后恢复默认数据目录", nil
}

// portableModeRow renders the 便携数据模式 row in 设置 (#479).
func (a *app) portableModeRow(c *ui.Context, row func(string, string, func())) {
	st := currentPortablePaths()
	enabled := st.flagPath != "" && onDiskFile(st.flagPath)
	sub := "开启后在程序旁的 data 文件夹存放配置与缓存，重启生效；系统钥匙串中的登录凭据不随之移动"
	if st.active {
		sub = "当前数据目录：" + st.dataDir + "（重启生效）"
	} else if enabled && st.dataDir != "" {
		sub = "已开启，重启后将使用：" + st.dataDir
	}
	row("便携数据模式", sub, func() {
		on := enabled
		if ui.Switch(c.Key("portableMode"), &on).Label(tl("便携数据模式开关")).Changed() {
			msg, _ := setPortableModeFlag(on)
			if msg != "" {
				a.toast = msg
			}
		}
	})
}
