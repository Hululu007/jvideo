package app

import (
	"path/filepath"
	"testing"
)

// 启动时静音 silences Douyin until the user sets the sound, and is never saved
// as the user's own mute.
func TestStartMute(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	start := func() *app {
		a := withRoots(&app{pages: []*page{stub("推荐", 1)}})
		a.loadSettings(file)
		a.muteAtStart()
		return a
	}
	a := start()
	a.applyVolume(0.4, a.muted)
	if !a.startMuted || a.loudness() != 0 || a.current().Muted {
		t.Fatalf("start: startMuted %v, loudness %v", a.startMuted, a.loudness())
	}
	a.setLoudnessNorm(true)
	if a.loudness() != 0 {
		t.Fatal("音量均衡 ended the mute")
	}
	a.setLoudnessNorm(false)
	a.mode = modeBili
	a.muteAtStart()
	if a.loudness() != 0.4 {
		t.Fatal("another mode is silent")
	}
	a.mode = modeDouyin
	a.muteAtStart()
	tt := newTester(a)
	tt.Frame()
	if err := tt.Click("开启声音"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if a.loudness() != 0.4 || tt.HasText("已静音，点击开启声音") {
		t.Fatalf("after the click: loudness %v", a.loudness())
	}
	a.saveSettings()
	if a = start(); !a.startMuted || a.volume != 0.4 {
		t.Fatal("the next launch is not silent")
	}
	a.startMuteOff = true
	a.saveSettings()
	if a = start(); a.startMuted || a.loudness() != 0.4 {
		t.Fatal("turned off, the launch is still silent")
	}
}
