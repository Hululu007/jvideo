//go:build !windows

package app

import "errors"

func launchWindowsInstaller(string) error {
	return errors.New("当前平台不支持应用内自动安装，请前往发布页手动下载")
}
