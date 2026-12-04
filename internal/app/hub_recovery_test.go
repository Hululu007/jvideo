package app

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"douyin/internal/hub"
)

func TestHubOpenLogCorruptBacksUpAndPersists(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	hubPath := filepath.Join(dir, "hub.json")
	const bad = `{corrupt hub json`
	if err := os.WriteFile(hubPath, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}

	a := &app{settingsFile: settingsPath}
	a.openHubLog()
	if a.hub == nil {
		t.Fatal("openHubLog left a.hub nil")
	}

	matches, err := filepath.Glob(hubPath + ".*.corrupt")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("expected 1 .corrupt backup, got %v", matches)
	}
	backupData, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(backupData) != bad {
		t.Fatalf("backup content=%q, want %q", backupData, bad)
	}

	// Recovered log must still persist to hub.json.
	a.hub.Record(hub.Item{Source: hub.Douyin, ID: "after-recover", Title: "ok"})
	if err := a.hub.Flush(); err != nil {
		t.Fatalf("Flush after recovery: %v", err)
	}
	reopened, err := hub.OpenLog(hubPath)
	if err != nil {
		t.Fatalf("reopen recovered hub.json: %v", err)
	}
	if got := reopened.Recent(10); len(got) != 1 || got[0].ID != "after-recover" {
		t.Fatalf("reopened recent=%+v, want after-recover", got)
	}
}

func TestHubOpenLogReadErrorDoesNotRename(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	hubPath := filepath.Join(dir, "hub.json")
	// Directory causes os.ReadFile to fail with a real read error, not JSON corruption.
	if err := os.MkdirAll(hubPath, 0o700); err != nil {
		t.Fatal(err)
	}

	a := &app{settingsFile: settingsPath}
	a.openHubLog()
	if a.hub == nil {
		t.Fatal("openHubLog left a.hub nil")
	}
	info, err := os.Stat(hubPath)
	if err != nil || !info.IsDir() {
		t.Fatalf("read error modified hub.json directory: err=%v", err)
	}
	matches, _ := filepath.Glob(hubPath + "*.corrupt")
	if len(matches) != 0 {
		t.Fatalf("read error should not create .corrupt backup: %v", matches)
	}
}

func TestHubOpenLogBackupFailurePreservesCorruptFile(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Log("read-only directory rename test requires non-root POSIX")
		return
	}
	dir := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	settingsPath := filepath.Join(dir, "settings.json")
	hubPath := filepath.Join(dir, "hub.json")
	const bad = `{corrupt keep me`
	if err := os.WriteFile(hubPath, []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	a := &app{settingsFile: settingsPath}
	a.openHubLog()
	if a.hub == nil {
		t.Fatal("openHubLog left a.hub nil")
	}
	a.hub.Record(hub.Item{Source: hub.Douyin, ID: "mem-only", Title: "mem"})
	_ = a.hub.Flush()

	// Original corrupt file must stay untouched when backup rename fails.
	got, err := os.ReadFile(hubPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != bad {
		t.Fatalf("backup failure overwrote original hub.json: got %q", got)
	}
}
