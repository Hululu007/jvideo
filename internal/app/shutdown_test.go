package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo"
)

func TestShutdownBeforeDestroy(t *testing.T) {
	for _, first := range []string{"close", "quit", "tray-quit", "destroy"} {
		t.Run(first, func(t *testing.T) {
			factory, _ := fakeTrayFactory()
			a := withRoots(&app{pages: []*page{stub("推荐", 1)}, newTray: factory})
			a.loadSettings(filepath.Join(t.TempDir(), "settings.json"))
			a.setCloseAction(closeActionTray)
			a.trayKeepsPlaying = true
			music := &fakeMusic{playing: true}
			s := a.cur().list[0]
			s.music = music
			var hide mygo.CloseEvent
			a.onMainClose(&hide)
			if !hide.DefaultPrevented() || !a.inTray || !music.Playing() || a.web.closed {
				t.Fatal("hiding to tray tore down playback or the signing page")
			}
			stops := 0
			a.stopReleases = func() {
				stops++
				if _, err := os.Stat(a.settingsFile); err != nil {
					t.Errorf("settings not saved before teardown: %v", err)
				}
				if !a.web.closed || !a.guestSigner.closed {
					t.Error("a web view can still open during shutdown")
				}
				var nested mygo.CloseEvent
				a.onMainClose(&nested)
				if !nested.DefaultPrevented() {
					t.Error("reentrant close can destroy the window during teardown")
				}
			}
			a.alwaysShowTray = true
			if err := os.Remove(a.settingsFile); err != nil {
				t.Fatal(err)
			}
			a.followAway(true)
			var closeEvent mygo.CloseEvent
			var quitEvent mygo.QuitEvent
			switch first {
			case "close":
				a.setCloseAction(closeActionQuit)
				a.onMainClose(&closeEvent)
			case "quit":
				a.beforeQuit(&quitEvent)
			case "tray-quit":
				a.quitFn = func() { a.beforeQuit(&quitEvent) }
				a.quit()
			case "destroy":
				a.shutdownBeforeDestroy()
			}
			if closeEvent.DefaultPrevented() || quitEvent.DefaultPrevented() || !music.shut || a.tray != nil || a.awayStop != nil {
				t.Fatal("exit returned before playback, tray and background ticks stopped")
			}
			a.beforeQuit(&quitEvent)
			a.onMainClose(&closeEvent)
			a.shutdownBeforeDestroy()
			if closeEvent.DefaultPrevented() || quitEvent.DefaultPrevented() || stops != 1 {
				t.Fatalf("quit was blocked or repeated teardown, stops = %d", stops)
			}
		})
	}
}
