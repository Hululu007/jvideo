package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/installer"
)

type stubPlatform struct {
	defaultDir string
	existing   installer.ExistingInstall
	freeSpace  uint64
	running    bool
	launched   string
	regWritten bool
	regDeleted bool
	userWiped  bool
	shortcuts  map[string]string
}

func (p *stubPlatform) DefaultInstallDir() string                  { return p.defaultDir }
func (p *stubPlatform) ExistingInstall() installer.ExistingInstall { return p.existing }
func (p *stubPlatform) FreeDiskSpace(string) (uint64, error)       { return p.freeSpace, nil }
func (p *stubPlatform) HasRunningApp(string) (bool, error)         { return p.running, nil }
func (p *stubPlatform) CloseRunningApp(string) error               { p.running = false; return nil }
func (p *stubPlatform) CreateShortcut(lnk, target, _, _ string) error {
	if p.shortcuts == nil {
		p.shortcuts = map[string]string{}
	}
	p.shortcuts[lnk] = target
	return nil
}
func (p *stubPlatform) RemoveShortcut(lnk string) error                 { delete(p.shortcuts, lnk); return nil }
func (p *stubPlatform) DesktopShortcutPath() string                     { return "/desktop/Jvideo.lnk" }
func (p *stubPlatform) StartMenuShortcutPath() string                   { return "/startmenu/Jvideo.lnk" }
func (p *stubPlatform) WriteUninstallRegistry(installer.Metadata, string) error {
	p.regWritten = true
	return nil
}
func (p *stubPlatform) DeleteUninstallRegistry() error        { p.regDeleted = true; return nil }
func (p *stubPlatform) DeleteLoginEntry() error               { return nil }
func (p *stubPlatform) RemoveUserDataDirs() error             { p.userWiped = true; return nil }
func (p *stubPlatform) LaunchApp(exe string) error            { p.launched = exe; return nil }
func (p *stubPlatform) ScheduleSelfDeleteDir(string) error    { return nil }

