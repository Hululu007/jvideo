package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// Jvideo checks its own releases from the domestic direct mirror first
// (download.imfourj.cn/jvideo/latest.json) and falls back to the
// deepfry666/jvideo GitHub Release API. Packaged builds check shortly after
// launch and every few hours unless disabled in settings, and users can also
// check manually in settings. A newer version shows as a compact pill in the
// top-right bar; clicking it opens the release notes and install dialog.

// updateEvery is how often the app checks again while it runs.
const updateEvery = 6 * time.Hour

// release is a newer version, its notes, and how to install (or open) it.
type release struct {
	Version   string
	Notes     string
	openOnly  bool
	pageURL   string
	install   func(ctx context.Context, progress func(done, total int64)) error
	installEx func(ctx context.Context, progress func(done, total int64), onSource func(source string)) error
}

// updates is where updating is at, on the main thread like the rest of app.
type updates struct {
	check           func(context.Context) (*release, error) // nil while the build cannot update; a nil release when up to date
	appVersion      func() string                           // nil defaults to mygo.App.Version; overridable in tests
	changelog       []changelogRelease                      // optional override in tests; nil uses embedded CHANGELOG.md
	changelogOpen   map[string]bool                         // expanded versions in 设置 → 更新
	auto            bool                                    // checking by itself (the settings)
	checking        bool
	latest          bool   // the last check found nothing newer
	checkErr        string // why the last check asked for in the settings failed
	found           *release
	dialogOpen      bool // the release notes & install dialog is open
	dismissed       bool // user clicked 稍后再说 for the current found version
	opening         bool // resolving/opening external download URL off the UI thread
	busy            bool // downloading and installing found
	progress        float64
	source          string             // active download source label ("国内镜像" / "GitHub")
	doneBytes       int64              // downloaded bytes for the active attempt
	totalBytes      int64              // total installer bytes for the active attempt
	speedBPS        int64              // smoothed download speed in bytes/sec
	err             string             // why installing failed
	installCancel   context.CancelFunc // cancels an in-flight download
	installGen      uint64             // distinguishes active download from canceled/older ones
	lastSeenVersion string             // persisted in settings.json to detect upgrades once
	whatsNewOpen    bool               // post-upgrade release notes dialog is open
	whatsNewRelease *changelogRelease  // version notes shown in whatsNewDialog
}

func (u *updates) modalOpen() bool {
	return u.dialogOpen || u.whatsNewOpen
}

func (a *app) currentAppVersion() string {
	if a.upd.appVersion != nil {
		return strings.TrimSpace(a.upd.appVersion())
	}
	return strings.TrimSpace(mygo.App.Version())
}

func (a *app) changelogReleases() []changelogRelease {
	if len(a.upd.changelog) > 0 {
		return a.upd.changelog
	}
	return getEmbeddedChangelog()
}

func (a *app) changelogForVersion(version string) (changelogRelease, bool) {
	want, ok := parseSemver(version)
	if !ok {
		return changelogRelease{}, false
	}
	for _, rel := range a.changelogReleases() {
		if v, ok := parseSemver(rel.Version); ok && v.compare(want) == 0 {
			return rel, true
		}
	}
	return changelogRelease{}, false
}

// maybeOpenWhatsNew detects when an existing user just upgraded to a newer
// packaged Jvideo version and shows that version's release notes once.
func (a *app) maybeOpenWhatsNew(settingsExisted bool) {
	curRaw := a.currentAppVersion()
	if curRaw == "" {
		return
	}
	curVer, ok := parseSemver(curRaw)
	if !ok {
		return
	}
	cur := curVer.String()
	prevRaw := strings.TrimSpace(a.upd.lastSeenVersion)
	if !settingsExisted {
		a.upd.lastSeenVersion = cur
		return
	}
	upgraded := false
	if prevRaw == "" {
		upgraded = true
	} else if prevVer, ok := parseSemver(prevRaw); ok && prevVer.compare(curVer) < 0 {
		upgraded = true
	}
	a.upd.lastSeenVersion = cur
	if !upgraded {
		return
	}
	if rel, ok := a.changelogForVersion(cur); ok && (len(rel.Items) > 0 || rel.Intro != "") {
		cp := rel
		a.upd.whatsNewRelease = &cp
		a.upd.whatsNewOpen = true
	}
}

