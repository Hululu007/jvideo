package installer

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

	emit(0.12, "正在解压应用文件…", fmt.Sprintf("共 %d 个文件", bundle.Meta.FileCount))
	err = bundle.ExtractTo(dir, func(doneBytes, totalBytes int64, relPath string) {
		frac := float32(0.12)
		if totalBytes > 0 {
			ratio := float32(doneBytes) / float32(totalBytes)
			if ratio > 1 {
				ratio = 1
			}
			frac = 0.12 + ratio*0.70
		}
		emit(frac, "正在解压应用文件…", relPath)
	})
	if err != nil {
		return dir, err
	}
	if err := ctx.Err(); err != nil {
		return dir, err
	}

	emit(0.84, "正在写入卸载程序…", UninstallExeName)
	uninstPath := filepath.Join(dir, UninstallExeName)
	if err := bundle.CopyStubTo(uninstPath); err != nil {
		return dir, fmt.Errorf("写入卸载程序失败：%w", err)
	}

	exeName := bundle.Meta.ExeName
	if exeName == "" {
		exeName = ExeName
	}
	targetExe := filepath.Join(dir, exeName)
	iconPath := prepareVersionedIcon(dir)
	iconLocation := targetExe + ",0"
	if iconPath != "" {
		iconLocation = iconPath + ",0"
	}

	refreshPaths := []string{targetExe}
	if iconPath != "" {
		refreshPaths = append(refreshPaths, iconPath)
	}

	emit(0.90, "正在创建快捷方式…", "")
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

	emit(0.96, "正在写入系统注册信息…", "")
	if err := plat.WriteUninstallRegistry(bundle.Meta, dir, iconLocation); err != nil {
		return dir, fmt.Errorf("写入卸载信息失败：%w", err)
	}
	plat.RefreshShellIcons(refreshPaths...)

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

	dir := strings.TrimSpace(opts.InstallDir)
	if dir == "" {
		if ex := plat.ExistingInstall(); ex.Found && ex.InstallDir != "" {
			dir = ex.InstallDir
		}
	}
	if dir == "" {
		dir = plat.DefaultInstallDir()
	}
	dir = filepath.Clean(dir)

	emit(0.08, "正在检查运行状态…", dir)
	if err := ctx.Err(); err != nil {
		return err
	}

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

	emit(0.82, "正在删除应用文件…", dir)
	selfExe, _ := os.Executable()
	selfClean := filepath.Clean(selfExe)
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if selfClean != "" && strings.EqualFold(filepath.Clean(p), selfClean) {
				continue
			}
			_ = os.RemoveAll(p)
		}
	}

	emit(0.95, "正在收尾清理…", "")
	_ = plat.ScheduleSelfDeleteDir(dir)

	emit(1.0, "卸载完成", dir)
	return nil
}

const versionedIconPrefix = "jvideo-icon-"

// prepareVersionedIcon renders the installed icon.png into a content-hashed
// .ico file inside installDir and removes older versioned .ico files.
// Pointing Windows shortcuts and DisplayIcon at a fresh content-hashed .ico
// path bypasses Explorer's stubborn IconCache entries for in-place upgrades.
func prepareVersionedIcon(installDir string) string {
	var pngBytes []byte
	for _, candidate := range []string{
		filepath.Join(installDir, "icon.png"),
		filepath.Join(installDir, "resources", "icon.png"),
	} {
		data, err := os.ReadFile(candidate)
		if err == nil && len(data) > 0 {
			pngBytes = data
			break
		}
	}
	if len(pngBytes) == 0 {
		return ""
	}
	icoBytes, err := BuildWinICO(pngBytes)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(pngBytes)
	name := fmt.Sprintf("%s%x.ico", versionedIconPrefix, sum[:4])
	icoPath := filepath.Join(installDir, name)
	if err := os.WriteFile(icoPath, icoBytes, 0o644); err != nil {
		return ""
	}
	if entries, err := os.ReadDir(installDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			en := e.Name()
			lower := strings.ToLower(en)
			if strings.HasPrefix(lower, versionedIconPrefix) && strings.HasSuffix(lower, ".ico") && !strings.EqualFold(en, name) {
				_ = os.Remove(filepath.Join(installDir, en))
			}
		}
	}
	return icoPath
}
