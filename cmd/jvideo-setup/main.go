package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/installer"
	_ "douyin/locales"
)

// buildVersion is injected at link time by cmd/pack-installer.
var buildVersion = "0.2.0"

type cliArgs struct {
	silent    bool
	uninstall bool
	launch    bool
	dir       string
	modes     []string
}

func parseCLIArgs(exePath string, args []string) cliArgs {
	var out cliArgs
	norm := strings.ReplaceAll(exePath, `\`, "/")
	base := strings.ToLower(norm[strings.LastIndex(norm, "/")+1:])
	if strings.HasPrefix(base, "uninstall") {
		out.uninstall = true
	}
	for i := 0; i < len(args); i++ {
		a := strings.TrimSpace(args[i])
		lower := strings.ToLower(a)
		switch {
		case lower == "/s" || lower == "-s" || lower == "--silent":
			out.silent = true
		case lower == "--launch" || lower == "-launch" || lower == "/launch":
			out.launch = true
		case lower == "--uninstall" || lower == "/uninstall" || lower == "-uninstall":
			out.uninstall = true
		case strings.HasPrefix(lower, "/d="):
			// NSIS-style /D=<dir> takes the rest of the argument verbatim.
			out.dir = strings.Trim(strings.TrimSpace(a[3:]), `"`)
		case (lower == "--dir" || lower == "-dir") && i+1 < len(args):
			i++
			out.dir = strings.Trim(strings.TrimSpace(args[i]), `"`)
		case strings.HasPrefix(lower, "--dir="):
			out.dir = strings.Trim(strings.TrimSpace(a[6:]), `"`)
		case (lower == "--modes" || lower == "-modes") && i+1 < len(args):
			i++
			out.modes = installer.ParseFeatureList(strings.Trim(strings.TrimSpace(args[i]), `"`))
		case strings.HasPrefix(lower, "--modes="):
			out.modes = installer.ParseFeatureList(strings.Trim(strings.TrimSpace(a[8:]), `"`))
		case strings.HasPrefix(lower, "/modes="):
			out.modes = installer.ParseFeatureList(strings.Trim(strings.TrimSpace(a[7:]), `"`))
		}
	}
	return out
}

