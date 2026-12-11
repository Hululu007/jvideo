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

// Remove deletes Jvideo's portable data beside anchor: its two folders, then
// data/config, data/cache and data where nothing else is left in them, and
// portable.flag last, so that a failure (a file still held open) leaves the
// flag for another try. Whatever else is in data/ stays.
func Remove(anchor string) error {
	var errs []error
	for _, dir := range OwnedDirs(anchor) {
		if err := os.RemoveAll(dir); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...)
	}
	for _, dir := range []string{ConfigRoot(anchor), CacheRoot(anchor), DataDir(anchor)} {
		_ = os.Remove(dir) // only an empty folder goes
	}
	if err := os.Remove(filepath.Join(anchor, FlagName)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
