package app

import (
	_ "embed"
	"log"

	"github.com/egoist/mygo"
)

// tray.png is logo.png at 32 pixels, the size a tray icon is drawn at.
//
//go:embed tray.png
var trayPNG []byte

// keepInTray decides what closing the main window does: with 关闭窗口时缩到
// 托盘 on it pauses the video and keeps the app (true); off, or once a quit
// is under way, the window closes and the app with it.
func (a *app) keepInTray() bool {
	if !a.closeToTray || a.quitting {
		return false
	}
	a.pausePlayback()
	return true
}

// pausePlayback pauses the player showing, if it plays.
func (a *app) pausePlayback() {
	switch {
	case a.isShortVideo():
		if !a.paused {
			a.toggle()
		}
	case a.hgPlaying():
		if hp := a.hg.player; hp != nil && !hp.paused && !hp.finished {
			a.hgTogglePlay()
		}
	case a.biliPlaying():
		if bp := a.bili.player; bp != nil && !bp.paused && !bp.finished {
			a.biliTogglePlay()
		}
	case a.biliLivePlaying():
		if lp := a.bili.live; lp != nil && !lp.paused {
			a.biliToggleLivePlay()
		}
	}
}

// hideToTray hides the window, and its Dock icon, behind a tray icon whose
// click brings them back and whose menu quits.
func (a *app) hideToTray() {
	a.setPip(false)
	a.bossHidden = true
	if a.win != nil {
		a.win.Hide()
		mygo.App.Dock.Hide()
	}
	if a.tray != nil || a.win == nil {
		return
	}
	tray, err := mygo.NewTray(mygo.TrayOptions{Icon: trayPNG, ToolTip: "Jvideo"})
	if err != nil {
		log.Printf("jvideo: tray: %v", err)
		if a.bossKeyReg == "" {
			a.showFromTray() // without a tray or boss key nothing could bring the window back
		}
		return
	}
	a.tray = tray
	tray.OnClick(a.showFromTray)
	tray.OnRightClick(func() {
		tray.SetMenu(mygo.NewMenu([]*mygo.MenuItem{
			{Label: "打开 Jvideo", Click: func(*mygo.MenuItem, *mygo.Window) { a.showFromTray() }},
			mygo.Separator(),
			{Label: "退出", Click: func(*mygo.MenuItem, *mygo.Window) { mygo.App.Quit() }},
		}))
		defer tray.SetMenu(nil)
		tray.PopUpMenu()
	})
}

func (a *app) showFromTray() {
	a.bossHidden = false
	if a.win == nil {
		return
	}
	mygo.App.Dock.Show()
	a.win.Show()
	a.win.Restore()
	a.win.Focus()
	mygo.App.Focus()
}

// toggleBossHide pauses playback and hides the window to the tray when visible,
// or brings it back to the front when hidden or minimized.
func (a *app) toggleBossHide() {
	if a.quitting {
		return
	}
	hidden := a.bossHidden
	if a.win != nil {
		hidden = !a.win.IsVisible() || a.win.IsMinimized()
	}
	if hidden {
		a.showFromTray()
		return
	}
	a.pausePlayback()
	a.syncAwake()
	a.hideToTray()
}
