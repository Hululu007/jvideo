//go:build !windows

package installer

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
)

type otherPlatform struct{}

// DefaultPlatform returns a safe local preview implementation on non-Windows
// hosts (used for UI development and cross-platform verification).
func DefaultPlatform() Platform { return otherPlatform{} }

func (otherPlatform) DefaultInstallDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(os.TempDir(), AppName)
	}
	return filepath.Join(home, "Applications", AppName)
}

func (otherPlatform) ExistingInstall() ExistingInstall { return ExistingInstall{} }

func (otherPlatform) FreeDiskSpace(dir string) (uint64, error) {
	probe := filepath.Clean(dir)
	for {
		if _, err := os.Stat(probe); err == nil {
			break
		}
		parent := filepath.Dir(probe)
		if parent == probe {
			break
		}
		probe = parent
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(probe, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}

func (otherPlatform) HasRunningApp(string) (bool, error)                          { return false, nil }
func (otherPlatform) CloseRunningApp(string) error                                { return nil }
func (otherPlatform) CreateShortcut(string, string, string, string, string) error { return nil }
func (otherPlatform) RemoveShortcut(string) error                                 { return nil }
func (otherPlatform) DesktopShortcutPath() string                                 { return "" }
func (otherPlatform) StartMenuShortcutPath() string                               { return "" }
func (otherPlatform) WriteUninstallRegistry(Metadata, string, string) error       { return nil }
func (otherPlatform) DeleteUninstallRegistry() error                              { return nil }
func (otherPlatform) DeleteLoginEntry() error                                     { return nil }
func (otherPlatform) RemoveUserDataDirs() error                                   { return nil }
func (otherPlatform) LaunchApp(string) error                                      { return nil }
func (otherPlatform) ScheduleSelfDeleteDir(string) error                          { return nil }
func (otherPlatform) RefreshShellIcons(...string)                                 {}
func (otherPlatform) CheckResource(string) bool                                   { return true }
func (otherPlatform) EnsureResource(context.Context, string, func(string)) (bool, error) {
	return true, nil
}
