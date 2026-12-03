//go:build !windows

package wv2

import (
	"context"
	"errors"
)

func HasRuntime() bool     { return true }
func PrepareRuntime() bool { return true }

func runInstaller(context.Context, string) error {
	return errors.New("仅 Windows 需要安装 WebView2 运行时")
}

func runSilentInstaller(context.Context, string) error {
	return errors.New("仅 Windows 需要安装 WebView2 运行时")
}
