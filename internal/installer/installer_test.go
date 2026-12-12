package installer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

type fakePlatform struct {
	defaultDir     string
	existing       ExistingInstall
	freeSpace      uint64
	running        bool
	closedRunning  bool
	desktopPath    string
	startMenuPath  string
	shortcuts      map[string]string
	shortcutIcons  map[string]string
	regWritten     bool
	regIcon        string
	regDeleted     bool
	loginDeleted   bool
	userDataWiped  bool
	selfDeleteDir  string
	refreshedPaths []string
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
func (f *fakePlatform) CreateShortcut(lnkPath, targetExe, _, iconLocation, _ string) error {
	if f.shortcuts == nil {
		f.shortcuts = map[string]string{}
	}
	if f.shortcutIcons == nil {
		f.shortcutIcons = map[string]string{}
	}
	f.shortcuts[lnkPath] = targetExe
	f.shortcutIcons[lnkPath] = iconLocation
	return nil
}
func (f *fakePlatform) RemoveShortcut(lnkPath string) error {
	delete(f.shortcuts, lnkPath)
	delete(f.shortcutIcons, lnkPath)
	return nil
}
func (f *fakePlatform) DesktopShortcutPath() string {
	if f.desktopPath != "" {
		return f.desktopPath
	}
	return "/fake/Desktop/Jvideo.lnk"
}
func (f *fakePlatform) StartMenuShortcutPath() string {
	if f.startMenuPath != "" {
		return f.startMenuPath
	}
	return "/fake/StartMenu/Jvideo.lnk"
}
func (f *fakePlatform) WriteUninstallRegistry(_ Metadata, _, iconLocation string) error {
	f.regWritten = true
	f.regIcon = iconLocation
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
func (f *fakePlatform) RefreshShellIcons(paths ...string) {
	f.refreshedPaths = append(f.refreshedPaths, paths...)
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
	for _, name := range []string{"personal.txt", "resources/personal.txt"} {
		if err := os.WriteFile(filepath.Join(finalDir, name), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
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
	for _, name := range []string{"personal.txt", "resources/personal.txt"} {
		if _, err := os.Stat(filepath.Join(finalDir, name)); err != nil {
			t.Fatalf("unrelated file %s should stay untouched: %v", name, err)
		}
	}
	for _, name := range []string{ExeName, UninstallExeName, "resources/icon.png"} {
		if _, err := os.Stat(filepath.Join(finalDir, name)); !os.IsNotExist(err) {
			t.Fatalf("installed file %s should be removed, stat error = %v", name, err)
		}
	}
}

// 删除用户数据 removes 便携数据模式's data (#479) through the real Uninstall:
// only the folders Jvideo names, with or without portable.flag, never what
// else is in data/, and nothing at all without the choice. A file it cannot
// remove fails the uninstall before the app's files go, so a retry works.
func TestUninstallRemovesPortableDataOnlyWithUserData(t *testing.T) {
	setup := func(t *testing.T, extra ...string) string {
		t.Helper()
		dir := t.TempDir()
		names := append([]string{ExeName, UninstallExeName,
			"data/config/Jvideo/settings.json", "data/cache/Jvideo/WebView2/x",
			"data/config/other-app.json", "data/other/keep.txt"}, extra...)
		for _, name := range names {
			p := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	exists := func(dir, name string) bool {
		_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(name)))
		return err == nil
	}
	uninstall := func(dir string, removeData bool) error {
		plat := &fakePlatform{existing: ExistingInstall{Found: true, InstallDir: dir}}
		return Uninstall(t.Context(), plat, UninstallOptions{InstallDir: dir, RemoveUserData: removeData}, nil)
	}
	unrelated := []string{"data/config/other-app.json", "data/other/keep.txt"}

	t.Run("not chosen", func(t *testing.T) {
		dir := setup(t, "portable.flag")
		if err := uninstall(dir, false); err != nil {
			t.Fatal(err)
		}
		for _, name := range append([]string{"portable.flag", "data/config/Jvideo/settings.json", "data/cache/Jvideo/WebView2/x"}, unrelated...) {
			if !exists(dir, name) {
				t.Fatalf("without 删除用户数据 %s should stay", name)
			}
		}
	})
	t.Run("chosen", func(t *testing.T) {
		dir := setup(t, "portable.flag")
		if err := uninstall(dir, true); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"portable.flag", "data/config/Jvideo", "data/cache/Jvideo", "data/cache"} {
			if exists(dir, name) {
				t.Fatalf("with 删除用户数据 %s should be removed", name)
			}
		}
		for _, name := range unrelated {
			if !exists(dir, name) {
				t.Fatalf("%s is not Jvideo's and should stay", name)
			}
		}
	})
	t.Run("portable mode off before", func(t *testing.T) {
		dir := setup(t) // no portable.flag: turned off, its data left behind
		if err := uninstall(dir, true); err != nil {
			t.Fatal(err)
		}
		if exists(dir, "data/config/Jvideo") || exists(dir, "data/cache/Jvideo") {
			t.Fatal("Jvideo's portable data should go without the flag too")
		}
		for _, name := range unrelated {
			if !exists(dir, name) {
				t.Fatalf("%s is not Jvideo's and should stay", name)
			}
		}
	})
	t.Run("no Jvideo data, a data folder of its own", func(t *testing.T) {
		dir := t.TempDir()
		for _, name := range []string{ExeName, UninstallExeName, "data/config/other-app.json"} {
			p := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := uninstall(dir, true); err != nil {
			t.Fatal(err)
		}
		if !exists(dir, "data/config/other-app.json") {
			t.Fatal("an unrelated data/config must stay")
		}
	})
	t.Run("partial failure then retry", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs folder permissions that hold files")
		}
		dir := setup(t, "portable.flag", "data/config/Jvideo/held/file")
		held := filepath.Join(dir, "data", "config", "Jvideo", "held")
		if err := os.Chmod(held, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(held, 0o755) })
		if err := uninstall(dir, true); err == nil {
			t.Fatal("a held file should fail the uninstall")
		}
		if !exists(dir, ExeName) || !exists(dir, "portable.flag") {
			t.Fatal("a failed portable cleanup must leave the app installed for a retry")
		}
		if err := os.Chmod(held, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := uninstall(dir, true); err != nil {
			t.Fatalf("retry: %v", err)
		}
		if exists(dir, "portable.flag") || exists(dir, "data/config/Jvideo") || exists(dir, ExeName) {
			t.Fatal("retry should finish the uninstall")
		}
		for _, name := range unrelated {
			if !exists(dir, name) {
				t.Fatalf("%s is not Jvideo's and should stay", name)
			}
		}
	})
	t.Run("symlinked portable parent stays untouched", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("creating symlinks requires elevated privilege on Windows")
		}
		outside := t.TempDir()
		outFile := filepath.Join(outside, "Jvideo", "keep.txt")
		if err := os.MkdirAll(filepath.Dir(outFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(outFile, []byte("keep"), 0o600); err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		for _, name := range []string{ExeName, UninstallExeName, "portable.flag", "data/cache/Jvideo/web.dat"} {
			p := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("fixture"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink(outside, filepath.Join(dir, "data", "config")); err != nil {
			t.Fatal(err)
		}
		if err := uninstall(dir, true); err != nil {
			t.Fatalf("uninstall with symlinked data/config: %v", err)
		}
		if _, err := os.Stat(outFile); err != nil {
			t.Fatalf("external target of symlinked data/config was deleted: %v", err)
		}
		if exists(dir, "data/cache/Jvideo") || exists(dir, ExeName) {
			t.Fatal("real Jvideo files inside install root should still be removed")
		}
	})
}

func TestUninstallLegacyInstallationKeepsUnlistedFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{ExeName, UninstallExeName, ".mygo-files", "icon.svg", "personal.txt", "jvideo-icon-personal.ico"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plat := &fakePlatform{existing: ExistingInstall{Found: true, InstallDir: dir}}
	if err := Uninstall(t.Context(), plat, UninstallOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{ExeName, UninstallExeName, ".mygo-files", "icon.svg"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatalf("legacy file %s should be removed, stat error = %v", name, err)
		}
	}
	for _, name := range []string{"personal.txt", "jvideo-icon-personal.ico"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("unrelated file %s should stay untouched: %v", name, err)
		}
	}
}

func TestUninstallProtectsOtherDirectoriesAndRegistration(t *testing.T) {
	registeredDir := t.TempDir()
	plat := &fakePlatform{existing: ExistingInstall{Found: true, InstallDir: registeredDir}}
	otherDir := t.TempDir()
	uninstaller := filepath.Join(otherDir, UninstallExeName)
	if err := os.WriteFile(uninstaller, []byte("another app's uninstaller"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := UninstallOptions{InstallDir: otherDir, RemoveUserData: true}
	if err := Uninstall(t.Context(), plat, opts, nil); err == nil {
		t.Fatal("expected uninstall to reject a directory with no Jvideo files")
	}
	if _, err := os.Stat(uninstaller); err != nil {
		t.Fatalf("uninstall touched another app's file: %v", err)
	}
	if plat.selfDeleteDir != "" || plat.regDeleted || plat.loginDeleted || plat.userDataWiped {
		t.Fatal("invalid target caused uninstall side effects")
	}

	// An older Jvideo copy can remove its own files without touching the
	// registration and shared user data of the active installation.
	if err := os.WriteFile(filepath.Join(otherDir, ExeName), []byte("Jvideo fixture"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Uninstall(t.Context(), plat, opts, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(otherDir, ExeName)); !os.IsNotExist(err) {
		t.Fatalf("expected old Jvideo executable to be removed, got %v", err)
	}
	if plat.regDeleted || plat.loginDeleted || plat.userDataWiped {
		t.Fatal("uninstall of old copy affected registered installation")
	}
}

func TestInstallUninstallRecoversFromFailedUpgradeAndCorruptList(t *testing.T) {
	tmp := t.TempDir()
	stage := filepath.Join(tmp, "stage")
	if err := os.MkdirAll(filepath.Join(stage, "lib"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{ExeName, "lib/new.dll"} {
		if err := os.WriteFile(filepath.Join(stage, name), []byte("payload"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	payload, meta, err := PackPayload(stage, Metadata{Version: "0.2.1"})
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(tmp, "stub.exe")
	if err := os.WriteFile(stub, []byte("stub"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundlePath := filepath.Join(tmp, "setup.exe")
	if err := AppendBundle(stub, bundlePath, payload, meta); err != nil {
		t.Fatal(err)
	}
	bundle, err := OpenBundle(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(tmp, AppName)
	if err := os.MkdirAll(filepath.Join(dir, UninstallExeName), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{ExeName, installedFileList, "personal.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	plat := &fakePlatform{existing: ExistingInstall{Found: true, InstallDir: dir}}
	if _, err := Install(t.Context(), bundle, plat, InstallOptions{InstallDir: dir}, nil); err == nil || !strings.Contains(err.Error(), "写入卸载程序失败") {
		t.Fatalf("expected upgrade to reach the uninstaller write before failing, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "lib/new.dll")); err != nil {
		t.Fatalf("new file was not extracted before the failure: %v", err)
	}
	if err := Uninstall(t.Context(), plat, UninstallOptions{}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "lib/new.dll")); !os.IsNotExist(err) {
		t.Fatalf("failed upgrade's new file should be removed, stat error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "personal.txt")); err != nil {
		t.Fatalf("unrelated file should stay untouched: %v", err)
	}
}

func TestUninstallKeepsFilesWhenInstalledDirectoryWasReplaced(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	personal := filepath.Join(outside, "personal.txt")
	if err := os.WriteFile(personal, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, "lib")); err != nil {
		t.Skipf("cannot make a directory link: %v", err)
	}
	for name, contents := range map[string]string{installedFileList: `["lib/personal.txt","Jvideo.exe"]`, ExeName: "payload"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Uninstall(t.Context(), &fakePlatform{}, UninstallOptions{InstallDir: dir}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(personal); err != nil {
		t.Fatalf("uninstall touched file outside the install directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, ExeName)); !os.IsNotExist(err) {
		t.Fatalf("uninstall should continue after skipping the replaced directory, stat error = %v", err)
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

func makeTestIconPNG(t *testing.T, col color.RGBA) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 64, 64))
	for y := 4; y < 60; y++ {
		for x := 4; x < 60; x++ {
			img.Set(x, y, col)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestBuildWinICO(t *testing.T) {
	ico, err := BuildWinICO(makeTestIconPNG(t, color.RGBA{R: 235, G: 68, B: 42, A: 255}))
	if err != nil {
		t.Fatalf("BuildWinICO: %v", err)
	}
	if len(ico) < 6+16*len(winIconSizes) {
		t.Fatalf("ico too short: %d", len(ico))
	}
	if binary.LittleEndian.Uint16(ico[0:2]) != 0 || binary.LittleEndian.Uint16(ico[2:4]) != 1 {
		t.Fatalf("invalid ICO header: %x", ico[:6])
	}
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	if count != len(winIconSizes) {
		t.Fatalf("entry count = %d, want %d", count, len(winIconSizes))
	}
	for i, sz := range winIconSizes {
		ent := ico[6+16*i : 6+16*(i+1)]
		wantDim := byte(sz)
		if sz >= 256 {
			wantDim = 0
		}
		if ent[0] != wantDim || ent[1] != wantDim {
			t.Fatalf("entry %d dims = (%d,%d), want %d", i, ent[0], ent[1], wantDim)
		}
		bytesInRes := binary.LittleEndian.Uint32(ent[8:12])
		offset := binary.LittleEndian.Uint32(ent[12:16])
		if int(offset+bytesInRes) > len(ico) {
			t.Fatalf("entry %d out of bounds: offset=%d len=%d total=%d", i, offset, bytesInRes, len(ico))
		}
		payload := ico[offset : offset+bytesInRes]
		if sz >= 256 {
			if !bytes.HasPrefix(payload, []byte("\x89PNG\r\n\x1a\n")) {
				t.Fatalf("256px entry should be PNG")
			}
		} else {
			if binary.LittleEndian.Uint32(payload[0:4]) != 40 {
				t.Fatalf("%dpx entry should start with BITMAPINFOHEADER (40)", sz)
			}
			if int(binary.LittleEndian.Uint32(payload[8:12])) != sz*2 {
				t.Fatalf("%dpx DIB height should be %d", sz, sz*2)
			}
		}
	}
}

func TestInstallRotatesVersionedIconAndRefreshesShell(t *testing.T) {
	tmp := t.TempDir()
	buildBundle := func(name string, col color.RGBA) *Bundle {
		stage := filepath.Join(tmp, "stage-"+name)
		if err := os.MkdirAll(stage, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "Jvideo.exe"), []byte("exe-"+name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "icon.png"), makeTestIconPNG(t, col), 0o644); err != nil {
			t.Fatal(err)
		}
		payload, meta, err := PackPayload(stage, Metadata{Version: name, Arch: "amd64"})
		if err != nil {
			t.Fatal(err)
		}
		stub := filepath.Join(tmp, "stub-"+name+".exe")
		if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(tmp, "setup-"+name+".exe")
		if err := AppendBundle(stub, out, payload, meta); err != nil {
			t.Fatal(err)
		}
		b, err := OpenBundle(out)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	dest := filepath.Join(tmp, "Jvideo")
	desktopLnk := filepath.Join(tmp, "Desktop", "Jvideo.lnk")
	startLnk := filepath.Join(tmp, "StartMenu", "Jvideo.lnk")
	plat := &fakePlatform{
		defaultDir:    dest,
		desktopPath:   desktopLnk,
		startMenuPath: startLnk,
	}

	// First install with v1 icon.
	b1 := buildBundle("0.1.0", color.RGBA{R: 20, G: 20, B: 20, A: 255})
	if _, err := Install(context.Background(), b1, plat, InstallOptions{
		InstallDir:        dest,
		DesktopShortcut:   true,
		StartMenuShortcut: true,
	}, nil); err != nil {
		t.Fatalf("Install v1: %v", err)
	}
	icon1 := plat.shortcutIcons[desktopLnk]
	if !strings.HasSuffix(icon1, ".ico,0") || !strings.Contains(icon1, versionedIconPrefix) {
		t.Fatalf("expected versioned .ico iconLocation, got %q", icon1)
	}
	if plat.regIcon != icon1 || plat.shortcutIcons[startLnk] != icon1 {
		t.Fatalf("inconsistent icon locations: reg=%q start=%q desktop=%q", plat.regIcon, plat.shortcutIcons[startLnk], icon1)
	}
	if len(plat.refreshedPaths) == 0 {
		t.Fatalf("expected RefreshShellIcons to be called")
	}
	ico1File := strings.TrimSuffix(icon1, ",0")
	if _, err := os.Stat(ico1File); err != nil {
		t.Fatalf("v1 ico file missing: %v", err)
	}

	// Simulate existing desktop shortcut on disk during a silent upgrade (DesktopShortcut=false).
	if err := os.MkdirAll(filepath.Dir(desktopLnk), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(desktopLnk, []byte("old-lnk"), 0o644); err != nil {
		t.Fatal(err)
	}
	plat.refreshedPaths = nil

	// Second install with v2 icon must produce a different .ico path, delete v1 .ico,
	// and refresh the existing desktop shortcut even when DesktopShortcut=false.
	b2 := buildBundle("0.2.0", color.RGBA{R: 235, G: 68, B: 42, A: 255})
	if _, err := Install(context.Background(), b2, plat, InstallOptions{
		InstallDir:        dest,
		DesktopShortcut:   false,
		StartMenuShortcut: true,
	}, nil); err != nil {
		t.Fatalf("Install v2: %v", err)
	}
	icon2 := plat.shortcutIcons[desktopLnk]
	if icon2 == "" || icon2 == icon1 {
		t.Fatalf("expected new versioned .ico on upgrade, icon1=%q icon2=%q", icon1, icon2)
	}
	if _, err := os.Stat(ico1File); !os.IsNotExist(err) {
		t.Fatalf("stale v1 ico should be removed, stat err=%v", err)
	}
	if _, err := os.Stat(strings.TrimSuffix(icon2, ",0")); err != nil {
		t.Fatalf("v2 ico file missing: %v", err)
	}
	if len(plat.refreshedPaths) == 0 {
		t.Fatalf("expected RefreshShellIcons on upgrade")
	}
}

func TestShippedAppIconsFillRatio(t *testing.T) {
	iconPath := filepath.Join("..", "..", "resources", "icon.png")
	raw, err := os.ReadFile(iconPath)
	if err != nil {
		t.Fatalf("read %s: %v", iconPath, err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("decode %s: %v", iconPath, err)
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w != h || w < 256 {
		t.Fatalf("unexpected icon dimensions: %dx%d", w, h)
	}

	minX, minY, maxX, maxY := w, h, -1, -1
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			_, _, _, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			if a>>8 > 20 {
				if x < minX {
					minX = x
				}
				if x > maxX {
					maxX = x
				}
				if y < minY {
					minY = y
				}
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	fillX := float64(maxX-minX+1) / float64(w)
	fillY := float64(maxY-minY+1) / float64(h)
	if fillX < 0.92 || fillX > 0.96 || fillY < 0.92 || fillY > 0.96 {
		t.Fatalf("Windows desktop icon fill ratio = (%.4f, %.4f), want [0.92, 0.96] (~93.75%%)", fillX, fillY)
	}

	if _, err := BuildWinICO(raw); err != nil {
		t.Fatalf("BuildWinICO(resources/icon.png): %v", err)
	}

	icnsPath := filepath.Join("..", "..", "resources", "icon-macos.icns")
	icns, err := os.ReadFile(icnsPath)
	if err != nil {
		t.Fatalf("read %s: %v", icnsPath, err)
	}
	if !bytes.HasPrefix(icns, []byte("icns")) {
		t.Fatalf("invalid macOS icns header in %s", icnsPath)
	}
}

type webView2TrackingPlatform struct {
	fakePlatform
	wv2Calls int
}

func (p *webView2TrackingPlatform) EnsureWebView2Runtime(_ context.Context, _ func(string)) error {
	p.wv2Calls++
	return nil
}

func TestFeatureSelectionPersistenceAndWebView2Gating(t *testing.T) {
	tmp := t.TempDir()
	stage := filepath.Join(tmp, "stage")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, ExeName), []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload, meta, err := PackPayload(stage, Metadata{Version: "0.2.3", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(tmp, "stub.exe")
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	setupPath := filepath.Join(tmp, "setup.exe")
	if err := AppendBundle(stub, setupPath, payload, meta); err != nil {
		t.Fatal(err)
	}
	bundle, err := OpenBundle(setupPath)
	if err != nil {
		t.Fatal(err)
	}

	settingsPath := filepath.Join(tmp, "config", "settings.json")
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-populate unrelated settings that must be preserved.
	if err := os.WriteFile(settingsPath, []byte(`{"theme":"dark","volume":0.6,"mode":"douyin"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(tmp, AppName)
	plat := &webView2TrackingPlatform{fakePlatform: fakePlatform{defaultDir: dest}}

	// 1. Install only Bilibili + NetEase: must skip WebView2, write enabledModes,
	//    update mode away from disabled Douyin, and keep theme/volume intact.
	if _, err := Install(context.Background(), bundle, plat, InstallOptions{
		InstallDir:   dest,
		EnabledModes: []string{"netease", "bili"},
		SettingsPath: settingsPath,
	}, nil); err != nil {
		t.Fatalf("Install without Douyin: %v", err)
	}
	if plat.wv2Calls != 0 {
		t.Fatalf("EnsureWebView2Runtime called %d times without Douyin, want 0", plat.wv2Calls)
	}
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["theme"] != "dark" || doc["volume"] != 0.6 {
		t.Fatalf("existing settings lost: %s", raw)
	}
	if doc["mode"] != FeatureBili {
		t.Fatalf("mode = %v, want %q", doc["mode"], FeatureBili)
	}
	gotModes, ok := ReadEnabledModes(settingsPath)
	if !ok || !slices.Equal(gotModes, []string{FeatureBili, FeatureNetease}) {
		t.Fatalf("ReadEnabledModes = %v (ok=%v), want [bilibili netease]", gotModes, ok)
	}

	// 2. Silent upgrade (empty EnabledModes): must preserve saved enabledModes
	//    and still skip WebView2 because Douyin is not enabled.
	if _, err := Install(context.Background(), bundle, plat, InstallOptions{
		InstallDir:   dest,
		SettingsPath: settingsPath,
	}, nil); err != nil {
		t.Fatalf("Silent upgrade: %v", err)
	}
	if plat.wv2Calls != 0 {
		t.Fatalf("silent upgrade without Douyin triggered WebView2 (%d calls)", plat.wv2Calls)
	}
	gotModes, ok = ReadEnabledModes(settingsPath)
	if !ok || !slices.Equal(gotModes, []string{FeatureBili, FeatureNetease}) {
		t.Fatalf("silent upgrade altered enabledModes: %v", gotModes)
	}

	// 3. Re-install adding Douyin: must invoke WebView2 ensurer and keep current mode (bilibili).
	if _, err := Install(context.Background(), bundle, plat, InstallOptions{
		InstallDir:   dest,
		EnabledModes: []string{FeatureDouyin, FeatureBili},
		SettingsPath: settingsPath,
	}, nil); err != nil {
		t.Fatalf("Install with Douyin: %v", err)
	}
	if plat.wv2Calls != 1 {
		t.Fatalf("EnsureWebView2Runtime calls = %d, want 1", plat.wv2Calls)
	}
	raw, _ = os.ReadFile(settingsPath)
	doc = map[string]any{}
	_ = json.Unmarshal(raw, &doc)
	if doc["mode"] != FeatureBili {
		t.Fatalf("existing still-enabled mode should be kept, got %v", doc["mode"])
	}
}

type mockResourcePlatform struct {
	fakePlatform
	installed map[string]bool
	failErr   map[string]error
	ensured   []string
}

func (p *mockResourcePlatform) CheckResource(id string) bool {
	return p.installed[id]
}

func (p *mockResourcePlatform) EnsureResource(_ context.Context, id string, _ func(string)) (bool, error) {
	p.ensured = append(p.ensured, id)
	if p.installed[id] {
		return true, nil
	}
	if err := p.failErr[id]; err != nil {
		return false, err
	}
	if p.installed == nil {
		p.installed = map[string]bool{}
	}
	p.installed[id] = true
	return false, nil
}

func TestRequiredResourcesAndInstallerResourceManager(t *testing.T) {
	if reqs := RequiredResources([]string{FeatureNetease}); len(reqs) != 0 {
		t.Fatalf("NetEase alone should require 0 resources, got %+v", reqs)
	}
	hgReqs := RequiredResources([]string{FeatureHongguo})
	if len(hgReqs) != 1 || hgReqs[0].ID != ResourceHEVC || !hgReqs[0].Required {
		t.Fatalf("Hongguo resources = %+v, want required HEVC only", hgReqs)
	}
	dyReqs := RequiredResources([]string{FeatureDouyin})
	if len(dyReqs) != 2 || dyReqs[0].ID != ResourceWebView2 || !dyReqs[0].Required || dyReqs[1].ID != ResourceHEVC || dyReqs[1].Required {
		t.Fatalf("Douyin resources = %+v, want required WebView2 + recommended HEVC", dyReqs)
	}

	tmp := t.TempDir()
	stage := filepath.Join(tmp, "stage")
	if err := os.MkdirAll(stage, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, ExeName), []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	payload, meta, err := PackPayload(stage, Metadata{Version: "0.2.3", Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(tmp, "stub.exe")
	if err := os.WriteFile(stub, []byte("stub"), 0o755); err != nil {
		t.Fatal(err)
	}
	setupPath := filepath.Join(tmp, "setup.exe")
	if err := AppendBundle(stub, setupPath, payload, meta); err != nil {
		t.Fatal(err)
	}
	bundle, err := OpenBundle(setupPath)
	if err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(tmp, AppName)
	settingsPath := filepath.Join(tmp, "settings.json")

	// 1. NetEase-only install must skip all resource installs.
	plat := &mockResourcePlatform{fakePlatform: fakePlatform{defaultDir: dest}, installed: map[string]bool{}}
	var outcomes []ResourceInstallOutcome
	if _, err := Install(context.Background(), bundle, plat, InstallOptions{
		InstallDir:       dest,
		EnabledModes:     []string{FeatureNetease},
		SettingsPath:     settingsPath,
		OnResourceResult: func(o ResourceInstallOutcome) { outcomes = append(outcomes, o) },
	}, nil); err != nil {
		t.Fatalf("NetEase install: %v", err)
	}
	if len(plat.ensured) != 0 || len(outcomes) != 0 {
		t.Fatalf("NetEase install ensured %v outcomes=%+v, want none", plat.ensured, outcomes)
	}

	// 2. Douyin + Hongguo with HEVC failure: main install succeeds, WebView2 installs, HEVC reports error cleanly.
	plat2 := &mockResourcePlatform{
		fakePlatform: fakePlatform{defaultDir: dest},
		installed:    map[string]bool{},
		failErr:      map[string]error{ResourceHEVC: errors.New("offline")},
	}
	outcomes = nil
	if _, err := Install(context.Background(), bundle, plat2, InstallOptions{
		InstallDir:       dest,
		EnabledModes:     []string{FeatureDouyin, FeatureHongguo},
		SettingsPath:     settingsPath,
		OnResourceResult: func(o ResourceInstallOutcome) { outcomes = append(outcomes, o) },
	}, nil); err != nil {
		t.Fatalf("Douyin+Hongguo install should remain non-fatal on resource error: %v", err)
	}
	if !slices.Equal(plat2.ensured, []string{ResourceWebView2, ResourceHEVC}) {
		t.Fatalf("ensured = %v, want [webview2 hevc]", plat2.ensured)
	}
	if len(outcomes) != 2 || !outcomes[0].Installed || outcomes[0].Err != "" || outcomes[1].Installed || outcomes[1].Err != "offline" {
		t.Fatalf("unexpected outcomes: %+v", outcomes)
	}

	// 3. SkipResources (used by silent in-place upgrades) must skip EnsureResources completely.
	plat3 := &mockResourcePlatform{
		fakePlatform: fakePlatform{defaultDir: dest},
		installed:    map[string]bool{},
	}
	outcomes = nil
	if _, err := Install(context.Background(), bundle, plat3, InstallOptions{
		InstallDir:       dest,
		EnabledModes:     []string{FeatureDouyin, FeatureHongguo},
		SettingsPath:     settingsPath,
		SkipResources:    true,
		OnResourceResult: func(o ResourceInstallOutcome) { outcomes = append(outcomes, o) },
	}, nil); err != nil {
		t.Fatalf("SkipResources install failed: %v", err)
	}
	if len(plat3.ensured) != 0 || len(outcomes) != 0 {
		t.Fatalf("SkipResources should skip EnsureResources, got ensured=%v outcomes=%+v", plat3.ensured, outcomes)
	}
}

// A settings file the installer creates states the new-install 弹幕保存格式;
// one it merges into keeps whatever it had, field or no field (#473).
func TestWriteEnabledModesDanmakuFormatOnlyForNewFiles(t *testing.T) {
	dir := t.TempDir()
	read := func(p string) map[string]any {
		t.Helper()
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		doc := map[string]any{}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}

	fresh := filepath.Join(dir, "new", "settings.json")
	if err := WriteEnabledModes(fresh, []string{"bili"}); err != nil {
		t.Fatal(err)
	}
	if got := read(fresh)["downloadDanmakuFormat"]; got != NewInstallDanmakuFormat {
		t.Fatalf("new file: downloadDanmakuFormat = %v", got)
	}

	old := filepath.Join(dir, "old.json")
	if err := os.WriteFile(old, []byte(`{"volume":0.5}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteEnabledModes(old, []string{"douyin"}); err != nil {
		t.Fatal(err)
	}
	if _, ok := read(old)["downloadDanmakuFormat"]; ok {
		t.Fatal("merging into an existing file added downloadDanmakuFormat")
	}

	chosen := filepath.Join(dir, "chosen.json")
	if err := os.WriteFile(chosen, []byte(`{"downloadDanmakuFormat":"xml"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteEnabledModes(chosen, []string{"douyin"}); err != nil {
		t.Fatal(err)
	}
	if got := read(chosen)["downloadDanmakuFormat"]; got != "xml" {
		t.Fatalf("existing choice overwritten: %v", got)
	}
}

func TestUnrecoverablePreferencesStopBeforeInstall(t *testing.T) {
	tmp := t.TempDir()
	path := filepath.Join(tmp, "settings.json")
	for _, p := range []string{path, path + ".bak"} {
		if err := os.WriteFile(p, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	dest := filepath.Join(tmp, "Jvideo")
	plat := &fakePlatform{defaultDir: dest}
	_, err := Install(context.Background(), &Bundle{}, plat, InstallOptions{SettingsPath: path, EnabledModes: []string{"douyin"}}, nil)
	if err == nil || !strings.Contains(err.Error(), "设置") || plat.regWritten {
		t.Fatalf("expected preflight error, got %v", err)
	}
	if err := WriteEnabledModes(path, []string{"bili"}); err == nil {
		t.Fatal("overwrote broken file")
	}
	for _, p := range []string{path, path + ".bak"} {
		if b, err := os.ReadFile(p); err != nil || string(b) != "{" {
			t.Fatal("changed damaged data")
		}
	}
}