// watchUpdates wires Jvideo's release checker and, for packaged builds, checks
// shortly after launch and every updateEvery while running.
func (a *app) watchUpdates() {
	updater := defaultReleaseUpdater()
	a.upd.check = updater.Check
	go cleanupStaleUpdateDirs(5 * time.Second)
	if strings.TrimSpace(mygo.App.Version()) == "" {
		return
	}
	go func() {
		time.Sleep(5 * time.Second)
		for {
			a.post(func() {
				if a.upd.auto {
					a.checkUpdate(false)
				}
			})
			time.Sleep(updateEvery)
		}
	}()
}

// checkUpdate asks whether there is a newer version. manual is the settings
// asking, which are told why it failed; the app's own check is quiet, the
// next one comes in updateEvery.
func (a *app) checkUpdate(manual bool) {
	u := &a.upd
	if u.check == nil || u.busy || u.checking {
		return
	}
	check := u.check
	u.checking, u.checkErr = true, ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		r, err := check(ctx)
		a.post(func() {
			u.checking = false
			switch {
			case err != nil:
				if manual {
					u.checkErr = "检查失败：" + err.Error()
				}
			case r == nil:
				u.latest = true
				u.found = nil
			case !u.busy:
				prev := ""
				if u.found != nil {
					prev = u.found.Version
				}
				u.found, u.err, u.latest = r, "", false
				if manual || r.Version != prev {
					u.dismissed = false
				}
			}
		})
	}()
}

// percent is a share from 0 to 1 as people read it.
func percent(f float64) string { return fmt.Sprintf("%d%%", int(f*100)) }

func formatUpdateSpeed(bps int64) string {
	const (
		kb = 1 << 10
		mb = 1 << 20
	)
	switch {
	case bps >= mb:
		return fmt.Sprintf("%.1f MB/s", float64(bps)/mb)
	case bps >= kb:
		return fmt.Sprintf("%.0f KB/s", float64(bps)/kb)
	case bps > 0:
		return fmt.Sprintf("%d B/s", bps)
	default:
		return ""
	}
}

func formatUpdateTransfer(done, total int64) string {
	const (
		kb = 1 << 10
		mb = 1 << 20
	)
	if total < kb {
		return ""
	}
	if done > total {
		done = total
	}
	if total >= mb {
		return fmt.Sprintf("%.1f / %.1f MB", float64(done)/mb, float64(total)/mb)
	}
	return fmt.Sprintf("%.0f / %.0f KB", float64(done)/kb, float64(total)/kb)
}

// installUpdate downloads and verifies the release installer and starts a
// silent upgrade (or opens the release page on non-Windows/dev builds).
func (a *app) installUpdate() {
	u := &a.upd
	r := u.found
	if r == nil || u.busy || u.opening {
		return
	}
	if r.openOnly {
		u.err = ""
		u.opening = true
		go func() {
			err := r.install(context.Background(), nil)
			a.post(func() {
				u.opening = false
				if err != nil {
					u.err = "打开发布页失败：" + err.Error()
					return
				}
				u.dialogOpen = false
			})
		}()
		return
	}
	u.busy, u.progress, u.err, u.dismissed = true, 0, "", false
	u.source, u.doneBytes, u.totalBytes, u.speedBPS = "", 0, 0, 0
	u.installGen++
	gen := u.installGen
	ctx, cancel := context.WithCancel(context.Background())
	u.installCancel = cancel
	go func() {
		defer cancel()
		// No deadline over the whole install: on a slow network a download
		// that keeps arriving may take longer than any fixed one (#286).
		// releaseUpdater gives up on headers that do not come and on a body
		// that stops arriving.
		shown := -1
		lastSample := time.Now()
		var lastBytes int64
		var emaSpeed float64
		onProgress := func(done, total int64) {
			if total <= 0 {
				return
			}
			now := time.Now()
			speedUpdated := false
			if done < lastBytes {
				lastBytes = done
				lastSample = now
				emaSpeed = 0
			} else if dt := now.Sub(lastSample); dt >= 350*time.Millisecond || (emaSpeed == 0 && done > 0 && dt >= 100*time.Millisecond) {
				inst := float64(done-lastBytes) / dt.Seconds()
				if emaSpeed <= 0 {
					emaSpeed = inst
				} else {
					emaSpeed = emaSpeed*0.65 + inst*0.35
				}
				lastSample = now
				lastBytes = done
				speedUpdated = true
			}
			pct := int(done * 100 / total)
			if pct != shown || speedUpdated { // a frame a percent or ~3/s for speed
				shown = pct
				curDone, curTotal, curSpeed := done, total, int64(emaSpeed)
				a.post(func() {
					if u.installGen != gen || !u.busy {
						return
					}
					u.progress = float64(pct) / 100
					u.doneBytes = curDone
					u.totalBytes = curTotal
					u.speedBPS = curSpeed
				})
			}
		}
		onSource := func(src string) {
			shown = -1
			lastSample = time.Now()
			lastBytes = 0
			emaSpeed = 0
			a.post(func() {
				if u.installGen != gen || !u.busy {
					return
				}
				u.source = src
				u.progress = 0
				u.doneBytes = 0
				u.totalBytes = 0
				u.speedBPS = 0
			})
		}
		var err error
		if r.installEx != nil {
			err = r.installEx(ctx, onProgress, onSource)
		} else {
			err = r.install(ctx, onProgress)
		}
		a.post(func() {
			if u.installGen != gen {
				return
			}
			u.installCancel = nil
			u.busy = false
			if errors.Is(err, context.Canceled) {
				u.progress = 0
				u.source = ""
				u.doneBytes = 0
				u.totalBytes = 0
				u.speedBPS = 0
				u.err = ""
				return
			}
			if err != nil {
				u.source = ""
				u.doneBytes = 0
				u.totalBytes = 0
				u.speedBPS = 0
				u.err = "更新没装上：" + err.Error()
				return
			}
			a.quitForUpdate()
		})
	}()
}

