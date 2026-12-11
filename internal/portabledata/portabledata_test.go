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

func TestRemoveInRootNeverFollowsSymlinks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks requires elevated privilege on Windows")
	}

	t.Run("data symlink escapes root", func(t *testing.T) {
		outside := t.TempDir()
		write(t, outside, "config/Jvideo/keep.txt", "cache/Jvideo/keep.txt")
		install := t.TempDir()
		write(t, install, FlagName)
		if err := os.Symlink(outside, filepath.Join(install, "data")); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(install)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if err := RemoveInRoot(root); err != nil {
			t.Fatal(err)
		}
		if !exists(outside, "config/Jvideo/keep.txt") || !exists(outside, "cache/Jvideo/keep.txt") {
			t.Fatal("symlinked data target outside root was deleted")
		}
		if _, err := os.Lstat(filepath.Join(install, "data")); err != nil {
			t.Fatal("symlinked data entry should stay untouched")
		}
	})

	t.Run("data/config symlink escapes root while real cache cleans", func(t *testing.T) {
		outside := t.TempDir()
		write(t, outside, "Jvideo/keep.txt")
		install := t.TempDir()
		write(t, install, FlagName, "data/cache/Jvideo/web.dat")
		if err := os.Symlink(outside, filepath.Join(install, "data", "config")); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(install)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if err := RemoveInRoot(root); err != nil {
			t.Fatal(err)
		}
		if !exists(outside, "Jvideo/keep.txt") {
			t.Fatal("symlinked data/config target outside root was deleted")
		}
		if _, err := os.Lstat(filepath.Join(install, "data", "config")); err != nil {
			t.Fatal("symlinked data/config should stay untouched")
		}
		if exists(install, "data/cache/Jvideo") || exists(install, "data/cache") {
			t.Fatal("real data/cache/Jvideo inside root should be removed")
		}
	})

	t.Run("relative symlink inside root is not followed", func(t *testing.T) {
		install := t.TempDir()
		write(t, install, FlagName, "other/Jvideo/keep.txt")
		if err := os.MkdirAll(filepath.Join(install, "data"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join("..", "other"), filepath.Join(install, "data", "config")); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(install)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if err := RemoveInRoot(root); err != nil {
			t.Fatal(err)
		}
		if !exists(install, "other/Jvideo/keep.txt") {
			t.Fatal("relative symlink target inside root was deleted")
		}
	})

	t.Run("owned dir symlink and flag symlink stay untouched", func(t *testing.T) {
		outside := t.TempDir()
		write(t, outside, "keep.txt", "flag.txt")
		install := t.TempDir()
		if err := os.MkdirAll(filepath.Join(install, "data", "config"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(outside, filepath.Join(install, "data", "config", "Jvideo")); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "flag.txt"), filepath.Join(install, FlagName)); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(install)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if err := RemoveInRoot(root); err != nil {
			t.Fatal(err)
		}
		if !exists(outside, "keep.txt") || !exists(outside, "flag.txt") {
			t.Fatal("symlinked owned dir or flag target was deleted")
		}
		if _, err := os.Lstat(filepath.Join(install, FlagName)); err != nil {
			t.Fatal("symlinked portable.flag should stay untouched")
		}
	})

	t.Run("nested symlink inside real Jvideo dir does not escape", func(t *testing.T) {
		outside := t.TempDir()
		write(t, outside, "secret.txt")
		install := t.TempDir()
		write(t, install, FlagName, "data/config/Jvideo/settings.json")
		if err := os.Symlink(outside, filepath.Join(install, "data", "config", "Jvideo", "escape")); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(install)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		if err := RemoveInRoot(root); err != nil {
			t.Fatal(err)
		}
		if exists(install, "data/config/Jvideo") {
			t.Fatal("real data/config/Jvideo should be removed")
		}
		if !exists(outside, "secret.txt") {
			t.Fatal("nested symlink target outside root was deleted")
		}
	})
}
