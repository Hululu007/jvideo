//go:build windows

package wv2

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const envFolder = "WEBVIEW2_BROWSER_EXECUTABLE_FOLDER"

var channels = []string{
	"{F3017226-FE2A-4295-8BDF-00C3A9A7E4C5}", // Stable (Evergreen)
	"{2CD8A007-E189-409D-A2C8-9AF4EF3C72AA}", // Beta
	"{0D50BFEC-CD6A-4F9A-964C-C7416E3ACB10}", // Dev
	"{65C35B14-6C1D-4122-AC46-7148CC9D497}",  // Canary
}

var (
	mu         sync.Mutex
	autoEnvDir string
)

// HasRuntime reports whether a valid WebView2 Runtime is currently installed
// (either natively discoverable by mygo or found via fallback registry/disk scan).
func HasRuntime() bool {
	if mygo.WebViewAvailable() {
		return true
	}
	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	return FindFallbackDir(runtime.GOARCH, os.Getenv, exeDir, readWindowsRegistryDirs()) != ""
}

// PrepareRuntime ensures mygo can locate a valid WebView2 Runtime on Windows.
// When mygo's default 32-bit ClientState\EBWebView lookup fails (e.g. missing
// or stale ClientState key while files exist on disk or in 64-bit / Clients
// registry keys), it points WEBVIEW2_BROWSER_EXECUTABLE_FOLDER at the highest-
// version valid runtime directory found.
func PrepareRuntime() bool {
	mu.Lock()
	defer mu.Unlock()

	if autoEnvDir != "" && os.Getenv(envFolder) == autoEnvDir {
		_ = os.Unsetenv(envFolder)
		autoEnvDir = ""
	}
	if mygo.WebViewAvailable() {
		return true
	}
	if strings.TrimSpace(os.Getenv(envFolder)) != "" {
		return false
	}

	exeDir := ""
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	dir := FindFallbackDir(runtime.GOARCH, os.Getenv, exeDir, readWindowsRegistryDirs())
	if dir == "" {
		return false
	}
	if err := os.Setenv(envFolder, dir); err != nil {
		return false
	}
	autoEnvDir = dir
	log.Printf("webview2: using fallback runtime at %s", dir)
	return mygo.WebViewAvailable()
}

func readWindowsRegistryDirs() []string {
	var dirs []string
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if p == "" {
			return
		}
		key := strings.ToLower(filepath.Clean(p))
		if seen[key] {
			return
		}
		seen[key] = true
		dirs = append(dirs, p)
	}

	roots := []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER}
	views := []uint32{registry.QUERY_VALUE | registry.WOW64_64KEY, registry.QUERY_VALUE | registry.WOW64_32KEY}

	for _, channel := range channels {
		for _, root := range roots {
			for _, access := range views {
				if k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\EdgeUpdate\ClientState\`+channel, access); err == nil {
					if v, _, err := k.GetStringValue(clientDir); err == nil {
						add(v)
					}
					_ = k.Close()
				}
				if k, err := registry.OpenKey(root, `SOFTWARE\Microsoft\EdgeUpdate\Clients\`+channel, access); err == nil {
					loc, _, _ := k.GetStringValue("location")
					pv, _, _ := k.GetStringValue("pv")
					_ = k.Close()
					if loc != "" {
						add(loc)
						if pv != "" {
							add(filepath.Join(loc, pv))
						}
					}
					if pv != "" && pv != "0.0.0.0" {
						for _, envName := range []string{"ProgramFiles(x86)", "ProgramFiles", "ProgramW6432", "LOCALAPPDATA"} {
							if base := strings.TrimSpace(os.Getenv(envName)); base != "" {
								add(filepath.Join(base, "Microsoft", "EdgeWebView", "Application", pv))
							}
						}
					}
				}
			}
		}
	}
	return dirs
}

func runInstaller(ctx context.Context, exePath string) error {
	cmd := exec.CommandContext(ctx, exePath, "/install")
	cmd.Dir = filepath.Dir(exePath)
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var errno syscall.Errno
	if errors.As(err, &errno) && errno == windows.ERROR_ELEVATION_REQUIRED {
		return runElevatedInstaller(ctx, exePath, "/install")
	}
	return fmt.Errorf("WebView2 安装未完成：%w", err)
}

func runSilentInstaller(ctx context.Context, exePath string) error {
	cmd := exec.CommandContext(ctx, exePath, "/silent", "/install")
	cmd.Dir = filepath.Dir(exePath)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var errno syscall.Errno
	if errors.As(err, &errno) && errno == windows.ERROR_ELEVATION_REQUIRED {
		return runElevatedInstaller(ctx, exePath, "/silent /install")
	}
	return fmt.Errorf("静默安装 WebView2 失败：%w", err)
}

type shellExecuteInfo struct {
	cbSize         uint32
	fMask          uint32
	hwnd           uintptr
	lpVerb         *uint16
	lpFile         *uint16
	lpParameters   *uint16
	lpDirectory    *uint16
	nShow          int32
	hInstApp       uintptr
	lpIDList       uintptr
	lpClass        *uint16
	hkeyClass      uintptr
	dwHotKey       uint32
	hIconOrMonitor uintptr
	hProcess       windows.Handle
}

var (
	shell32DLL         = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteEx = shell32DLL.NewProc("ShellExecuteExW")
)

const (
	seeMaskNoCloseProcess = 0x00000040
	swShowNormal          = 1
)

func runElevatedInstaller(ctx context.Context, exePath, params string) error {
	verbPtr, err := windows.UTF16PtrFromString("runas")
	if err != nil {
		return err
	}
	filePtr, err := windows.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	paramsPtr, err := windows.UTF16PtrFromString(params)
	if err != nil {
		return err
	}
	dirPtr, err := windows.UTF16PtrFromString(filepath.Dir(exePath))
	if err != nil {
		return err
	}
	sei := shellExecuteInfo{
		cbSize:       uint32(unsafe.Sizeof(shellExecuteInfo{})),
		fMask:        seeMaskNoCloseProcess,
		lpVerb:       verbPtr,
		lpFile:       filePtr,
		lpParameters: paramsPtr,
		lpDirectory:  dirPtr,
		nShow:        swShowNormal,
	}
	r, _, callErr := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		return fmt.Errorf("无法启动管理员安装程序：%w", callErr)
	}
	if sei.hProcess == 0 {
		return nil
	}
	defer windows.CloseHandle(sei.hProcess)

	for {
		ev, werr := windows.WaitForSingleObject(sei.hProcess, 100)
		if werr != nil {
			return werr
		}
		switch ev {
		case windows.WAIT_OBJECT_0:
			var code uint32
			if err := windows.GetExitCodeProcess(sei.hProcess, &code); err == nil && code != 0 {
				return fmt.Errorf("安装程序退出码 %d", code)
			}
			return nil
		case uint32(windows.WAIT_TIMEOUT):
			if err := ctx.Err(); err != nil {
				return err
			}
		default:
			return fmt.Errorf("等待安装程序结束失败（状态 0x%x）", ev)
		}
	}
}
