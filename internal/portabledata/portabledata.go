// Package portabledata is the layout of 便携数据模式 (#479), shared by the app,
// which keeps its data there, and the Windows uninstaller, which removes it.
//
// portable.flag beside the executable (or beside Jvideo.app on macOS) turns
// the mode on. Everything Jvideo keeps then lives in two folders it alone
// names, mirroring the default per-user layout:
//
//	<anchor>/data/config/Jvideo   settings, cookies, logs, mygo user data
//	<anchor>/data/cache/Jvideo    caches and the WebView2 profile
//
// data/, data/config and data/cache are shared names another program beside
// Jvideo may use too, so they are only removed once empty.
package portabledata

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	FlagName    = "portable.flag"
	DataDirName = "data"
	AppDirName  = "Jvideo"
)

// DataDir is <anchor>/data.
func DataDir(anchor string) string { return filepath.Join(anchor, DataDirName) }

// ConfigRoot is <anchor>/data/config, what os.UserConfigDir stands for.
func ConfigRoot(anchor string) string { return filepath.Join(DataDir(anchor), "config") }

// CacheRoot is <anchor>/data/cache, what os.UserCacheDir stands for.
func CacheRoot(anchor string) string { return filepath.Join(DataDir(anchor), "cache") }

// OwnedDirs are the folders that are Jvideo's alone.
func OwnedDirs(anchor string) []string {
	return []string{
		filepath.Join(ConfigRoot(anchor), AppDirName),
		filepath.Join(CacheRoot(anchor), AppDirName),
	}
}

// Remove deletes Jvideo's portable data beside anchor, bounded by os.OpenRoot.
func Remove(anchor string) error {
	root, err := os.OpenRoot(anchor)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return err
	}
	defer root.Close()
	return RemoveInRoot(root)
}

// RemoveInRoot deletes Jvideo's portable data under an already-opened root
// handle using relative paths: its two owned folders (only when every path
// component is a real directory inside root, never following symlinks or
// Windows directory junctions), then data/config, data/cache and data where
// they are real empty directories, and a regular portable.flag last so a
// failure leaves the flag for another try. Whatever else is in data/ or
// redirected outside/elsewhere stays untouched.
func RemoveInRoot(root *os.Root) error {
	if root == nil {
		return errors.New("nil root")
	}
	owned := [][]string{
		{DataDirName, "config", AppDirName},
		{DataDirName, "cache", AppDirName},
	}
	var errs []error
	for _, parts := range owned {
		if err := removeOwnedDir(root, parts...); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	for _, parts := range [][]string{
		{DataDirName, "config"},
		{DataDirName, "cache"},
		{DataDirName},
	} {
		pruneEmptyDir(root, parts...)
	}
	info, err := root.Lstat(FlagName)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	if err := root.Remove(FlagName); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

// removeOwnedDir removes the relative directory named by parts inside root
// only when every component from root down to the target is a real directory
// (IsDir via Lstat is false for symlinks and Windows directory junctions).
func removeOwnedDir(root *os.Root, parts ...string) error {
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur = filepath.Join(cur, part)
		}
		info, err := root.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			// Symlink, Windows directory junction, or non-directory: leave untouched.
			return nil
		}
	}
	return root.RemoveAll(cur)
}

// pruneEmptyDir removes a shared parent directory inside root only if every
// component along its path is a real directory and the directory is empty.
func pruneEmptyDir(root *os.Root, parts ...string) {
	cur := ""
	for _, part := range parts {
		if cur == "" {
			cur = part
		} else {
			cur = filepath.Join(cur, part)
		}
		info, err := root.Lstat(cur)
		if err != nil || !info.IsDir() {
			return
		}
	}
	_ = root.Remove(cur) // only an empty real directory goes
}