func main() {
	exePath, _ := os.Executable()
	cli := parseCLIArgs(exePath, os.Args[1:])
	if cli.uninstall && cli.dir == "" && strings.EqualFold(filepath.Base(exePath), installer.UninstallExeName) {
		cli.dir = filepath.Dir(exePath)
	}
	plat := installer.DefaultPlatform()

	var bundle *installer.Bundle
	if !cli.uninstall && exePath != "" {
		if b, err := installer.OpenBundle(exePath); err == nil {
			bundle = b
		}
	}

	if cli.silent {
		if err := runSilent(cli, bundle, plat); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	app := newSetupApp(cli, bundle, plat)
	mygo.App.WhenReady(func() {
		app.dark = mygo.Theme.IsDark()
		title := "Jvideo 安装程序"
		if app.uninstallMode {
			title = "Jvideo 卸载程序"
		}
		pal := paletteFor(app.dark)
		app.win = mygo.NewWindow(mygo.WindowOptions{
			Title:             title,
			Width:             winWidth,
			Height:            winHeight,
			DisableResize:     true,
			DisableMaximize:   true,
			DisableFullScreen: true,
			TitleBarStyle:     mygo.TitleBarHidden,
			HideWindowButtons: true,
			TitleBarHeight:    44,
			BackgroundColor:   pal.bgHex,
			Content:           ui.View(app.view),
		})
		app.win.OnClose(func(e *mygo.CloseEvent) {
			if app.isBusy() {
				e.PreventDefault()
			}
		})
	})
	mygo.App.Run()
}

var (
	notifySilentErrorFn = notifySilentError
	silentErrorLogDirFn = defaultSilentErrorLogDir
)

func defaultSilentErrorLogDir() string {
	if base, err := os.UserCacheDir(); err == nil && strings.TrimSpace(base) != "" {
		return filepath.Join(base, "Jvideo")
	}
	return os.TempDir()
}

func writeSilentErrorLog(action string, err error) string {
	dir := ""
	if silentErrorLogDirFn != nil {
		dir = silentErrorLogDirFn()
	}
	if strings.TrimSpace(dir) == "" {
		return ""
	}
	if mkErr := os.MkdirAll(dir, 0o755); mkErr != nil {
		return ""
	}
	logPath := filepath.Join(dir, "setup-error.log")
	line := fmt.Sprintf("[%s] %s failed: %v\n", time.Now().Format(time.RFC3339), action, err)
	f, openErr := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if openErr != nil {
		return ""
	}
	_, _ = f.WriteString(line)
	_ = f.Close()
	return logPath
}

func runSilent(cli cliArgs, bundle *installer.Bundle, plat installer.Platform) error {
	ctx := context.Background()
	if cli.uninstall {
		dir := cli.dir
		if dir == "" {
			if ex := plat.ExistingInstall(); ex.Found {
				dir = ex.InstallDir
			}
		}
		err := installer.Uninstall(ctx, plat, installer.UninstallOptions{
			InstallDir:        dir,
			ForceCloseRunning: true,
		}, nil)
		if err != nil {
			logPath := writeSilentErrorLog("silent-uninstall", err)
			msg := fmt.Sprintf("静默卸载失败：%v", err)
			if logPath != "" {
				msg += "\n\n错误日志：" + logPath
			}
			if notifySilentErrorFn != nil {
				notifySilentErrorFn("Jvideo 卸载失败", msg)
			}
		}
		return err
	}
	existing := plat.ExistingInstall()
	dir := cli.dir
	if dir == "" {
		if existing.Found && existing.InstallDir != "" {
			dir = existing.InstallDir
		} else {
			dir = plat.DefaultInstallDir()
		}
	}
	exeName := installer.ExeName
	if bundle != nil && bundle.Meta.ExeName != "" {
		exeName = bundle.Meta.ExeName
	}
	// Silent in-place upgrades already have Jvideo installed; skip blocking
	// background downloads of WebView2/HEVC so the new version relaunches fast.
	skipResources := existing.Found
	if !skipResources && dir != "" {
		if info, statErr := os.Stat(filepath.Join(dir, exeName)); statErr == nil && !info.IsDir() {
			skipResources = true
		}
	}
	installedDir, err := installer.Install(ctx, bundle, plat, installer.InstallOptions{
		InstallDir:        dir,
		DesktopShortcut:   false,
		StartMenuShortcut: true,
		LaunchAfter:       cli.launch,
		ForceCloseRunning: true,
		EnabledModes:      cli.modes,
		SkipResources:     skipResources,
	}, nil)
	if err != nil {
		logPath := writeSilentErrorLog("silent-install", err)
		targetDir := installedDir
		if targetDir == "" {
			targetDir = dir
		}
		relaunched := false
		if cli.launch && targetDir != "" {
			existingExe := filepath.Join(targetDir, exeName)
			if info, statErr := os.Stat(existingExe); statErr == nil && !info.IsDir() {
				if launchErr := plat.LaunchApp(existingExe); launchErr == nil {
					relaunched = true
				}
			}
		}
		msg := fmt.Sprintf("静默更新失败：%v", err)
		if relaunched {
			msg += "\n\n已保留并重新启动原有版本。"
		}
		if logPath != "" {
			msg += "\n错误日志：" + logPath
		}
		if notifySilentErrorFn != nil {
			notifySilentErrorFn("Jvideo 更新失败", msg)
		}
		return err
	}
	if cli.launch {
		return plat.LaunchApp(filepath.Join(installedDir, exeName))
	}
	return nil
}

type setupScreen int

const (
	screenInstallReady setupScreen = iota
	screenConfirmClose
	screenInstalling
	screenInstallDone
	screenUninstallReady
	screenUninstalling
	screenUninstallDone
	screenError
)

type setupApp struct {
	mu sync.Mutex

	win    *mygo.Window
	plat   installer.Platform
	bundle *installer.Bundle

	uninstallMode bool
	version       string
	existing      installer.ExistingInstall
	dark          bool
	themePicked   bool
	winBg         string

	screen            setupScreen
	customOpen        bool
	installDir        string
	finalInstallDir   string
	lastProbedDir     string
	freeBytes         uint64
	freeBytesOK       bool
	desktopShortcut   bool
	startMenuShortcut bool
	launchAfter       bool
	removeUserData    bool
	enabledFeatures   map[string]bool
	featureHint       string
	settingsPath      string
	featuresExplicit  bool
	resourceInstalled map[string]bool
	resourceOutcomes  []installer.ResourceInstallOutcome
	retryingResources bool

	progress  installer.Progress
	errMsg    string
	runningOp func()

	dirInput        ui.Handle
	lastScreen      setupScreen
	screenSeen      bool
	screenEnteredAt time.Time
	postFn          func(func()) // test hook; defaults to mygo.RunOnMain
	browseFn        func() (string, bool)
	quitFn          func()
}

func newSetupApp(cli cliArgs, bundle *installer.Bundle, plat installer.Platform) *setupApp {
	ex := plat.ExistingInstall()
	ver := buildVersion
	if bundle != nil && bundle.Meta.Version != "" {
		ver = bundle.Meta.Version
	}
	dir := cli.dir
	if dir == "" {
		if ex.Found && ex.InstallDir != "" {
			dir = ex.InstallDir
		} else {
			dir = plat.DefaultInstallDir()
		}
	}
	s := &setupApp{
		plat:              plat,
		bundle:            bundle,
		uninstallMode:     cli.uninstall,
		version:           ver,
		existing:          ex,
		installDir:        dir,
		desktopShortcut:   true,
		startMenuShortcut: true,
		launchAfter:       true,
		featuresExplicit:  len(cli.modes) > 0,
		settingsPath:      installer.UserSettingsPath(),
		resourceInstalled: installer.CheckResources(plat, installer.AllFeatureIDs()),
		screen:            screenInstallReady,
	}
	s.setFeatures(cli.modes)
	if cli.uninstall {
		s.screen = screenUninstallReady
	}
	s.refreshDiskSpace()
	return s
}

func (s *setupApp) post(fn func()) {
	if s.postFn != nil {
		s.postFn(fn)
		return
	}
	if s.win != nil {
		mygo.RunOnMain(func() {
			fn()
			if s.win != nil {
				s.win.Invalidate()
			}
		})
		return
	}
	fn()
}

func (s *setupApp) isBusy() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.screen == screenInstalling || s.screen == screenUninstalling
}

