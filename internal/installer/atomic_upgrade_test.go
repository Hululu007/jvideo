package installer

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func buildTestBundleWithFiles(t *testing.T, files map[string][]byte, version string) (*Bundle, string) {
	t.Helper()
	tmp := t.TempDir()
	stage := filepath.Join(tmp, "stage")
	for rel, data := range files {
		full := filepath.Join(stage, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	payload, meta, err := PackPayload(stage, Metadata{Version: version, Arch: "amd64"})
	if err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(tmp, "stub.exe")
	if err := os.WriteFile(stub, []byte("stub-executable-bytes"), 0o755); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(tmp, "setup.exe")
	if err := AppendBundle(stub, out, payload, meta); err != nil {
		t.Fatal(err)
	}
	b, err := OpenBundle(out)
	if err != nil {
		t.Fatal(err)
	}
	return b, out
}

func TestInstallCorruptPayloadPreservesExistingExe(t *testing.T) {
	b, exePath := buildTestBundleWithFiles(t, map[string][]byte{
		ExeName:     []byte("new-version-binary"),
		"extra.dat": bytes.Repeat([]byte("A"), 4096),
	}, "0.3.0")

	// Corrupt payload bytes in place while keeping footer/meta readable.
	raw, err := os.ReadFile(exePath)
	if err != nil {
		t.Fatal(err)
	}
	corruptOffset := b.PayloadOffset + b.PayloadSize/2
	raw[corruptOffset] ^= 0xFF
	raw[corruptOffset+1] ^= 0xAA
	if err := os.WriteFile(exePath, raw, 0o755); err != nil {
		t.Fatal(err)
	}

	dest := filepath.Join(t.TempDir(), "Jvideo")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	oldBytes := []byte("old-working-jvideo-v0.2.0")
	if err := os.WriteFile(filepath.Join(dest, ExeName), oldBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	plat := &fakePlatform{defaultDir: dest, freeSpace: 10 << 30}
	_, err = Install(context.Background(), b, plat, InstallOptions{
		InstallDir:        dest,
		ForceCloseRunning: true,
	}, nil)
	if err == nil {
		t.Fatalf("expected corrupt payload install to fail")
	}

	got, readErr := os.ReadFile(filepath.Join(dest, ExeName))
	if readErr != nil {
		t.Fatalf("existing Jvideo.exe missing after failed upgrade: %v", readErr)
	}
	if !bytes.Equal(got, oldBytes) {
		t.Fatalf("existing Jvideo.exe was modified: got %q, want %q", got, oldBytes)
	}

	entries, err := os.ReadDir(dest)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".jvideo-stage-") || strings.HasPrefix(e.Name(), ".jvideo-backup-") {
			t.Fatalf("leftover temporary dir %q after failed install", e.Name())
		}
	}
}

func TestInstallCommitRollbackOnSwapFailure(t *testing.T) {
	// Jvideo.exe sorts before zsub/blocked.dll so Jvideo.exe gets swapped first,
	// then committing zsub/blocked.dll fails because zsub is a regular file.
	b, _ := buildTestBundleWithFiles(t, map[string][]byte{
		ExeName:            []byte("new-jvideo-v0.3.0"),
		"zsub/blocked.dll": []byte("new-dll"),
	}, "0.3.0")

	dest := filepath.Join(t.TempDir(), "Jvideo")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	oldBytes := []byte("old-jvideo-v0.2.0")
	if err := os.WriteFile(filepath.Join(dest, ExeName), oldBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "zsub"), []byte("blocker-file"), 0o644); err != nil {
		t.Fatal(err)
	}

	plat := &fakePlatform{defaultDir: dest, freeSpace: 10 << 30}
	_, err := Install(context.Background(), b, plat, InstallOptions{
		InstallDir:        dest,
		ForceCloseRunning: true,
	}, nil)
	if err == nil {
		t.Fatalf("expected install to fail when zsub is a file")
	}

	got, readErr := os.ReadFile(filepath.Join(dest, ExeName))
	if readErr != nil {
		t.Fatalf("read Jvideo.exe after rollback: %v", readErr)
	}
	if !bytes.Equal(got, oldBytes) {
		t.Fatalf("Jvideo.exe was not rolled back: got %q, want %q", got, oldBytes)
	}
}

func TestInstallRejectsInsufficientDiskSpace(t *testing.T) {
	b, _ := buildTestBundleWithFiles(t, map[string][]byte{
		ExeName: []byte("new-jvideo-v0.3.0"),
	}, "0.3.0")

	dest := filepath.Join(t.TempDir(), "Jvideo")
	if err := os.MkdirAll(dest, 0o755); err != nil {
		t.Fatal(err)
	}
	oldBytes := []byte("old-jvideo-v0.2.0")
	if err := os.WriteFile(filepath.Join(dest, ExeName), oldBytes, 0o755); err != nil {
		t.Fatal(err)
	}

	// Only 1 MiB available, far below the 16 MiB safety margin + payload size.
	plat := &fakePlatform{defaultDir: dest, freeSpace: 1 << 20}
	_, err := Install(context.Background(), b, plat, InstallOptions{
		InstallDir:        dest,
		ForceCloseRunning: true,
	}, nil)
	if err == nil || !strings.Contains(err.Error(), "磁盘剩余空间不足") {
		t.Fatalf("expected insufficient disk space error, got: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(dest, ExeName))
	if err != nil || !bytes.Equal(got, oldBytes) {
		t.Fatalf("existing exe changed on low-space abort: got=%q err=%v", got, err)
	}
}

func TestCloseAppMatchesExactExecutablePathWithoutPowerShell(t *testing.T) {
	src, err := os.ReadFile("platform_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if strings.Contains(text, "StartsWith($dir") {
		t.Fatalf("platform_windows.go must not match processes by directory prefix")
	}
	if !strings.Contains(text, "QueryFullProcessImageName") || !strings.Contains(text, "strings.EqualFold(exePath, absTarget)") {
		t.Fatalf("findRunningAppPIDs must match exact normalized executable path via QueryFullProcessImageName")
	}
	if strings.Contains(text, "runHiddenPowerShell") || strings.Contains(text, "WScript.Shell") {
		t.Fatalf("install/upgrade process detection and shortcut creation should use native Win32/COM without PowerShell")
	}
}