// cancelUpdate aborts an in-flight update download cleanly and returns the
// dialog to its idle state so the user can retry later.
func (a *app) cancelUpdate() {
	u := &a.upd
	if !u.busy || u.progress >= 1 {
		return
	}
	u.installGen++
	if u.installCancel != nil {
		u.installCancel()
		u.installCancel = nil
	}
	u.busy = false
	u.progress = 0
	u.source = ""
	u.doneBytes = 0
	u.totalBytes = 0
	u.speedBPS = 0
	u.err = ""
}

// quitForUpdate exits the running Jvideo process cleanly (bypassing close-to-tray)
// so the silent setup executable can replace files and relaunch the new version.
func (a *app) quitForUpdate() {
	a.saveSettings()
	a.quitting = true
	if a.quitFn != nil {
		a.quitFn()
		return
	}
	mygo.App.Quit()
}

func (a *app) showUpdatePill() bool {
	u := &a.upd
	return u.found != nil && (!u.dismissed || u.busy || u.err != "")
}

// updatePill sits in the top-right title bar when a newer version is available
// so it never overlaps the video player or its bottom controls.
func (a *app) updatePill(c *ui.Context) {
	if !a.showUpdatePill() {
		return
	}
	u := &a.upd
	w, _ := c.Size()
	compact := w > 0 && w < 1200
	text := "新版本 v" + u.found.Version
	if compact {
		text = "新版本"
	}
	switch {
	case u.busy && u.progress < 1:
		text = "下载 " + percent(u.progress)
	case u.busy:
		text = "安装中…"
	case u.err != "":
		text = "更新失败"
	}

	b := ui.ButtonBase(c.Key("update-pill")).Height(32).Padding(0, 11, 0, 9).Gap(6).Radius(16).
		AlignItems(ui.Center).FocusRing(false).Label(tl("有新版本 v" + u.found.Version))
	bg := onOff(b.Hovered() || u.dialogOpen, pal.pillHoverBg, pal.pillBg)
	bd := pal.accent.Alpha(onOff(b.Hovered() || u.dialogOpen, float32(0.75), float32(0.45)))
	b.Background(bg).Border(1, bd).Children(func() {
		ui.Box(c).Size(7, 7).Radius(4).Background(pal.accent)
		ui.Text(c, tl(text)).FontSize(12).FontWeight(600).TextColor(pal.strong).SingleLine()
	})
	if b.Clicked() {
		u.dialogOpen = !u.dialogOpen
		if u.dialogOpen {
			u.whatsNewOpen = false
		}
	}
}

