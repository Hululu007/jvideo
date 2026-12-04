//go:build windows

package installer

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"douyin/internal/media"
	"douyin/internal/wv2"
)

const (
	uninstallRegPath       = `Software\Microsoft\Windows\CurrentVersion\Uninstall\` + AppID
	runRegPath             = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupApprovedRegPath = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
	createNoWindow         = 0x08000000
)

type windowsPlatform struct{}

// DefaultPlatform returns the native Windows installer platform implementation.
func DefaultPlatform() Platform { return windowsPlatform{} }

func (windowsPlatform) DefaultInstallDir() string {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		if home, err := os.UserHomeDir(); err == nil {
			base = filepath.Join(home, "AppData", "Local")
		}
	}
	return filepath.Join(base, "Programs", AppName)
}

func (windowsPlatform) ExistingInstall() ExistingInstall {
	k, err := registry.OpenKey(registry.CURRENT_USER, uninstallRegPath, registry.QUERY_VALUE)
	if err != nil {
		return ExistingInstall{}
	}
	defer k.Close()

	loc, _, _ := k.GetStringValue("InstallLocation")
	ver, _, _ := k.GetStringValue("DisplayVersion")
	if strings.TrimSpace(loc) == "" {
		return ExistingInstall{}
	}
	return ExistingInstall{
		Found:      true,
		InstallDir: filepath.Clean(loc),
		Version:    strings.TrimSpace(ver),
	}
}

func (windowsPlatform) FreeDiskSpace(dir string) (uint64, error) {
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
	ptr, err := windows.UTF16PtrFromString(probe)
	if err != nil {
		return 0, err
	}
	var freeBytes, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeBytes, &totalBytes, &totalFree); err != nil {
		return 0, err
	}
	return freeBytes, nil
}

func powershellPath() string {
	winDir := os.Getenv("WINDIR")
	if winDir == "" {
		winDir = `C:\Windows`
	}
	for _, p := range []string{
		filepath.Join(winDir, `Sysnative\WindowsPowerShell\v1.0\powershell.exe`),
		filepath.Join(winDir, `System32\WindowsPowerShell\v1.0\powershell.exe`),
	} {
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	if p, err := exec.LookPath("powershell.exe"); err == nil {
		return p
	}
	return "powershell.exe"
}

var (
	user32DLL                    = windows.NewLazySystemDLL("user32.dll")
	procEnumWindows              = user32DLL.NewProc("EnumWindows")
	procGetWindowThreadProcessId = user32DLL.NewProc("GetWindowThreadProcessId")
	procPostMessageW             = user32DLL.NewProc("PostMessageW")

	ole32DLL             = windows.NewLazySystemDLL("ole32.dll")
	procCoInitializeEx   = ole32DLL.NewProc("CoInitializeEx")
	procCoUninitialize   = ole32DLL.NewProc("CoUninitialize")
	procCoCreateInstance = ole32DLL.NewProc("CoCreateInstance")

	enumCloseMu      sync.Mutex
	enumCloseTargets map[uint32]struct{}
	enumCloseOnce    sync.Once
	enumCloseCB      uintptr
)

func postWMCloseToPIDs(pids []uint32) {
	const wmClose = 0x0010
	enumCloseOnce.Do(func() {
		enumCloseCB = syscall.NewCallback(func(hwnd uintptr, _ uintptr) uintptr {
			var pid uint32
			_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
			if _, ok := enumCloseTargets[pid]; ok {
				_, _, _ = procPostMessageW.Call(hwnd, wmClose, 0, 0)
			}
			return 1
		})
	})
	enumCloseMu.Lock()
	defer enumCloseMu.Unlock()
	enumCloseTargets = make(map[uint32]struct{}, len(pids))
	for _, pid := range pids {
		enumCloseTargets[pid] = struct{}{}
	}
	defer func() { enumCloseTargets = nil }()
	_, _, _ = procEnumWindows.Call(enumCloseCB, 0)
}

func findRunningAppPIDs(targetExe string) ([]uint32, error) {
	absTarget, err := filepath.Abs(targetExe)
	if err != nil {
		return nil, err
	}
	absTarget = filepath.Clean(absTarget)
	baseName := filepath.Base(absTarget)
	selfPID := uint32(os.Getpid())

	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, err
	}
	defer windows.CloseHandle(snap)

	var pe windows.ProcessEntry32
	pe.Size = uint32(unsafe.Sizeof(pe))
	if err := windows.Process32First(snap, &pe); err != nil {
		if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
			return nil, nil
		}
		return nil, err
	}

	var matched []uint32
	buf := make([]uint16, 1024)
	for {
		if pe.ProcessID != 0 && pe.ProcessID != selfPID &&
			strings.EqualFold(windows.UTF16ToString(pe.ExeFile[:]), baseName) {
			if h, oerr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pe.ProcessID); oerr == nil {
				size := uint32(len(buf))
				if qerr := windows.QueryFullProcessImageName(h, 0, &buf[0], &size); qerr == nil {
					exePath := filepath.Clean(windows.UTF16ToString(buf[:size]))
					if strings.EqualFold(exePath, absTarget) {
						matched = append(matched, pe.ProcessID)
					}
				}
				_ = windows.CloseHandle(h)
			}
		}
		if err := windows.Process32Next(snap, &pe); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return nil, err
		}
	}
	return matched, nil
}

func waitForAppExit(targetExe string, timeout time.Duration) ([]uint32, error) {
	deadline := time.Now().Add(timeout)
	for {
		pids, err := findRunningAppPIDs(targetExe)
		if err != nil || len(pids) == 0 {
			return pids, err
		}
		if time.Now().After(deadline) {
			return pids, nil
		}
		time.Sleep(150 * time.Millisecond)
	}
}

func (windowsPlatform) HasRunningApp(dir string) (bool, error) {
	targetExe := filepath.Join(filepath.Clean(dir), ExeName)
	pids, err := findRunningAppPIDs(targetExe)
	if err != nil {
		return false, err
	}
	return len(pids) > 0, nil
}

func (windowsPlatform) CloseRunningApp(dir string) error {
	targetExe := filepath.Join(filepath.Clean(dir), ExeName)
	pids, err := findRunningAppPIDs(targetExe)
	if err != nil {
		return err
	}
	if len(pids) == 0 {
		return nil
	}
	postWMCloseToPIDs(pids)
	pids, err = waitForAppExit(targetExe, 8*time.Second)
	if err != nil {
		return err
	}
	if len(pids) == 0 {
		return nil
	}
	for _, pid := range pids {
		if h, oerr := windows.OpenProcess(windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, pid); oerr == nil {
			_ = windows.TerminateProcess(h, 1)
			_ = windows.CloseHandle(h)
		}
	}
	pids, err = waitForAppExit(targetExe, 6*time.Second)
	if err != nil {
		return err
	}
	if len(pids) > 0 {
		return fmt.Errorf("进程未能退出 (pids=%v)", pids)
	}
	return nil
}

func (windowsPlatform) DesktopShortcutPath() string {
	if p, err := knownFolderPath(windows.FOLDERID_Desktop); err == nil && p != "" {
		return filepath.Join(p, AppName+".lnk")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, "Desktop", AppName+".lnk")
	}
	return ""
}

func (windowsPlatform) StartMenuShortcutPath() string {
	if p, err := knownFolderPath(windows.FOLDERID_Programs); err == nil && p != "" {
		return filepath.Join(p, AppName+".lnk")
	}
	if appdata := os.Getenv("APPDATA"); appdata != "" {
		return filepath.Join(appdata, `Microsoft\Windows\Start Menu\Programs`, AppName+".lnk")
	}
	return ""
}

func knownFolderPath(id *windows.KNOWNFOLDERID) (string, error) {
	return windows.KnownFolderPath(id, 0)
}

var (
	clsidShellLink  = windows.GUID{Data1: 0x00021401, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIShellLinkW  = windows.GUID{Data1: 0x000214F9, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
	iidIPersistFile = windows.GUID{Data1: 0x0000010b, Data2: 0x0000, Data3: 0x0000, Data4: [8]byte{0xC0, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x46}}
)

type comVTable struct {
	methods [24]uintptr
}

type comObject struct {
	vtbl *comVTable
}

func (o *comObject) call(idx int, args ...uintptr) uintptr {
	callArgs := make([]uintptr, 0, len(args)+1)
	callArgs = append(callArgs, uintptr(unsafe.Pointer(o)))
	callArgs = append(callArgs, args...)
	hr, _, _ := syscall.SyscallN(o.vtbl.methods[idx], callArgs...)
	return hr
}

func parseIconLocation(iconLocation, targetExe string) (string, int32) {
	iconLocation = strings.TrimSpace(iconLocation)
	if iconLocation == "" {
		return targetExe, 0
	}
	if comma := strings.LastIndex(iconLocation, ","); comma > 0 {
		if idx, err := strconv.Atoi(strings.TrimSpace(iconLocation[comma+1:])); err == nil {
			return strings.TrimSpace(iconLocation[:comma]), int32(idx)
		}
	}
	return iconLocation, 0
}

func (windowsPlatform) CreateShortcut(lnkPath, targetExe, workDir, iconLocation, desc string) error {
	if err := os.MkdirAll(filepath.Dir(lnkPath), 0o755); err != nil {
		return err
	}
	iconPath, iconIdx := parseIconLocation(iconLocation, targetExe)

	targetPtr, err := windows.UTF16PtrFromString(targetExe)
	if err != nil {
		return err
	}
	lnkPtr, err := windows.UTF16PtrFromString(lnkPath)
	if err != nil {
		return err
	}
	iconPtr, err := windows.UTF16PtrFromString(iconPath)
	if err != nil {
		return err
	}
	var workDirPtr *uint16
	if strings.TrimSpace(workDir) != "" {
		if workDirPtr, err = windows.UTF16PtrFromString(workDir); err != nil {
			return err
		}
	}
	var descPtr *uint16
	if strings.TrimSpace(desc) != "" {
		if descPtr, err = windows.UTF16PtrFromString(desc); err != nil {
			return err
		}
	}

	const (
		coinitApartmentThreaded = 0x2
		clsctxInprocServer      = 0x1
		rpcEChangedMode         = 0x80010106
	)
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hr, _, _ := procCoInitializeEx.Call(0, coinitApartmentThreaded)
	switch uint32(hr) {
	case 0, 1: // S_OK or S_FALSE
		defer procCoUninitialize.Call()
	case rpcEChangedMode:
		// Thread already initialized in another COM apartment; CoCreateInstance still works.
	default:
		return fmt.Errorf("CoInitializeEx failed: 0x%08x", uint32(hr))
	}

	var shellLink *comObject
	hr, _, _ = procCoCreateInstance.Call(
		uintptr(unsafe.Pointer(&clsidShellLink)),
		0,
		clsctxInprocServer,
		uintptr(unsafe.Pointer(&iidIShellLinkW)),
		uintptr(unsafe.Pointer(&shellLink)),
	)
	if int32(hr) < 0 || shellLink == nil {
		return fmt.Errorf("CoCreateInstance(IShellLinkW) failed: 0x%08x", uint32(hr))
	}
	defer shellLink.call(2) // IUnknown::Release

	// IShellLinkW vtable: 7=SetDescription, 9=SetWorkingDirectory, 17=SetIconLocation, 20=SetPath
	if hr = shellLink.call(20, uintptr(unsafe.Pointer(targetPtr))); int32(hr) < 0 {
		return fmt.Errorf("IShellLinkW::SetPath failed: 0x%08x", uint32(hr))
	}
	if workDirPtr != nil {
		if hr = shellLink.call(9, uintptr(unsafe.Pointer(workDirPtr))); int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW::SetWorkingDirectory failed: 0x%08x", uint32(hr))
		}
	}
	if hr = shellLink.call(17, uintptr(unsafe.Pointer(iconPtr)), uintptr(iconIdx)); int32(hr) < 0 {
		return fmt.Errorf("IShellLinkW::SetIconLocation failed: 0x%08x", uint32(hr))
	}
	if descPtr != nil {
		if hr = shellLink.call(7, uintptr(unsafe.Pointer(descPtr))); int32(hr) < 0 {
			return fmt.Errorf("IShellLinkW::SetDescription failed: 0x%08x", uint32(hr))
		}
	}

	var persistFile *comObject
	if hr = shellLink.call(0, uintptr(unsafe.Pointer(&iidIPersistFile)), uintptr(unsafe.Pointer(&persistFile))); int32(hr) < 0 || persistFile == nil {
		return fmt.Errorf("QueryInterface(IPersistFile) failed: 0x%08x", uint32(hr))
	}
	defer persistFile.call(2) // IUnknown::Release

	// IPersistFile vtable: 6=Save(pszFileName, fRemember)
	if hr = persistFile.call(6, uintptr(unsafe.Pointer(lnkPtr)), 1); int32(hr) < 0 {
		return fmt.Errorf("IPersistFile::Save failed: 0x%08x", uint32(hr))
	}
	return nil
}

func (windowsPlatform) RemoveShortcut(lnkPath string) error {
	// Explorer briefly holds a handle on newly created shortcuts; retry up to 5s.
	for i := 0; i < 50; i++ {
		err := os.Remove(lnkPath)
		if err == nil || os.IsNotExist(err) {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return os.Remove(lnkPath)
}

func (windowsPlatform) WriteUninstallRegistry(meta Metadata, installDir, iconLocation string) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, uninstallRegPath, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()

	exeName := meta.ExeName
	if exeName == "" {
		exeName = ExeName
	}
	uninst := filepath.Join(installDir, UninstallExeName)
	pub := meta.Publisher
	if pub == "" {
		pub = Publisher
	}
	if strings.TrimSpace(iconLocation) == "" {
		iconLocation = filepath.Join(installDir, exeName) + ",0"
	}

	strs := map[string]string{
		"DisplayName":          AppName,
		"DisplayVersion":       meta.Version,
		"DisplayIcon":          iconLocation,
		"Publisher":            pub,
		"InstallLocation":      installDir,
		"UninstallString":      fmt.Sprintf(`"%s" --uninstall`, uninst),
		"QuietUninstallString": fmt.Sprintf(`"%s" --uninstall /S`, uninst),
	}
	for name, val := range strs {
		if err := k.SetStringValue(name, val); err != nil {
			return err
		}
	}
	if meta.InstalledSize > 0 {
		kb := uint32((meta.InstalledSize + 1023) / 1024)
		_ = k.SetDWordValue("EstimatedSize", kb)
	}
	_ = k.SetDWordValue("NoModify", 1)
	_ = k.SetDWordValue("NoRepair", 1)
	return nil
}

func (windowsPlatform) DeleteUninstallRegistry() error {
	return registry.DeleteKey(registry.CURRENT_USER, uninstallRegPath)
}

func (windowsPlatform) DeleteLoginEntry() error {
	for _, path := range []string{runRegPath, startupApprovedRegPath} {
		if k, err := registry.OpenKey(registry.CURRENT_USER, path, registry.SET_VALUE); err == nil {
			_ = k.DeleteValue(AppID)
			_ = k.Close()
		}
	}
	return nil
}

func (windowsPlatform) RemoveUserDataDirs() error {
	if cfg, err := os.UserConfigDir(); err == nil && cfg != "" {
		_ = os.RemoveAll(filepath.Join(cfg, AppName))
	}
	if cache, err := os.UserCacheDir(); err == nil && cache != "" {
		_ = os.RemoveAll(filepath.Join(cache, AppName))
	}
	return nil
}

func (windowsPlatform) LaunchApp(exePath string) error {
	cmd := exec.Command(exePath)
	cmd.Dir = filepath.Dir(exePath)
	return cmd.Start()
}

func (windowsPlatform) ScheduleSelfDeleteDir(dir string) error {
	if strings.TrimSpace(dir) == "" {
		return nil
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	const cleanupScript = `if ($env:JVIDEO_SELF_UNINSTALL -eq '1') {
	Wait-Process -Id ([int]$env:JVIDEO_UNINSTALL_PID) -ErrorAction SilentlyContinue
	$file = [IO.Path]::Combine($env:JVIDEO_UNINSTALL_DIR, 'Uninstall.exe')
	for ($attempt = 0; $attempt -lt 20; $attempt++) {
		try { [IO.File]::Delete($file); break }
		catch [IO.IOException], [UnauthorizedAccessException] { Start-Sleep -Milliseconds 250 }
	}
}
try { [IO.Directory]::Delete($env:JVIDEO_UNINSTALL_DIR, $false) } catch [IO.IOException] { }
`
	cmd := exec.Command(powershellPath(), "-NoProfile", "-NonInteractive", "-Command", cleanupScript)
	cmd.Dir = os.TempDir()
	cmd.Env = append(os.Environ(), "JVIDEO_UNINSTALL_DIR="+abs, fmt.Sprintf("JVIDEO_UNINSTALL_PID=%d", os.Getpid()), "JVIDEO_SELF_UNINSTALL=0")
	if isRunningUninstaller(dir) {
		cmd.Env = append(cmd.Env, "JVIDEO_SELF_UNINSTALL=1")
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: createNoWindow,
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

var (
	shell32DLL         = windows.NewLazySystemDLL("shell32.dll")
	procSHChangeNotify = shell32DLL.NewProc("SHChangeNotify")
)

func (windowsPlatform) RefreshShellIcons(paths ...string) {
	const (
		shcneUpdateItem   = 0x00002000
		shcneAssocChanged = 0x08000000
		shcnfIDList       = 0x0000
		shcnfPathW        = 0x0005
		shcnfFlush        = 0x1000
	)
	for _, p := range paths {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if ptr, err := windows.UTF16PtrFromString(p); err == nil {
			_, _, _ = procSHChangeNotify.Call(
				shcneUpdateItem,
				shcnfPathW|shcnfFlush,
				uintptr(unsafe.Pointer(ptr)),
				0,
			)
		}
	}
	_, _, _ = procSHChangeNotify.Call(shcneAssocChanged, shcnfIDList|shcnfFlush, 0, 0)
}

func (windowsPlatform) CheckResource(id string) bool {
	switch id {
	case ResourceWebView2:
		return wv2.HasRuntime()
	case ResourceHEVC:
		return media.HasHEVCDecoder()
	default:
		return true
	}
}

func (windowsPlatform) EnsureResource(ctx context.Context, id string, report func(detail string)) (bool, error) {
	switch id {
	case ResourceWebView2:
		if wv2.HasRuntime() {
			return true, nil
		}
		if err := wv2.InstallRuntimeSilent(ctx, report); err != nil {
			return false, err
		}
		if !wv2.HasRuntime() {
			return false, errors.New("安装完成后仍未检测到 WebView2 运行时，可在登录时点击「一键安装」")
		}
		return false, nil
	case ResourceHEVC:
		if media.HasHEVCDecoder() {
			return true, nil
		}
		already, err := media.InstallHEVC(ctx, false, func(pct int) {
			if report != nil {
				report(fmt.Sprintf("正在下载并安装微软免费 HEVC 视频扩展… %d%%", pct))
			}
		})
		return already, err
	default:
		return true, nil
	}
}

func (p windowsPlatform) EnsureWebView2Runtime(ctx context.Context, report func(detail string)) error {
	_, err := p.EnsureResource(ctx, ResourceWebView2, report)
	return err
}
