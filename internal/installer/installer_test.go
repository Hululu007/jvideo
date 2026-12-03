package installer

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

type fakePlatform struct {
	defaultDir    string
	existing      ExistingInstall
	freeSpace     uint64
	running       bool
	closedRunning bool
	shortcuts     map[string]string
	regWritten    bool
	regDeleted    bool
	loginDeleted  bool
	userDataWiped bool
	selfDeleteDir string
}

func (f *fakePlatform) DefaultInstallDir() string        { return f.defaultDir }
func (f *fakePlatform) ExistingInstall() ExistingInstall { return f.existing }
func (f *fakePlatform) FreeDiskSpace(string) (uint64, error) {
	return f.freeSpace, nil
}
func (f *fakePlatform) HasRunningApp(string) (bool, error) { return f.running, nil }
func (f *fakePlatform) CloseRunningApp(string) error {
	f.closedRunning = true
	f.running = false
	return nil
}
func (f *fakePlatform) CreateShortcut(lnkPath, targetExe, _, _ string) error {
	if f.shortcuts == nil {
		f.shortcuts = map[string]string{}
	}
	f.shortcuts[lnkPath] = targetExe
	return nil
}
func (f *fakePlatform) RemoveShortcut(lnkPath string) error {
	delete(f.shortcuts, lnkPath)
	return nil
}
func (f *fakePlatform) DesktopShortcutPath() string   { return "/fake/Desktop/Jvideo.lnk" }
func (f *fakePlatform) StartMenuShortcutPath() string { return "/fake/StartMenu/Jvideo.lnk" }
func (f *fakePlatform) WriteUninstallRegistry(Metadata, string) error {
	f.regWritten = true
	return nil
}
func (f *fakePlatform) DeleteUninstallRegistry() error {
	f.regDeleted = true
	return nil
}
func (f *fakePlatform) DeleteLoginEntry() error {
	f.loginDeleted = true
	return nil
}
func (f *fakePlatform) RemoveUserDataDirs() error {
	f.userDataWiped = true
	return nil
}
func (f *fakePlatform) LaunchApp(string) error { return nil }
func (f *fakePlatform) ScheduleSelfDeleteDir(dir string) error {
	f.selfDeleteDir = dir
	return nil
}

