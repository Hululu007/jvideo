package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"douyin/internal/installer"
)

func main() {
	var (
		stageDir = flag.String("stage", "", "directory containing staged Windows app files (e.g. Jvideo.exe)")
		outPath  = flag.String("out", "", "output installer executable path")
		version  = flag.String("version", "", "application version (defaults to mygo.json version)")
		arch     = flag.String("arch", "amd64", "target Windows architecture (amd64 or arm64)")
		iconPath = flag.String("icon", "resources/icon.png", "PNG icon path for the installer executable")
	)
	flag.Parse()

	if *stageDir == "" || *outPath == "" {
		fmt.Fprintln(os.Stderr, "usage: pack-installer -stage <dir> -out <setup.exe> [-version <ver>] [-arch amd64]")
		os.Exit(2)
	}
	ver := *version
	if ver == "" {
		ver = readMygoVersion("mygo.json")
	}
	if ver == "" {
		ver = "0.1.0"
	}

	absOut, err := filepath.Abs(*outPath)
	if err != nil {
		die("resolve output path: %v", err)
	}
	absStage, err := filepath.Abs(*stageDir)
	if err != nil {
		die("resolve stage path: %v", err)
	}

	var iconPNG []byte
	if *iconPath != "" {
		if data, err := os.ReadFile(*iconPath); err == nil {
			iconPNG = data
		}
	}

	sysoBytes, err := installer.BuildWinResSyso(installer.WinResOptions{
		Arch:             *arch,
		Version:          ver,
		Identifier:       installer.AppID + ".setup",
		ProductName:      installer.AppName,
		FileDescription:  installer.AppName + " 安装程序",
		CompanyName:      installer.Publisher,
		OriginalFilename: filepath.Base(absOut),
		IconPNG:          iconPNG,
	})
	if err != nil {
		die("build Windows resource: %v", err)
	}

	sysoPath := filepath.Join("cmd", "jvideo-setup", fmt.Sprintf("zz_winres_windows_%s.syso", *arch))
	if err := os.WriteFile(sysoPath, sysoBytes, 0o644); err != nil {
		die("write %s: %v", sysoPath, err)
	}
	defer os.Remove(sysoPath)

	tmpDir, err := os.MkdirTemp("", "jvideo-pack-installer-*")
	if err != nil {
		die("create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	stubPath := filepath.Join(tmpDir, "jvideo-setup-stub.exe")
	ldflags := fmt.Sprintf("-s -w -H=windowsgui -X main.buildVersion=%s -X github.com/egoist/mygo.production=1", ver)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags", ldflags, "-o", stubPath, "./cmd/jvideo-setup")
	cmd.Env = append(os.Environ(), "GOOS=windows", "GOARCH="+*arch)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		die("compile cmd/jvideo-setup: %v", err)
	}

	payload, meta, err := installer.PackPayload(absStage, installer.Metadata{
		Name:       installer.AppName,
		Identifier: installer.AppID,
		Version:    ver,
		Arch:       *arch,
		ExeName:    installer.ExeName,
		Publisher:  installer.Publisher,
	})
	if err != nil {
		die("pack payload: %v", err)
	}

	if err := installer.AppendBundle(stubPath, absOut, payload, meta); err != nil {
		die("write installer bundle: %v", err)
	}

	st, _ := os.Stat(absOut)
	fmt.Printf("已生成 Jvideo 现代中文安装包: %s (%.1f MB, 包含 %d 个文件, 原始 %.1f MB)\n",
		absOut, float64(st.Size())/(1024*1024), meta.FileCount, float64(meta.InstalledSize)/(1024*1024))
}

func readMygoVersion(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var cfg struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(data, &cfg) != nil {
		return ""
	}
	return cfg.Version
}

func die(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "pack-installer: "+format+"\n", args...)
	os.Exit(1)
}
