package portabledata

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func write(t *testing.T, root string, names ...string) {
	t.Helper()
	for _, name := range names {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func exists(root, name string) bool {
	_, err := os.Stat(filepath.Join(root, filepath.FromSlash(name)))
	return err == nil
}

func TestRemoveKeepsWhatIsNotJvideos(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, FlagName,
		"data/config/Jvideo/settings.json", "data/cache/Jvideo/WebView2/x",
		"data/config/other-app.json", "data/cache/other/x", "data/readme.txt")
	if err := Remove(dir); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{FlagName, "data/config/Jvideo", "data/cache/Jvideo"} {
		if exists(dir, gone) {
			t.Fatalf("%s should be removed", gone)
		}
	}
	for _, kept := range []string{"data/config/other-app.json", "data/cache/other/x", "data/readme.txt"} {
		if !exists(dir, kept) {
			t.Fatalf("%s is not Jvideo's and should stay", kept)
		}
	}
}

func TestRemovePrunesEmptyParentsAndWorksWithoutFlag(t *testing.T) {
	dir := t.TempDir()
	// Portable mode turned off before the uninstall: the flag is gone, the data stays.
	write(t, dir, "data/config/Jvideo/settings.json", "data/cache/Jvideo/x")
	if err := Remove(dir); err != nil {
		t.Fatal(err)
	}
	if exists(dir, "data") {
		t.Fatal("an emptied data folder should go")
	}
	if err := Remove(t.TempDir()); err != nil {
		t.Fatalf("nothing to remove: %v", err)
	}
}

func TestRemoveFailureKeepsFlagForRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("folder permissions do not hold files on Windows")
	}
	if os.Geteuid() == 0 {
		t.Skip("root ignores folder permissions")
	}
	dir := t.TempDir()
	write(t, dir, FlagName, "data/config/Jvideo/held/file", "data/cache/Jvideo/x")
	held := filepath.Join(dir, "data", "config", "Jvideo", "held")
	if err := os.Chmod(held, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(held, 0o755) })
	if err := Remove(dir); err == nil {
		t.Fatal("expected the held file to fail the removal")
	}
	if !exists(dir, FlagName) || !exists(dir, "data/config/Jvideo/held/file") {
		t.Fatal("a failed removal must keep the flag and what it could not remove")
	}
	if err := os.Chmod(held, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Remove(dir); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if exists(dir, FlagName) || exists(dir, "data") {
		t.Fatal("retry should finish the removal")
	}
}
