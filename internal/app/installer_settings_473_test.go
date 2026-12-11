package app

import (
	"os"
	"path/filepath"
	"testing"

	"douyin/internal/installer"
)

// The Windows installer writes settings.json before Jvideo first starts. A
// new install must still get ASS + XML; an upgrade's file without the field
// keeps XML only, and a choice already made is kept (#473).
func TestInstallerWrittenSettingsKeepDanmakuFormatDefaults(t *testing.T) {
	dir := t.TempDir()

	fresh := filepath.Join(dir, "fresh", "settings.json")
	if err := installer.WriteEnabledModes(fresh, []string{"bili"}); err != nil {
		t.Fatal(err)
	}
	a := &app{}
	a.loadSettings(fresh)
	if a.dl.danmakuFormat != danmakuFormatBoth {
		t.Fatalf("new install through the installer: danmakuFormat = %q, want both", a.dl.danmakuFormat)
	}
	if !a.isModeEnabled(modeBili) || a.isModeEnabled(modeDouyin) {
		t.Fatalf("enabled modes = %v", a.enabledModes)
	}

	upgrade := filepath.Join(dir, "upgrade.json")
	if err := os.WriteFile(upgrade, []byte(`{"downloadDanmakuSub":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteEnabledModes(upgrade, []string{"douyin", "bili"}); err != nil {
		t.Fatal(err)
	}
	b := &app{}
	b.loadSettings(upgrade)
	if b.dl.danmakuFormat != danmakuFormatXML {
		t.Fatalf("upgrade without the field: danmakuFormat = %q, want xml", b.dl.danmakuFormat)
	}

	chosen := filepath.Join(dir, "chosen.json")
	if err := os.WriteFile(chosen, []byte(`{"downloadDanmakuFormat":"ass"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := installer.WriteEnabledModes(chosen, []string{"douyin"}); err != nil {
		t.Fatal(err)
	}
	c := &app{}
	c.loadSettings(chosen)
	if c.dl.danmakuFormat != danmakuFormatASS {
		t.Fatalf("existing choice: danmakuFormat = %q, want ass", c.dl.danmakuFormat)
	}
}
