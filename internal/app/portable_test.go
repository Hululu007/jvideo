package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"douyin/internal/portabledata"
)

func TestPortablePathsBootstrapAndRedirects(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("WEBVIEW2_USER_DATA_FOLDER", "")

	exeDir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(exeDir); err == nil {
		exeDir = resolved
	}
	fakeExe := filepath.Join(exeDir, "Jvideo")
	if err := os.WriteFile(fakeExe, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	flagPath := filepath.Join(exeDir, portableFlagFileName)
	if err := os.WriteFile(flagPath, []byte("portable=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, k := range []string{"AppData", "LocalAppData", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		t.Setenv(k, "/env/"+k) // restored after; must come through unchanged
	}

	origExe := portableExecutablePath
	origSetPath := portableSetMygoPath
	origState := portableState.Load()
	origGOOS := portableGOOS
	t.Cleanup(func() {
		portableExecutablePath = origExe
		portableSetMygoPath = origSetPath
		portableState.Store(origState)
		portableGOOS = origGOOS
	})
	portableGOOS = "windows"

	portableExecutablePath = func() (string, error) { return fakeExe, nil }
	setPaths := map[mygo.PathName]string{}
	portableSetMygoPath = func(name mygo.PathName, path string) {
		setPaths[name] = path
	}

	st := initPortablePaths()
	if !st.active {
		t.Fatalf("expected portable mode active, got %+v", st)
	}
	wantData := filepath.Join(exeDir, portableDataDirName)
	if st.dataDir != wantData {
		t.Fatalf("dataDir = %q, want %q", st.dataDir, wantData)
	}
	if got := settingsFile(); got != filepath.Join(wantData, "config", "Jvideo", "settings.json") {
		t.Fatalf("settingsFile() = %q", got)
	}
	if got, err := appUserCacheDir(); err != nil || got != filepath.Join(wantData, "cache") { // + Jvideo, as os.UserCacheDir
		t.Fatalf("appUserCacheDir() = %q, %v", got, err)
	}
	if setPaths[mygo.PathUserData] != filepath.Join(wantData, "config", "Jvideo") {
		t.Fatalf("PathUserData = %q", setPaths[mygo.PathUserData])
	}
	if setPaths[mygo.PathCache] != filepath.Join(wantData, "cache", "Jvideo") {
		t.Fatalf("PathCache = %q", setPaths[mygo.PathCache])
	}
	if setPaths[mygo.PathLogs] != filepath.Join(wantData, "config", "Jvideo", "logs") {
		t.Fatalf("PathLogs = %q", setPaths[mygo.PathLogs])
	}
	if got := os.Getenv("WEBVIEW2_USER_DATA_FOLDER"); got != filepath.Join(wantData, "cache", "Jvideo", "WebView2") {
		t.Fatalf("WEBVIEW2_USER_DATA_FOLDER = %q", got)
	}
	if got := logDir(); got != filepath.Join(wantData, "config", "Jvideo", "logs") {
		t.Fatalf("logDir() = %q", got)
	}
	// Everything stays inside the two folders the uninstaller removes.
	owned := portabledata.OwnedDirs(exeDir)
	for _, p := range []string{settingsFile(), setPaths[mygo.PathUserData], setPaths[mygo.PathCache], setPaths[mygo.PathLogs], os.Getenv("WEBVIEW2_USER_DATA_FOLDER")} {
		if !strings.HasPrefix(p, owned[0]+string(filepath.Separator)) && p != owned[0] && !strings.HasPrefix(p, owned[1]+string(filepath.Separator)) && p != owned[1] {
			t.Fatalf("%s is outside Jvideo's portable folders %v", p, owned)
		}
	}
	// Jvideo leaves the system's folders alone: the WebView2 Runtime and the
	// external players are found under LocalAppData, and children inherit it.
	for _, k := range []string{"AppData", "LocalAppData", "XDG_CONFIG_HOME", "XDG_CACHE_HOME"} {
		if got := os.Getenv(k); got != "/env/"+k {
			t.Fatalf("%s changed to %q", k, got)
		}
	}
}

func TestPortableOffKeepsDefaultPaths(t *testing.T) {
	exeDir := t.TempDir()
	fakeExe := filepath.Join(exeDir, "Jvideo")
	if err := os.WriteFile(fakeExe, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	origExe := portableExecutablePath
	origState := portableState.Load()
	t.Cleanup(func() {
		portableExecutablePath = origExe
		portableState.Store(origState)
	})
	portableExecutablePath = func() (string, error) { return fakeExe, nil }
	if st := initPortablePaths(); st.active {
		t.Fatalf("portable mode active without portable.flag: %+v", st)
	}
	if portableConfigRoot() != "" {
		t.Fatal("portableConfigRoot without portable.flag")
	}
	cfg, err := os.UserConfigDir()
	if err == nil && settingsFile() != filepath.Join(cfg, "Jvideo", "settings.json") {
		t.Fatalf("settingsFile() = %q", settingsFile())
	}
	cache, err := os.UserCacheDir()
	if got, gotErr := appUserCacheDir(); err == nil && (gotErr != nil || got != cache) {
		t.Fatalf("appUserCacheDir() = %q, %v", got, gotErr)
	}
	if _, err := os.Stat(filepath.Join(exeDir, portableDataDirName)); !os.IsNotExist(err) {
		t.Fatalf("data folder made without portable.flag: %v", err)
	}
}

func TestPortableMacAppBundleAnchorAndReadOnlyGuard(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	parent := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(parent); err == nil {
		parent = resolved
	}
	bundleExe := filepath.Join(parent, "Jvideo.app", "Contents", "MacOS", "Jvideo")
	if err := os.MkdirAll(filepath.Dir(bundleExe), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundleExe, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := portableAnchorDir(bundleExe); got != parent {
		t.Fatalf("portableAnchorDir(macOS bundle) = %q, want %q", got, parent)
	}

	for _, ro := range []string{
		"/Applications",
		"/Applications/Jvideo",
		"/usr/local/bin",
		`C:\Program Files\Jvideo`,
		`C:\Program Files (x86)\Jvideo`,
	} {
		if !portabledata.IsReadOnlyInstallDir(ro) {
			t.Fatalf("expected %q to be treated as read-only install dir", ro)
		}
	}

	origExe := portableExecutablePath
	origState := portableState.Load()
	t.Cleanup(func() {
		portableExecutablePath = origExe
		portableState.Store(origState)
	})
	portableExecutablePath = func() (string, error) {
		return "/Applications/Jvideo.app/Contents/MacOS/Jvideo", nil
	}
	if st := initPortablePaths(); st.active {
		t.Fatalf("portable mode must not activate under /Applications: %+v", st)
	}
	if msg, err := setPortableModeFlag(true); err == nil || !strings.Contains(msg, "只读目录") {
		t.Fatalf("expected read-only refusal, got msg=%q err=%v", msg, err)
	}
}

func TestPortableModeFlagToggle(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	exeDir := t.TempDir()
	if resolved, err := filepath.EvalSymlinks(exeDir); err == nil {
		exeDir = resolved
	}
	fakeExe := filepath.Join(exeDir, "Jvideo")
	if err := os.WriteFile(fakeExe, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	origExe := portableExecutablePath
	origState := portableState.Load()
	t.Cleanup(func() {
		portableExecutablePath = origExe
		portableState.Store(origState)
	})
	portableExecutablePath = func() (string, error) { return fakeExe, nil }
	portableState.Store(nil)

	msg, err := setPortableModeFlag(true)
	if err != nil {
		t.Fatalf("enable portable mode: %v (%s)", err, msg)
	}
	if !onDiskFile(filepath.Join(exeDir, portableFlagFileName)) {
		t.Fatal("expected portable.flag created")
	}
	msg, err = setPortableModeFlag(false)
	if err != nil {
		t.Fatalf("disable portable mode: %v (%s)", err, msg)
	}
	if onDiskFile(filepath.Join(exeDir, portableFlagFileName)) {
		t.Fatal("expected portable.flag removed")
	}
}
