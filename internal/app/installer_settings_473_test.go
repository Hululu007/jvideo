package app

import (
	"os"
	"path/filepath"
	"strings"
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

func TestInstallerRecoversPreferencesAcrossUpgrade(t *testing.T) {
	for _, primary := range []string{"missing", "", "{", "null", "[]", `{"volume":"oops"}`, `{"fqTTS":{"speed":"fast"}}`, `{"aiSub":{"verticalOffset":"bad"}}`, `{"extEnhance":{"interp":60}}`} {
		t.Run(primary, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "settings.json")
			if primary != "missing" {
				if err := os.WriteFile(path, []byte(primary), 0600); err != nil {
					t.Fatal(err)
				}
			}
			const backup = `{"enabledModes":["bili"],"mode":"bilibili","volume":0.44,"downloadDir":"saved","futureID":9007199254740993}`
			if err := os.WriteFile(path+".bak", []byte(backup), 0600); err != nil {
				t.Fatal(err)
			}
			if modes, ok := installer.ReadEnabledModes(path); !ok || len(modes) != 1 || modes[0] != "bilibili" {
				t.Errorf("picker got %v", modes)
			}
			if err := installer.WriteEnabledModes(path, []string{"douyin", "bili"}); err != nil {
				t.Fatal(err)
			}
			first := &app{}
			first.loadSettings(path)
			if first.downloadDir != "saved" || first.volume != 0.44 || first.mode != modeBili || !first.isModeEnabled(modeDouyin) || first.dl.danmakuFormat != danmakuFormatXML {
				t.Fatal("lost previous settings or module selection")
			}
			first.setVolume(0.72, false)
			if err := first.flushSettings(); err != nil {
				t.Fatal(err)
			}
			next := &app{}
			next.loadSettings(path)
			if next.volume != 0.72 || next.downloadDir != "saved" {
				t.Fatal("preferences lost after restart")
			}
			for _, name := range []string{path, path + ".bak"} {
				b, err := os.ReadFile(name)
				if err != nil || !strings.Contains(string(b), "9007199254740993") || !strings.Contains(string(b), "saved") {
					t.Errorf("lost fields in %s: %v", name, err)
				}
			}
		})
	}
}