func (s *setupApp) setFeatures(modes []string) {
	if len(modes) == 0 {
		modes = installer.AllFeatureIDs()
	}
	s.enabledFeatures = make(map[string]bool, len(modes))
	for _, id := range modes {
		s.enabledFeatures[id] = true
	}
}

func (s *setupApp) refreshDiskSpace() {
	dir := strings.TrimSpace(s.installDir)
	if dir == "" || dir == s.lastProbedDir {
		return
	}
	s.lastProbedDir = dir
	// Follow directory changes until the user explicitly chooses modules.
	if !s.uninstallMode && !s.featuresExplicit {
		target := installer.ResolveInstallDir(dir, s.existing.InstallDir)
		path := installer.SettingsPathForInstall(target, s.settingsPath)
		var saved []string
		if s.existing.Found || path != s.settingsPath {
			saved, _ = installer.ReadEnabledModes(path)
		}
		s.setFeatures(saved)
	}
	free, err := s.plat.FreeDiskSpace(dir)
	if err == nil {
		s.freeBytes = free
		s.freeBytesOK = true
	} else {
		s.freeBytesOK = false
	}
}

func (s *setupApp) browseDir() {
	if s.browseFn != nil {
		if picked, ok := s.browseFn(); ok && picked != "" {
			s.installDir = picked
			s.refreshDiskSpace()
		}
		return
	}
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:            s.win,
			Title:             "选择 Jvideo 安装目录",
			DefaultPath:       s.installDir,
			Directory:         true,
			CreateDirectories: true,
		})
		if err != nil || len(paths) == 0 || strings.TrimSpace(paths[0]) == "" {
			return
		}
		s.post(func() {
			s.installDir = paths[0]
			s.refreshDiskSpace()
		})
	}()
}

func (s *setupApp) selectedFeatures() []string {
	var out []string
	for _, f := range installer.AllFeatures {
		if s.enabledFeatures[f.ID] {
			out = append(out, f.ID)
		}
	}
	if len(out) == 0 {
		return installer.AllFeatureIDs()
	}
	return out
}

func (s *setupApp) toggleFeature(id string) {
	id = installer.CanonicalFeatureID(id)
	if id == "" {
		return
	}
	if s.enabledFeatures == nil {
		s.enabledFeatures = map[string]bool{}
	}
	if s.enabledFeatures[id] {
		count := 0
		for _, f := range installer.AllFeatures {
			if s.enabledFeatures[f.ID] {
				count++
			}
		}
		if count <= 1 {
			s.featureHint = "至少保留 1 个功能"
			return
		}
		s.featuresExplicit = true
		delete(s.enabledFeatures, id)
		s.featureHint = ""
		return
	}
	s.featuresExplicit = true
	s.enabledFeatures[id] = true
	s.featureHint = ""
}