func TestPackOpenInstallUninstallRoundTrip(t *testing.T) {
	tmp := t.TempDir()
	stage := filepath.Join(tmp, "stage")
	if err := os.MkdirAll(filepath.Join(stage, "resources"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "Jvideo.exe"), []byte("fake-pe-jvideo-binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "resources", "icon.png"), []byte("png-data"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Old setup executable inside stage must be ignored.
	if err := os.WriteFile(filepath.Join(stage, "jvideo-setup-0.1.0-amd64.exe"), []byte("ignore-me"), 0o755); err != nil {
		t.Fatal(err)
	}

	payload, meta, err := PackPayload(stage, Metadata{Version: "0.1.0", Arch: "amd64"})
	if err != nil {
		t.Fatalf("PackPayload: %v", err)
	}
	if meta.FileCount != 2 {
		t.Fatalf("FileCount = %d, want 2", meta.FileCount)
	}

	stubContent := []byte("MZ-FAKE-STUB-HEADER-1234567890")
	stubPath := filepath.Join(tmp, "stub.exe")
	if err := os.WriteFile(stubPath, stubContent, 0o755); err != nil {
		t.Fatal(err)
	}
	bundlePath := filepath.Join(tmp, "jvideo-setup-0.1.0-amd64.exe")
	if err := AppendBundle(stubPath, bundlePath, payload, meta); err != nil {
		t.Fatalf("AppendBundle: %v", err)
	}

	bundle, err := OpenBundle(bundlePath)
	if err != nil {
		t.Fatalf("OpenBundle: %v", err)
	}
	if bundle.StubSize != int64(len(stubContent)) {
		t.Fatalf("StubSize = %d, want %d", bundle.StubSize, len(stubContent))
	}
	if bundle.Meta.Version != "0.1.0" || bundle.Meta.FileCount != 2 {
		t.Fatalf("unexpected meta: %+v", bundle.Meta)
	}

	// Non-empty user-chosen folder should get OwnFolder /Jvideo suffix.
	chosen := filepath.Join(tmp, "Programs")
	if err := os.MkdirAll(chosen, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(chosen, "other.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	plat := &fakePlatform{defaultDir: filepath.Join(tmp, "default"), running: true}
	_, err = Install(context.Background(), bundle, plat, InstallOptions{
		InstallDir:        chosen,
		DesktopShortcut:   true,
		StartMenuShortcut: true,
	}, nil)
	if !errors.Is(err, ErrAppRunning) {
		t.Fatalf("expected ErrAppRunning, got %v", err)
	}

	finalDir, err := Install(context.Background(), bundle, plat, InstallOptions{
		InstallDir:        chosen,
		DesktopShortcut:   true,
		StartMenuShortcut: true,
		ForceCloseRunning: true,
	}, nil)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if finalDir != filepath.Join(chosen, AppName) {
		t.Fatalf("finalDir = %q, want %q", finalDir, filepath.Join(chosen, AppName))
	}
	if !plat.closedRunning || !plat.regWritten || len(plat.shortcuts) != 2 {
		t.Fatalf("unexpected platform state: %+v", plat)
	}

	gotExe, err := os.ReadFile(filepath.Join(finalDir, "Jvideo.exe"))
	if err != nil || string(gotExe) != "fake-pe-jvideo-binary" {
		t.Fatalf("installed exe mismatch: %q err=%v", gotExe, err)
	}
	gotStub, err := os.ReadFile(filepath.Join(finalDir, UninstallExeName))
	if err != nil || !bytes.Equal(gotStub, stubContent) {
		t.Fatalf("Uninstall.exe should equal stripped stub, got %q err=%v", gotStub, err)
	}
	// Uninstall.exe must NOT carry the payload.
	if _, err := OpenBundle(filepath.Join(finalDir, UninstallExeName)); !errors.Is(err, ErrNoPayload) {
		t.Fatalf("expected ErrNoPayload on Uninstall.exe, got %v", err)
	}

	// Uninstall flow.
	if err := Uninstall(context.Background(), plat, UninstallOptions{
		InstallDir:     finalDir,
		RemoveUserData: true,
	}, nil); err != nil {
		t.Fatalf("Uninstall: %v", err)
	}
	if !plat.regDeleted || !plat.loginDeleted || !plat.userDataWiped || plat.selfDeleteDir != finalDir || len(plat.shortcuts) != 0 {
		t.Fatalf("unexpected post-uninstall state: %+v", plat)
	}
	// Unrelated sibling file must remain untouched.
	if _, err := os.Stat(filepath.Join(chosen, "other.txt")); err != nil {
		t.Fatalf("unrelated file should stay untouched: %v", err)
	}
}

func TestBuildWinResSyso(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 0; y < 64; y++ {
		for x := 0; x < 64; x++ {
			img.Set(x, y, color.RGBA{R: 254, G: 44, B: 85, A: 255})
		}
	}
	var iconBuf bytes.Buffer
	if err := png.Encode(&iconBuf, img); err != nil {
		t.Fatal(err)
	}
	syso, err := BuildWinResSyso(WinResOptions{
		Arch:             "amd64",
		Version:          "0.1.0",
		OriginalFilename: "jvideo-setup-0.1.0-amd64.exe",
		IconPNG:          iconBuf.Bytes(),
	})
	if err != nil {
		t.Fatalf("BuildWinResSyso: %v", err)
	}
	if len(syso) < 256 || syso[0] != 0x64 || syso[1] != 0x86 {
		t.Fatalf("unexpected COFF header: len=%d first2=%x", len(syso), syso[:2])
	}
	if !bytes.Contains(syso, []byte("asInvoker")) {
		t.Fatalf("manifest missing asInvoker")
	}
}
