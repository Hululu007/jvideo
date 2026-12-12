package installer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"douyin/internal/portabledata"
)

// ErrAppRunning is returned when Jvideo is running in the target folder and
// ForceCloseRunning was not set yet, allowing the UI to ask the user cleanly.
var ErrAppRunning = errors.New("Jvideo 正在运行")

// ExistingInstall reports an installation already recorded on the machine.
type ExistingInstall struct {
	Found      bool
	InstallDir string
	Version    string
}

// InstallOptions controls an installation run.
type InstallOptions struct {
	InstallDir        string
	DesktopShortcut   bool
	StartMenuShortcut bool
	LaunchAfter       bool
	ForceCloseRunning bool
	// EnabledModes records which platform modules to enable in settings.json.
	// Empty leaves existing settings.json untouched (used by silent upgrades).
	EnabledModes []string
	// SettingsPath overrides the non-portable user profile (defaults to UserSettingsPath).
	SettingsPath string
	// OnResourceResult receives the result of each required runtime/codec check
	// and installation step (such as WebView2 Runtime and HEVC Video Extension).
	OnResourceResult func(ResourceInstallOutcome)
	// SkipResources skips probing and installing optional OS runtime/codec
	// components (WebView2 / HEVC). Used by silent in-place upgrades so the
	// updated app relaunches immediately without blocking on Microsoft downloads.
	SkipResources bool
}

// UninstallOptions controls an uninstallation run.
type UninstallOptions struct {
	InstallDir        string
	RemoveUserData    bool
	ForceCloseRunning bool
}

// Progress reports incremental installation or uninstallation state to the UI.
type Progress struct {
	Fraction float32
	Stage    string
	Detail   string
}

// Platform abstracts OS-specific operations (Windows registry, shortcuts,
// process control, disk space, and post-exit directory removal).
type Platform interface {
	DefaultInstallDir() string
	ExistingInstall() ExistingInstall
	FreeDiskSpace(dir string) (uint64, error)
	HasRunningApp(dir string) (bool, error)
	CloseRunningApp(dir string) error
	CreateShortcut(lnkPath, targetExe, workDir, iconLocation, desc string) error
	RemoveShortcut(lnkPath string) error
	DesktopShortcutPath() string
	StartMenuShortcutPath() string
	WriteUninstallRegistry(meta Metadata, installDir, iconLocation string) error
	DeleteUninstallRegistry() error
	DeleteLoginEntry() error
	RemoveUserDataDirs() error
	LaunchApp(exePath string) error
	ScheduleSelfDeleteDir(dir string) error
	RefreshShellIcons(paths ...string)
}

// ResolveInstallDir mirrors NSIS OwnFolder protection: if the user chooses a
// non-empty folder that is neither the existing install directory nor already
// named Jvideo, install into a Jvideo subfolder so uninstall never deletes
// unrelated files.
func ResolveInstallDir(chosen, existingDir string) string {
	dir := strings.TrimSpace(chosen)
	if dir == "" {
		return ""
	}
	dir = filepath.Clean(dir)
	if existingDir != "" && strings.EqualFold(filepath.Clean(existingDir), dir) {
		return dir
	}
	if strings.EqualFold(filepath.Base(dir), AppName) {
		return dir
	}
	entries, err := os.ReadDir(dir)
	if err == nil && len(entries) > 0 {
		return filepath.Join(dir, AppName)
	}
	return dir
}