func (s *setupApp) startInstall(forceClose bool) {
	if s.bundle == nil {
		s.errMsg = "当前程序不包含安装数据包，请运行正式安装包。"
		s.screen = screenError
		return
	}
	s.mu.Lock()
	s.screen = screenInstalling
	s.errMsg = ""
	s.resourceOutcomes = nil
	s.progress = installer.Progress{Fraction: 0.02, Stage: "正在准备安装…"}
	opts := installer.InstallOptions{
		InstallDir:        strings.TrimSpace(s.installDir),
		DesktopShortcut:   s.desktopShortcut,
		StartMenuShortcut: s.startMenuShortcut,
		LaunchAfter:       s.launchAfter,
		ForceCloseRunning: forceClose,
		EnabledModes:      s.selectedFeatures(),
		SettingsPath:      s.settingsPath,
		OnResourceResult: func(out installer.ResourceInstallOutcome) {
			s.post(func() {
				s.mu.Lock()
				s.resourceOutcomes = append(s.resourceOutcomes, out)
				if s.resourceInstalled == nil {
					s.resourceInstalled = map[string]bool{}
				}
				if out.Installed {
					s.resourceInstalled[out.ID] = true
				}
				s.mu.Unlock()
			})
		},
	}
	s.mu.Unlock()

	run := func() {
		finalDir, err := installer.Install(context.Background(), s.bundle, s.plat, opts, func(p installer.Progress) {
			s.post(func() {
				s.mu.Lock()
				s.progress = p
				s.mu.Unlock()
			})
		})
		s.post(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if errors.Is(err, installer.ErrAppRunning) {
				s.screen = screenConfirmClose
				return
			}
			if err != nil {
				s.errMsg = err.Error()
				s.screen = screenError
				return
			}
			s.finalInstallDir = finalDir
			s.installDir = finalDir
			s.screen = screenInstallDone
		})
	}
	if s.runningOp != nil {
		s.runningOp()
		return
	}
	go run()
}

func (s *setupApp) retryResources() {
	s.mu.Lock()
	if s.retryingResources {
		s.mu.Unlock()
		return
	}
	s.retryingResources = true
	modes := s.selectedFeatures()
	s.mu.Unlock()

	go func() {
		outcomes := installer.EnsureResources(context.Background(), s.plat, modes, nil)
		s.post(func() {
			s.mu.Lock()
			s.retryingResources = false
			s.resourceOutcomes = outcomes
			if s.resourceInstalled == nil {
				s.resourceInstalled = map[string]bool{}
			}
			for _, out := range outcomes {
				if out.Installed {
					s.resourceInstalled[out.ID] = true
				}
			}
			s.mu.Unlock()
		})
	}()
}

func (s *setupApp) startUninstall(forceClose bool) {
	s.mu.Lock()
	s.screen = screenUninstalling
	s.errMsg = ""
	s.progress = installer.Progress{Fraction: 0.05, Stage: "正在准备卸载…"}
	opts := installer.UninstallOptions{
		InstallDir:        strings.TrimSpace(s.installDir),
		RemoveUserData:    s.removeUserData,
		ForceCloseRunning: forceClose,
	}
	s.mu.Unlock()

	go func() {
		err := installer.Uninstall(context.Background(), s.plat, opts, func(p installer.Progress) {
			s.post(func() {
				s.mu.Lock()
				s.progress = p
				s.mu.Unlock()
			})
		})
		s.post(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if errors.Is(err, installer.ErrAppRunning) {
				s.screen = screenConfirmClose
				return
			}
			if err != nil {
				s.errMsg = err.Error()
				s.screen = screenError
				return
			}
			s.screen = screenUninstallDone
		})
	}()
}

func (s *setupApp) launchAndQuit() {
	dir := s.finalInstallDir
	if dir == "" {
		dir = s.installDir
	}
	exeName := installer.ExeName
	if s.bundle != nil && s.bundle.Meta.ExeName != "" {
		exeName = s.bundle.Meta.ExeName
	}
	_ = s.plat.LaunchApp(filepath.Join(dir, exeName))
	s.quit()
}

func (s *setupApp) quit() {
	if s.quitFn != nil {
		s.quitFn()
		return
	}
	mygo.App.Quit()
}

var appFont = func() string {
	if runtime.GOOS == "darwin" {
		return "system-ui"
	}
	return "MiSans, system-ui, Microsoft YaHei UI"
}()
