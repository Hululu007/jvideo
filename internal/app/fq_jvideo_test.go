package app

import (
	"os"
	"path/filepath"
	"testing"
)

// Test helpers the ported upstream fq_*_test.go files share with upstream's
// settings tests, which Jvideo's settings tests do not define.

func flushTestSettings(t *testing.T, a *app) {
	t.Helper()
	if err := a.flushSettings(); err != nil {
		t.Fatal(err)
	}
}

func settingsApp(t *testing.T, json string) *app {
	t.Helper()
	file := filepath.Join(t.TempDir(), "Douyin", "settings.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(json), 0o644); err != nil {
		t.Fatal(err)
	}
	a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
	a.loadSettings(file)
	return a
}

// openModeSettings opens the settings page holding m's options: Jvideo keeps
// every channel's under 频道与账号, where upstream groups them by mode.
func (a *app) openModeSettings(appMode) {
	a.openSettings(settingsChannels)
}
