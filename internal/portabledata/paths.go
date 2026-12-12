package portabledata

import (
	"os"
	"path/filepath"
	"strings"
)

// IsReadOnlyInstallDir reports whether dir is a system-managed read-only
// installation directory where portable data must not be created (#479).
func IsReadOnlyInstallDir(dir string) bool {
	if strings.TrimSpace(dir) == "" {
		return true
	}
	norm := strings.ToLower(strings.TrimRight(strings.ReplaceAll(filepath.Clean(dir), `\`, "/"), "/"))
	if norm == "" || norm == "/" {
		return true
	}
	prefixes := []string{
		"/applications",
		"/system",
		"/usr",
		"/library",
		"c:/program files",
		"c:/program files (x86)",
		"c:/windows",
	}
	for _, envKey := range []string{"ProgramFiles", "ProgramFiles(x86)", "SystemRoot"} {
		if v := strings.TrimSpace(os.Getenv(envKey)); v != "" {
			p := strings.ToLower(strings.TrimRight(strings.ReplaceAll(filepath.Clean(v), `\`, "/"), "/"))
			if p != "" {
				prefixes = append(prefixes, p)
			}
		}
	}
	for _, p := range prefixes {
		if norm == p || strings.HasPrefix(norm, p+"/") {
			return true
		}
	}
	return false
}

func DirWritable(dir string) bool {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false
	}
	f, err := os.CreateTemp(dir, ".jvideo-portable-*")
	if err != nil {
		return false
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return true
}

// Enabled checks the same marker and directory permissions for setup and startup.
func Enabled(anchor string) bool {
	if IsReadOnlyInstallDir(anchor) {
		return false
	}
	info, err := os.Stat(filepath.Join(anchor, FlagName))
	return err == nil && info.Mode().IsRegular() && DirWritable(DataDir(anchor))
}
