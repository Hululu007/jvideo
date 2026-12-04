//go:build windows

package installer

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsPlatformCreateShortcutCOM(t *testing.T) {
	dir := t.TempDir()
	targetExe := filepath.Join(dir, ExeName)
	if err := os.WriteFile(targetExe, []byte("MZ"), 0o644); err != nil {
		t.Fatal(err)
	}
	lnkPath := filepath.Join(dir, "shortcuts", "Jvideo.lnk")

	p := windowsPlatform{}
	if err := p.CreateShortcut(lnkPath, targetExe, dir, targetExe+",0", "Jvideo 桌面客户端"); err != nil {
		t.Fatalf("CreateShortcut: %v", err)
	}
	data, err := os.ReadFile(lnkPath)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", lnkPath, err)
	}
	// Windows Shell Link binary format (.lnk) starts with HeaderSize = 0x0000004C
	// followed by LinkCLSID 00021401-0000-0000-C000-000000000046.
	wantMagic := []byte{0x4C, 0x00, 0x00, 0x00, 0x01, 0x14, 0x02, 0x00}
	if !bytes.HasPrefix(data, wantMagic) {
		t.Fatalf("unexpected .lnk header: %x", data[:min(len(data), 16)])
	}
	if err := p.RemoveShortcut(lnkPath); err != nil {
		t.Fatalf("RemoveShortcut: %v", err)
	}
}

func TestWindowsPlatformHasRunningAppMiss(t *testing.T) {
	p := windowsPlatform{}
	running, err := p.HasRunningApp(t.TempDir())
	if err != nil {
		t.Fatalf("HasRunningApp: %v", err)
	}
	if running {
		t.Fatal("expected false for empty temp dir")
	}
}

func TestParseIconLocation(t *testing.T) {
	cases := []struct {
		in, exe  string
		wantPath string
		wantIdx  int32
	}{
		{"", `C:\App\Jvideo.exe`, `C:\App\Jvideo.exe`, 0},
		{`C:\App\Jvideo.ico,0`, `C:\App\Jvideo.exe`, `C:\App\Jvideo.ico`, 0},
		{`C:\App\Jvideo.exe, 2`, `C:\App\Jvideo.exe`, `C:\App\Jvideo.exe`, 2},
		{`C:\App\my,dir\Jvideo.ico`, `C:\App\Jvideo.exe`, `C:\App\my,dir\Jvideo.ico`, 0},
	}
	for _, tc := range cases {
		gotPath, gotIdx := parseIconLocation(tc.in, tc.exe)
		if gotPath != tc.wantPath || gotIdx != tc.wantIdx {
			t.Errorf("parseIconLocation(%q) = (%q, %d), want (%q, %d)", tc.in, gotPath, gotIdx, tc.wantPath, tc.wantIdx)
		}
	}
}
