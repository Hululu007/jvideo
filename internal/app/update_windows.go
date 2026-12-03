//go:build windows

package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const (
	winCreateNoWindow  = 0x08000000
	winDetachedProcess = 0x00000008
)

// launchWindowsInstaller starts the verified Jvideo setup executable in silent
// upgrade mode so it waits for the running app to quit, overwrites files and
// uninstall metadata, and relaunches the new version automatically.
func launchWindowsInstaller(installerPath string) error {
	args := []string{"/S", "--launch"}
	if exePath, err := os.Executable(); err == nil && exePath != "" {
		exeDir := filepath.Dir(exePath)
		if _, err := os.Stat(filepath.Join(exeDir, "Uninstall.exe")); err == nil {
			args = append(args, "--dir", exeDir)
		}
	}
	cmd := exec.Command(installerPath, args...)
	cmd.Dir = filepath.Dir(installerPath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: winCreateNoWindow | winDetachedProcess,
	}
	return cmd.Start()
}
