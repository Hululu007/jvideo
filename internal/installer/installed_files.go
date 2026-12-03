package installer

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const installedFileList = ".jvideo-installed-files.json"

func readInstalledFiles(root *os.Root) ([]string, error) {
	b, err := root.ReadFile(installedFileList)
	if err == nil {
		var files []string
		if json.Unmarshal(b, &files) == nil && files != nil {
			return files, nil
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	// Older installers shipped this fixed set of files and generated an icon
	// from icon.png. A leftover uninstaller alone does not establish ownership.
	if !hasInstalledFile(root, ExeName) {
		return nil, nil
	}
	legacy := []string{ExeName, ".mygo-files", "icon.png", "icon.svg", "bilibili-icon.svg", "douyin-icon.svg", "hongguo-icon.svg", "netease-icon.svg"}
	if icon, _ := versionedIcon(root); icon != "" {
		legacy = append(legacy, icon)
	}
	return slices.DeleteFunc(legacy, func(name string) bool { return !hasInstalledFile(root, name) }), nil
}

func hasInstalledFile(root *os.Root, name string) bool {
	info, err := root.Lstat(name)
	return err == nil && info.Mode().IsRegular()
}

func writeInstalledFiles(root *os.Root, files []string) error {
	slices.Sort(files)
	if files == nil {
		files = []string{}
	}
	b, err := json.Marshal(slices.Compact(files))
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(root.Name(), installedFileList+".*.tmp")
	if err != nil {
		return err
	}
	tmp := filepath.Base(f.Name())
	defer root.Remove(tmp)
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return root.Rename(tmp, installedFileList)
}

func removeInstalledFile(root *os.Root, name string) error {
	// Check parents from the root so a replaced folder cannot redirect removal
	// to another location, even if it points inside the installation directory.
	parts := strings.Split(filepath.Dir(name), string(filepath.Separator))
	parent := "."
	for _, part := range parts {
		parent = filepath.Join(parent, part)
		info, err := root.Lstat(parent)
		if errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
			return nil
		}
		if err != nil {
			return err
		}
	}
	info, err := root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		return nil
	}
	if err != nil {
		return err
	}
	if err := root.Remove(name); err != nil {
		return err
	}
	for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
		if err := root.Remove(parent); err != nil {
			break
		}
	}
	return nil
}

func removeApplicationFiles(root *os.Root, files []string) error {
	for _, name := range files {
		local, err := filepath.Localize(name)
		if err != nil || local == "." || strings.EqualFold(local, installedFileList) || strings.EqualFold(local, UninstallExeName) {
			continue
		}
		if err := removeInstalledFile(root, local); err != nil {
			return err
		}
	}
	if !isRunningUninstaller(root.Name()) {
		if err := removeInstalledFile(root, UninstallExeName); err != nil {
			return err
		}
	}
	return removeInstalledFile(root, installedFileList)
}

func sameInstallDir(dir, other string) bool {
	info, err := os.Stat(dir)
	otherInfo, otherErr := os.Stat(other)
	return err == nil && otherErr == nil && os.SameFile(info, otherInfo)
}

func isRunningUninstaller(dir string) bool {
	current, err := os.Executable()
	if err != nil {
		return false
	}
	expected := filepath.Join(dir, UninstallExeName)
	currentInfo, currentErr := os.Stat(current)
	expectedInfo, expectedErr := os.Lstat(expected)
	return currentErr == nil && expectedErr == nil && os.SameFile(currentInfo, expectedInfo)
}