// updateDialog shows the found release's version, release notes, download
// progress, and install / dismiss controls over the window.
func (a *app) updateDialog(c *ui.Context) {
	u := &a.upd
	if !u.dialogOpen || u.found == nil {
		u.dialogOpen = false
		return
	}
	r := u.found
	ui.DialogBase(c.Key("update-dialog"), &u.dialogOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(440).Padding(18, 20, 20, 20).Gap(12).Radius(14).Background(pal.popover).
			Border(1, pal.popoverBd).Shadow(0, 10, 30, -6, pal.cardShadow).Label(tl("发现新版本"))

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(9, 9).Radius(5).Background(pal.accent)
			title := "发现新版本 v" + r.Version
			if u.busy && u.progress < 1 {
				title = "正在下载 v" + r.Version
			} else if u.busy {
				title = "正在安装 v" + r.Version
			}
			ui.Text(c, tl(title)).FontSize(16).FontWeight(700).TextColor(pal.strong).Grow(1)
			if cur := a.currentAppVersion(); cur != "" {
				ui.Text(c, tl("当前 v"+cur)).FontSize(11.5).TextColor(pal.faint)
			}
			if iconButton(c.Key("close-update"), iconClose, 16, pal.muted, "关闭更新窗口").Clicked() {
				u.dialogOpen = false
			}
		})

		items := parseReleaseNoteItems(r.Notes)
		if len(items) > 0 {
			ui.Column(c).Gap(8).Padding(12, 14).Radius(10).Background(pal.hover).Children(func() {
				ui.Text(c, tl("更新内容")).FontSize(12).FontWeight(600).TextColor(pal.muted)
				ui.Scroll(c.Key("update-notes")).MaxHeight(220).Gap(8).Children(func() {
					renderReleaseNoteItems(c, items)
				})
			})
		} else {
			fallbackText := "包含最新功能改进与问题修复，点击下方按钮下载并重启应用。"
			if r.openOnly {
				fallbackText = "包含最新功能改进与问题修复，点击下方按钮前往发布页下载最新版本。"
			}
			ui.Text(c, tl(fallbackText)).FontSize(13).TextColor(pal.muted)
		}

		if u.busy {
			ui.Column(c).Gap(6).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Children(func() {
					status := "正在下载更新…"
					right := percent(u.progress)
					if u.progress >= 1 {
						status = "正在安装更新，完成后自动重启"
						right = ""
					}
					ui.Text(c, tl(status)).FontSize(12).TextColor(pal.muted).Grow(1)
					if right != "" {
						ui.Text(c, tl(right)).FontSize(12).FontWeight(600).TextColor(pal.strong)
					}
				})
				const trackW = float32(400)
				fillW := max(float32(0), min(trackW, trackW*float32(u.progress)))
				ui.Box(c).Width(trackW).Height(6).Radius(3).Clip().Background(pal.hover).Children(func() {
					if fillW > 0 {
						ui.Box(c).Width(fillW).Height(6).Radius(3).Background(pal.accent)
					}
				})
				if u.progress < 1 {
					transfer := formatUpdateTransfer(u.doneBytes, u.totalBytes)
					speed := formatUpdateSpeed(u.speedBPS)
					if u.source != "" || transfer != "" || speed != "" {
						var metaParts []string
						if transfer != "" {
							metaParts = append(metaParts, transfer)
						}
						if speed != "" {
							metaParts = append(metaParts, speed)
						}
						ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
							if u.source != "" {
								ui.Text(c, tl("来源："+u.source)).FontSize(11.5).TextColor(pal.faint).Grow(1)
							} else {
								ui.Box(c).Grow(1)
							}
							if len(metaParts) > 0 {
								rawText(c, strings.Join(metaParts, " · ")).FontSize(11.5).FontFeatures("tnum").TextColor(pal.faint)
							}
						})
					}
				}
			})
		} else if u.err != "" {
			ui.Text(c, tl(u.err)).FontSize(12).TextColor(pal.accent).MaxLines(3)
		}

		ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
			if !u.busy {
				later := ui.ButtonBase(c.Key("update-later")).Height(32).PaddingX(14).Radius(8).Center().FocusRing(false).Label(tl("稍后再说"))
				later.Background(onOff(later.Hovered(), pal.hover, ui.Color{})).Children(func() {
					ui.Text(c, tl("稍后再说")).FontSize(13).TextColor(pal.muted)
				})
				if later.Clicked() {
					u.dialogOpen = false
					u.dismissed = true
				}
			} else if u.progress < 1 {
				cancelBtn := ui.ButtonBase(c.Key("update-cancel")).Height(32).PaddingX(14).Radius(8).Center().FocusRing(false).Label(tl("取消下载"))
				cancelBtn.Background(onOff(cancelBtn.Hovered(), pal.hover, ui.Color{})).Children(func() {
					ui.Text(c, tl("取消下载")).FontSize(13).TextColor(pal.muted)
				})
				if cancelBtn.Clicked() {
					a.cancelUpdate()
				}
			}
			btnText := "更新并重启"
			if r.openOnly {
				btnText = "前往下载"
			}
			switch {
			case u.busy && u.progress < 1:
				btnText = "下载中…"
			case u.busy:
				btnText = "安装中…"
			case u.err != "" && !r.openOnly:
				btnText = "重试更新"
			}
			primary := ui.ButtonBase(c.Key("update-install")).Height(32).PaddingX(16).Radius(8).Center().FocusRing(false).
				Label(tl(btnText)).Disabled(u.busy || u.opening)
			primary.Background(onOff(u.busy || u.opening, pal.hover, onOff(primary.Hovered(), pal.accent.Alpha(0.9), pal.accent))).Children(func() {
				ui.Text(c, tl(btnText)).FontSize(13).FontWeight(600).TextColor(onOff(u.busy || u.opening, pal.faint, white))
			})
			if primary.Clicked() {
				a.installUpdate()
			}
		})
	})
}