// FormatBytes renders byte counts in clean human-readable units.
func FormatBytes(n uint64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1f GB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.0f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// ResourceManager is optionally implemented by Platform to probe and install
// OS runtime/codec dependencies (such as Windows WebView2 Runtime and Microsoft
// HEVC Video Extension).
type ResourceManager interface {
	CheckResource(id string) bool
	EnsureResource(ctx context.Context, id string, report func(detail string)) (already bool, err error)
}

type webView2Ensurer interface {
	EnsureWebView2Runtime(ctx context.Context, report func(detail string)) error
}

// CheckResources probes which required system components for selectedModes are
// already installed on the host. Non-Windows platforms report all as installed.
func CheckResources(plat Platform, selectedModes []string) map[string]bool {
	reqs := RequiredResources(selectedModes)
	status := make(map[string]bool, len(reqs))
	rm, ok := plat.(ResourceManager)
	for _, req := range reqs {
		if ok {
			status[req.ID] = rm.CheckResource(req.ID)
		} else {
			status[req.ID] = true
		}
	}
	return status
}

// EnsureResources installs any missing system components required by
// selectedModes and returns the per-component outcomes. Failures are recorded
// in each outcome's Err field without aborting subsequent components.
func EnsureResources(ctx context.Context, plat Platform, selectedModes []string, report func(Progress)) []ResourceInstallOutcome {
	reqs := RequiredResources(selectedModes)
	if len(reqs) == 0 {
		return nil
	}
	rm, hasRM := plat.(ResourceManager)
	wvEnsurer, hasLegacyWV2 := plat.(webView2Ensurer)

	outcomes := make([]ResourceInstallOutcome, 0, len(reqs))
	for i, req := range reqs {
		baseFrac := float32(i) / float32(len(reqs))
		stage := "正在配置 " + req.Name + "…"
		if report != nil {
			report(Progress{Fraction: baseFrac, Stage: stage, Detail: req.Reason})
		}
		out := ResourceInstallOutcome{
			ID:       req.ID,
			Name:     req.Name,
			Required: req.Required,
		}
		switch {
		case hasRM:
			already, err := rm.EnsureResource(ctx, req.ID, func(detail string) {
				if report != nil {
					report(Progress{Fraction: baseFrac + 0.5/float32(len(reqs)), Stage: stage, Detail: detail})
				}
			})
			if err != nil {
				out.Err = err.Error()
			} else {
				out.Installed = true
				out.Already = already
			}
		case req.ID == ResourceWebView2 && hasLegacyWV2:
			err := wvEnsurer.EnsureWebView2Runtime(ctx, func(detail string) {
				if report != nil {
					report(Progress{Fraction: baseFrac + 0.5/float32(len(reqs)), Stage: stage, Detail: detail})
				}
			})
			if err != nil {
				out.Err = err.Error()
			} else {
				out.Installed = true
			}
		default:
			out.Installed = true
			out.Already = true
		}
		outcomes = append(outcomes, out)
	}
	return outcomes
}

// Install extracts bundle into opts.InstallDir, writes Uninstall.exe, creates
// shortcuts, and registers the app in Windows Settings > Apps.
func Install(ctx context.Context, bundle *Bundle, plat Platform, opts InstallOptions, report func(Progress)) (string, error) {
	if bundle == nil {
		return "", ErrNoPayload
	}
	emit := func(frac float32, stage, detail string) {
		if report != nil {
			report(Progress{Fraction: frac, Stage: stage, Detail: detail})
		}
	}

	existing := plat.ExistingInstall()
	dir := ResolveInstallDir(opts.InstallDir, existing.InstallDir)
	if dir == "" {
		dir = plat.DefaultInstallDir()
	}

	emit(0.04, "正在检查运行环境…", dir)
	if err := ctx.Err(); err != nil {
		return dir, err
	}

	running, err := plat.HasRunningApp(dir)
	if err == nil && running {
		if !opts.ForceCloseRunning {
			return dir, ErrAppRunning
		}
		emit(0.08, "正在关闭运行中的 Jvideo…", "请稍候")
		if err := plat.CloseRunningApp(dir); err != nil {
			return dir, fmt.Errorf("无法关闭正在运行的 Jvideo，请手动退出后重试：%w", err)
		}
	}

	settingsPath := strings.TrimSpace(opts.SettingsPath)
	if settingsPath == "" {
		settingsPath = UserSettingsPath()
	}
	selectedModes := NormalizeFeatureIDs(opts.EnabledModes)
	// Check the profile before replacing binaries. Re-read it when merging
	// so late changes made during installation are preserved.
	if len(selectedModes) > 0 || !opts.SkipResources {
		settingsPath = SettingsPathForInstall(dir, settingsPath)
		if len(selectedModes) > 0 {
			if settingsPath == "" {
				return dir, errors.New("无法确定设置文件位置")
			}
			if _, err := readPreferences(settingsPath); err != nil {
				return dir, fmt.Errorf("检查设置失败：%w", err)
			}
		}
	}

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return dir, err
	}
	if bundle.Meta.InstalledSize > 0 {
		if free, ferr := plat.FreeDiskSpace(dir); ferr == nil && free > 0 {
			need := uint64(bundle.Meta.InstalledSize) + uint64(max(int64(0), bundle.StubSize)) + (16 << 20)
			if free < need {
				return dir, fmt.Errorf("目标磁盘剩余空间不足（可用 %s，至少需要 %s）", FormatBytes(free), FormatBytes(need))
			}
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return dir, err
	}
	defer root.Close()
	installed, err := readInstalledFiles(root)
	if err != nil {
		return dir, err
	}
	saveFiles := func() error {
		if err := writeInstalledFiles(root, installed); err != nil {
			return fmt.Errorf("写入安装文件清单失败：%w", err)
		}
		return nil
	}
	// Preserve legacy ownership before extracting over the old files, including the icon.
	if err := saveFiles(); err != nil {
		return dir, err
	}
	recordFile := func(relPath string) error {
		if slices.Contains(installed, relPath) {
			return nil
		}
		installed = append(installed, relPath)
		return saveFiles()
	}

	emit(0.12, "正在解压应用文件…", fmt.Sprintf("共 %d 个文件", bundle.Meta.FileCount))
	err = bundle.extractTo(root, func(doneBytes, totalBytes int64, relPath string) {
		frac := float32(0.12)
		if totalBytes > 0 {
			ratio := float32(doneBytes) / float32(totalBytes)
			if ratio > 1 {
				ratio = 1
			}
			frac = 0.12 + ratio*0.58
		}
		emit(frac, "正在解压应用文件…", relPath)
	}, recordFile)
	if err != nil {
		return dir, err
	}
	if err := ctx.Err(); err != nil {
		return dir, err
	}

	emit(0.72, "正在写入卸载程序…", UninstallExeName)
	uninstPath := filepath.Join(dir, UninstallExeName)
	if err := bundle.CopyStubTo(uninstPath); err != nil {
		return dir, fmt.Errorf("写入卸载程序失败：%w", err)
	}

	exeName := bundle.Meta.ExeName
	if exeName == "" {
		exeName = ExeName
	}
	targetExe := filepath.Join(dir, exeName)
	iconName, ico := versionedIcon(root)
	if iconName != "" && root.WriteFile(iconName, ico, 0o644) != nil {
		iconName = ""
	}
	iconLocation := targetExe + ",0"
	if iconName != "" {
		if err := recordFile(iconName); err != nil {
			return dir, err
		}
		installed = slices.DeleteFunc(installed, func(name string) bool {
			if name == iconName || !strings.HasPrefix(name, versionedIconPrefix) || !strings.HasSuffix(name, ".ico") {
				return false
			}
			hash := strings.TrimSuffix(strings.TrimPrefix(name, versionedIconPrefix), ".ico")
			_, err := hex.DecodeString(hash)
			return len(hash) == 8 && err == nil && removeInstalledFile(root, name) == nil
		})
	}
	if err := saveFiles(); err != nil {
		return dir, err
	}
	iconPath := ""
	if iconName != "" {
		iconPath = filepath.Join(dir, iconName)
		iconLocation = iconPath + ",0"
	}

	refreshPaths := []string{targetExe}
	if iconPath != "" {
		refreshPaths = append(refreshPaths, iconPath)
	}

	emit(0.76, "正在创建快捷方式…", "")
	if opts.StartMenuShortcut {
		if sm := plat.StartMenuShortcutPath(); sm != "" {
			if err := plat.CreateShortcut(sm, targetExe, dir, iconLocation, "Jvideo 原生桌面视频客户端"); err != nil {
				return dir, fmt.Errorf("创建开始菜单快捷方式失败：%w", err)
			}
			refreshPaths = append(refreshPaths, sm)
		}
	}
	if dt := plat.DesktopShortcutPath(); dt != "" {
		updateDesktop := opts.DesktopShortcut
		if !updateDesktop {
			if _, err := os.Stat(dt); err == nil {
				updateDesktop = true
			}
		}
		if updateDesktop {
			if err := plat.CreateShortcut(dt, targetExe, dir, iconLocation, "Jvideo 原生桌面视频客户端"); err != nil {
				return dir, fmt.Errorf("创建桌面快捷方式失败：%w", err)
			}
			refreshPaths = append(refreshPaths, dt)
		}
	}

	emit(0.80, "正在写入系统注册信息…", "")
	if err := plat.WriteUninstallRegistry(bundle.Meta, dir, iconLocation); err != nil {
		return dir, fmt.Errorf("写入卸载信息失败：%w", err)
	}
	plat.RefreshShellIcons(refreshPaths...)

	if len(selectedModes) > 0 {
		emit(0.82, "正在保存功能模块配置…", FormatFeatureNames(selectedModes))
		if err := WriteEnabledModes(settingsPath, selectedModes); err != nil {
			return dir, fmt.Errorf("保存功能模块配置失败：%w", err)
		}
	}

	if !opts.SkipResources {
		effectiveModes := selectedModes
		if len(effectiveModes) == 0 {
			if saved, ok := ReadEnabledModes(settingsPath); ok {
				effectiveModes = saved
			} else {
				effectiveModes = AllFeatureIDs()
			}
		}
		outcomes := EnsureResources(ctx, plat, effectiveModes, func(p Progress) {
			emit(0.84+p.Fraction*0.14, p.Stage, p.Detail)
		})
		if opts.OnResourceResult != nil {
			for _, out := range outcomes {
				opts.OnResourceResult(out)
			}
		}
	}

	emit(1.0, "安装完成", dir)
	return dir, nil
}

// Uninstall removes shortcuts, registry entries, application files, and
// optionally user settings/cache, then schedules cleanup of the install folder.
func Uninstall(ctx context.Context, plat Platform, opts UninstallOptions, report func(Progress)) error {
	emit := func(frac float32, stage, detail string) {
		if report != nil {
			report(Progress{Fraction: frac, Stage: stage, Detail: detail})
		}
	}

	existing := plat.ExistingInstall()
	dir := strings.TrimSpace(opts.InstallDir)
	if dir == "" {
		dir = existing.InstallDir
	}
	if dir == "" {
		dir = plat.DefaultInstallDir()
	}
	dir = filepath.Clean(dir)

	emit(0.08, "正在检查运行状态…", dir)
	if err := ctx.Err(); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fmt.Errorf("无法打开 Jvideo 安装目录：%w", err)
	}
	defer root.Close()
	files, err := readInstalledFiles(root)
	if err != nil {
		return fmt.Errorf("读取安装文件清单失败：%w", err)
	}
	if files == nil {
		return errors.New("指定目录没有找到 Jvideo 安装文件")
	}
	cleanRegistration := !existing.Found || sameInstallDir(dir, existing.InstallDir)

	running, err := plat.HasRunningApp(dir)
	if err == nil && running {
		if !opts.ForceCloseRunning {
			return ErrAppRunning
		}
		emit(0.16, "正在关闭运行中的 Jvideo…", "请稍候")
		if err := plat.CloseRunningApp(dir); err != nil {
			return fmt.Errorf("无法关闭正在运行的 Jvideo，请手动退出后重试：%w", err)
		}
	}
	if opts.RemoveUserData {
		// 便携数据模式 (#479) keeps Jvideo's data beside it, in folders it
		// alone names; whatever else is in data/ stays. Before the app's own
		// files go, so that a file still held makes the whole uninstall fail
		// and a retry finds this directory still Jvideo's.
		emit(0.24, "正在清理便携数据…", dir)
		if err := portabledata.RemoveInRoot(root); err != nil {
			return fmt.Errorf("删除便携数据失败，请关闭占用文件的程序后重试：%w", err)
		}
	}
	emit(0.30, "正在删除应用文件…", dir)
	// Keep the ownership record while removing files so a retry can pick up
	// even if the app executable was already removed.
	if err := writeInstalledFiles(root, files); err != nil {
		return fmt.Errorf("保存卸载文件清单失败：%w", err)
	}
	if err := removeApplicationFiles(root, files); err != nil {
		return fmt.Errorf("删除应用文件失败：%w", err)
	}
	if err := root.Close(); err != nil {
		return err
	}

	if cleanRegistration {
		emit(0.32, "正在移除快捷方式…", "")
		var removedShortcuts []string
		if sm := plat.StartMenuShortcutPath(); sm != "" {
			_ = plat.RemoveShortcut(sm)
			removedShortcuts = append(removedShortcuts, sm)
		}
		if dt := plat.DesktopShortcutPath(); dt != "" {
			_ = plat.RemoveShortcut(dt)
			removedShortcuts = append(removedShortcuts, dt)
		}
		plat.RefreshShellIcons(removedShortcuts...)

		emit(0.52, "正在清理系统注册信息…", "")
		_ = plat.DeleteUninstallRegistry()
		_ = plat.DeleteLoginEntry()

		if opts.RemoveUserData {
			emit(0.68, "正在清理本机设置与缓存…", "")
			_ = plat.RemoveUserDataDirs()
		}
	}

	emit(0.95, "正在收尾清理…", "")
	if err := plat.ScheduleSelfDeleteDir(dir); err != nil {
		return fmt.Errorf("安排卸载程序清理失败：%w", err)
	}

	emit(1.0, "卸载完成", dir)
	return nil
}

const versionedIconPrefix = "jvideo-icon-"

// A content-hashed icon path bypasses Explorer's cache on upgrades.
func versionedIcon(root *os.Root) (string, []byte) {
	var pngBytes []byte
	for _, candidate := range []string{
		"icon.png",
		filepath.Join("resources", "icon.png"),
	} {
		data, err := root.ReadFile(candidate)
		if err == nil && len(data) > 0 {
			pngBytes = data
			break
		}
	}
	if len(pngBytes) == 0 {
		return "", nil
	}
	icoBytes, err := BuildWinICO(pngBytes)
	if err != nil {
		return "", nil
	}
	sum := sha256.Sum256(pngBytes)
	return fmt.Sprintf("%s%x.ico", versionedIconPrefix, sum[:4]), icoBytes
}