func makeTestBundle(t *testing.T) *installer.Bundle {
	t.Helper()
	tmp := t.TempDir()
	stage := filepath.Join(tmp, "stage")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "Jvideo.exe"), []byte("jvideo-app-bytes"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload, meta, err := installer.PackPayload(stage, installer.Metadata{Version: "0.2.0", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(tmp, "stub.exe")
	if err := os.WriteFile(stub, []byte("stub-bytes"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "jvideo-setup-0.2.0-amd64.exe")
	if err := installer.AppendBundle(stub, out, payload, meta); err != nil {
		t.Fatal(err)
	}
	b, err := installer.OpenBundle(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func waitScreen(t *testing.T, s *setupApp, tt *ui.Tester, want setupScreen) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		got := s.screen
		s.mu.Unlock()
		if got == want {
			tt.Frame()
			return
		}
		time.Sleep(10 * time.Millisecond)
		tt.Frame()
	}
	s.mu.Lock()
	got := s.screen
	s.mu.Unlock()
	t.Fatalf("timed out waiting for screen %v, got %v (err=%q)", want, got, s.errMsg)
}

func TestParseCLIArgs(t *testing.T) {
	c := parseCLIArgs(`C:\Temp\jvideo-setup-0.1.0-amd64.exe`, []string{"/S", "--launch", `/D=D:\Apps\Jvideo`})
	if !c.silent || !c.launch || c.uninstall || c.dir != `D:\Apps\Jvideo` {
		t.Fatalf("unexpected cli: %+v", c)
	}
	u := parseCLIArgs(`C:\Users\me\AppData\Local\Programs\Jvideo\Uninstall.exe`, nil)
	if !u.uninstall || u.silent || u.launch {
		t.Fatalf("expected uninstall mode from Uninstall.exe: %+v", u)
	}
}

func TestRunSilentInstallAndLaunch(t *testing.T) {
	bundle := makeTestBundle(t)
	dest := filepath.Join(t.TempDir(), "Jvideo")
	plat := &stubPlatform{
		defaultDir: dest,
		running:    true,
	}
	if err := runSilent(cliArgs{silent: true, launch: true, dir: dest}, bundle, plat); err != nil {
		t.Fatalf("runSilent launch failed: %v", err)
	}
	if !plat.regWritten {
		t.Fatalf("expected uninstall registry to be written")
	}
	wantExe := filepath.Join(dest, installer.ExeName)
	if plat.launched != wantExe {
		t.Fatalf("launched = %q, want %q", plat.launched, wantExe)
	}

	// Without --launch, silent install must not launch the app.
	plat2 := &stubPlatform{defaultDir: dest}
	if err := runSilent(cliArgs{silent: true, dir: dest}, bundle, plat2); err != nil {
		t.Fatalf("runSilent no-launch failed: %v", err)
	}
	if plat2.launched != "" {
		t.Fatalf("unexpected launch without --launch: %q", plat2.launched)
	}
}

func TestInstallerUIChineseCustomOptionsAndContextMenu(t *testing.T) {
	bundle := makeTestBundle(t)
	dest := filepath.Join(t.TempDir(), "Jvideo")
	plat := &stubPlatform{
		defaultDir: dest,
		freeSpace:  128 << 30,
		running:    true,
	}
	s := newSetupApp(cliArgs{}, bundle, plat)
	s.dark = true
	s.themePicked = true
	var quitCalled bool
	s.quitFn = func() { quitCalled = true }

	tt := ui.NewTester(s.view, winWidth, winHeight)
	if !tt.HasText("立即安装") || !tt.HasText("v0.2.0") || !tt.HasText("自定义安装选项") {
		t.Fatalf("missing Chinese install screen texts: %q", tt.Texts())
	}

	// Expand custom options and verify modern Chinese in-app right-click menu on path input.
	if err := tt.Click("自定义安装选项"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("创建桌面快捷方式") || !tt.HasText("浏览…") {
		t.Fatalf("custom options did not expand: %q", tt.Texts())
	}
	r, ok := tt.Find("安装目录")
	if !ok {
		t.Fatalf("install directory input not found")
	}
	tt.RightClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
	if !slices.Contains(tt.Menu(), "全选") || !tt.HasText("全选") {
		t.Fatalf("expected in-app Chinese context menu on install path input, menu=%q", tt.Menu())
	}
	tt.CloseMenu()
	tt.Frame()

	// Start install -> running app prompt -> confirm close -> install done.
	if err := tt.Click("立即安装"); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, s, tt, screenConfirmClose)
	if !tt.HasText("检测到 Jvideo 正在运行") {
		t.Fatalf("expected running-app prompt, texts=%q", tt.Texts())
	}
	if err := tt.Click("关闭 Jvideo 并继续"); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, s, tt, screenInstallDone)
	if !tt.HasText("Jvideo 安装完成") || !plat.regWritten {
		t.Fatalf("expected install complete, texts=%q reg=%v", tt.Texts(), plat.regWritten)
	}
	if err := tt.Click("立即启动 Jvideo"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !quitCalled || plat.launched != filepath.Join(dest, "Jvideo.exe") {
		t.Fatalf("expected launch & quit: quit=%v launched=%q", quitCalled, plat.launched)
	}
}

func TestUninstallerUI(t *testing.T) {
	dest := filepath.Join(t.TempDir(), "Jvideo")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "Jvideo.exe"), []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	plat := &stubPlatform{defaultDir: dest, existing: installer.ExistingInstall{Found: true, InstallDir: dest, Version: "0.2.0"}}
	s := newSetupApp(cliArgs{uninstall: true}, nil, plat)
	s.dark = false
	s.themePicked = true
	tt := ui.NewTester(s.view, winWidth, winHeight)

	if !tt.HasText("卸载 Jvideo") || !tt.HasText("确认卸载") {
		t.Fatalf("missing Chinese uninstall screen texts: %q", tt.Texts())
	}
	if err := tt.Click("确认卸载"); err != nil {
		t.Fatal(err)
	}
	waitScreen(t, s, tt, screenUninstallDone)
	if !tt.HasText("已卸载 Jvideo") || !plat.regDeleted {
		t.Fatalf("expected uninstall complete, texts=%q regDeleted=%v", tt.Texts(), plat.regDeleted)
	}
}