// whatsNewDialog shows the current version's release notes once after upgrading.
func (a *app) whatsNewDialog(c *ui.Context) {
	u := &a.upd
	if !u.whatsNewOpen || u.whatsNewRelease == nil {
		u.whatsNewOpen = false
		return
	}
	rel := u.whatsNewRelease
	ui.DialogBase(c.Key("whats-new-dialog"), &u.whatsNewOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(440).Padding(18, 20, 20, 20).Gap(12).Radius(14).Background(pal.popover).
			Border(1, pal.popoverBd).Shadow(0, 10, 30, -6, pal.cardShadow).Label(tl("已更新至新版本"))

		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(9, 9).Radius(5).Background(pal.accent)
			ui.Text(c, tl("已更新至 v"+rel.Version)).FontSize(16).FontWeight(700).TextColor(pal.strong).Grow(1)
			if iconButton(c.Key("close-whats-new"), iconClose, 16, pal.muted, "关闭更新说明").Clicked() {
				u.whatsNewOpen = false
			}
		})

		ui.Column(c).Gap(8).Padding(12, 14).Radius(10).Background(pal.hover).Children(func() {
			ui.Text(c, tl("本次更新内容")).FontSize(12).FontWeight(600).TextColor(pal.muted)
			ui.Scroll(c.Key("whats-new-notes")).MaxHeight(240).Gap(8).Children(func() {
				if rel.Intro != "" {
					ui.Text(c, tl(rel.Intro)).FontSize(12.5).TextColor(pal.muted)
				}
				renderReleaseNoteItems(c, rel.Items)
			})
		})

		ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Margin(4, 0, 0, 0).Children(func() {
			all := ui.ButtonBase(c.Key("whats-new-history")).Height(32).PaddingX(14).Radius(8).Center().FocusRing(false).Label(tl("查看历史更新"))
			all.Background(onOff(all.Hovered(), pal.hover, ui.Color{})).Children(func() {
				ui.Text(c, tl("查看历史更新")).FontSize(13).TextColor(pal.muted)
			})
			if all.Clicked() {
				u.whatsNewOpen = false
				a.openSettings(settingsGeneral)
			}
			ok := ui.ButtonBase(c.Key("whats-new-ok")).Height(32).PaddingX(16).Radius(8).Center().FocusRing(false).Label(tl("知道了"))
			ok.Background(onOff(ok.Hovered(), pal.accent.Alpha(0.9), pal.accent)).Children(func() {
				ui.Text(c, tl("知道了")).FontSize(13).FontWeight(600).TextColor(white)
			})
			if ok.Clicked() {
				u.whatsNewOpen = false
			}
		})
	})
}
