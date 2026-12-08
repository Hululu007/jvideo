package app

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	qrcode "github.com/skip2/go-qrcode"

	"douyin/internal/netease"
)

const neteaseQRPollInterval = 2 * time.Second

func (a *app) neteaseCheckAuth() {
	n := a.netease
	if n == nil || n.svc == nil || n.authChecked {
		return
	}
	n.authChecked = true
	n.signedIn = n.svc.LoggedIn()
	n.account = n.svc.CurrentAccount()

	svc := n.svc
	gen := n.authGen
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		acc, ok, err := svc.AccountInfo(ctx)
		cancel()
		if err != nil {
			return
		}
		var likes map[int64]bool
		if ok && acc.UserID > 0 {
			lctx, lcancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
			likes, _ = svc.LikeList(lctx, acc.UserID)
			lcancel()
		}
		a.post(func() {
			if a.netease != n || n.authGen != gen {
				return
			}
			n.signedIn = ok
			n.account = acc
			if likes != nil {
				n.likedIDs = likes
			}
			if ok && n.root == neteaseRootMine && !n.mineLoaded && !n.mineLoading {
				a.neteaseFetchMine(false)
			}
		})
	}()
}

func (a *app) neteaseOpenLogin() {
	n := a.ensureNetease()
	if n == nil || n.svc == nil {
		return
	}
	n.accountOpen = false
	n.loginOpen = true
	a.neteaseStartQR()
}

func (a *app) neteaseCloseLogin() {
	n := a.netease
	if n == nil {
		return
	}
	n.loginOpen = false
	n.qrGen++
	if n.qrCancel != nil {
		n.qrCancel()
		n.qrCancel = nil
	}
	n.qrLoading = false
}

func (a *app) neteaseStartQR() {
	n := a.netease
	if n == nil || n.svc == nil {
		return
	}
	if n.qrCancel != nil {
		n.qrCancel()
		n.qrCancel = nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	n.qrCancel = cancel
	n.qrGen++
	gen := n.qrGen
	n.qrLoading = true
	n.qrErr = ""
	n.qrKey = ""
	n.qrURL = ""
	n.qrBmp = nil
	n.qrStatus = netease.QRWaiting
	n.qrMsg = "正在生成登录二维码…"
	svc := n.svc

	go func() {
		gctx, gcancel := context.WithTimeout(ctx, neteaseRequestTimeout)
		qr, err := svc.QRGenerate(gctx)
		gcancel()
		var bmp *ui.Bitmap
		if err == nil {
			if pngBytes, perr := qrcode.Encode(qr.URL, qrcode.Medium, 256); perr == nil {
				if decoded, derr := ui.DecodeBitmap(pngBytes); derr == nil {
					bmp = decoded
				}
			}
		}
		a.post(func() {
			if a.netease != n || n.qrGen != gen || !n.loginOpen {
				return
			}
			n.qrLoading = false
			if err != nil {
				n.qrErr = err.Error()
				n.qrMsg = ""
				return
			}
			n.qrKey = qr.Key
			n.qrURL = qr.URL
			n.qrBmp = bmp
			n.qrStatus = netease.QRWaiting
			n.qrMsg = "请使用网易云音乐 App 扫码登录"
			a.neteasePollQR(ctx, gen, qr.Key)
		})
	}()
}

func (a *app) neteasePollQR(ctx context.Context, gen int, key string) {
	n := a.netease
	if n == nil || n.svc == nil {
		return
	}
	interval := n.qrPollInterval
	if interval <= 0 {
		interval = neteaseQRPollInterval
	}
	svc := n.svc
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			pctx, pcancel := context.WithTimeout(ctx, neteaseRequestTimeout)
			res, err := svc.QRPoll(pctx, key)
			pcancel()
			if err != nil {
				continue
			}
			a.post(func() {
				if a.netease != n || n.qrGen != gen || !n.loginOpen {
					return
				}
				n.qrStatus = res.Status
				switch res.Status {
				case netease.QRWaiting:
					n.qrMsg = "请使用网易云音乐 App 扫码登录"
				case netease.QRScanned:
					n.qrMsg = "扫码成功，请在手机上确认登录"
				case netease.QRExpired:
					n.qrMsg = "二维码已过期，请点击刷新"
				case netease.QRConfirmed:
					n.authGen++
					n.signedIn = true
					n.account = res.Account
					n.minePlaylists = nil
					n.mineLoaded = false
					n.mineLoading = false
					n.mineErr = ""
					n.likedIDs = map[int64]bool{}
					a.neteaseCloseLogin()
					name := strings.TrimSpace(res.Account.Nickname)
					if name == "" {
						name = "云村用户"
					}
					a.toast = "已登录网易云音乐：" + name
					a.neteaseFetchMine(true)
				}
			})
			if res.Status == netease.QRExpired || res.Status == netease.QRConfirmed {
				return
			}
		}
	}()
}

func (a *app) neteaseLogout() {
	n := a.netease
	if n == nil || n.svc == nil || n.logoutBusy {
		return
	}
	n.logoutBusy = true
	n.authGen++
	n.mineLoading = false
	n.mineErr = ""
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		_ = svc.Logout(ctx)
		cancel()
		a.post(func() {
			if a.netease != n {
				return
			}
			n.logoutBusy = false
			n.authGen++
			n.signedIn = false
			n.account = netease.Account{}
			n.accountOpen = false
			n.minePlaylists = nil
			n.mineLoaded = false
			n.mineLoading = false
			n.mineErr = ""
			n.likedIDs = map[int64]bool{}
			a.toast = "已退出网易云音乐登录"
		})
	}()
}

func (a *app) neteaseModalOpen() bool {
	if a.mode != modeNetease || a.netease == nil {
		return false
	}
	return a.netease.loginOpen || a.netease.accountOpen
}

func (a *app) neteaseAvatar(c *ui.Context, n *neteaseApp, rawURL, name string, size float32) {
	box := ui.Box(c).Size(size, size).Radius(size / 2).Clip().Background(pal.well).Center()
	box.Children(func() {
		if rawURL != "" && n != nil && n.img != nil {
			if bmp := n.img.getSized(rawURL, avatarEdge); bmp != nil {
				ui.Image(c, bmp).Size(size, size).Fit(ui.Cover)
				return
			}
		}
		initial := "云"
		for _, r := range strings.TrimSpace(name) {
			initial = string(r)
			break
		}
		ui.Text(c, tl(initial)).FontSize(size * 0.45).FontWeight(700).TextColor(pal.muted)
	})
}

func (a *app) neteaseAccountCapsule(c *ui.Context, nameW float32) {
	n := a.netease
	if n == nil {
		return
	}
	if n.signedIn {
		label := strings.TrimSpace(n.account.Nickname)
		if label == "" {
			label = "网易云账号"
		}
		btn := ui.ButtonBase(c.Key("netease-account")).Height(32).Padding(0, 11, 0, 5).Gap(7).Radius(16).
			AlignItems(ui.Center).FocusRing(false).Label(tl(label))
		on := n.accountOpen
		btn.Background(onOff(on || btn.Hovered(), pal.pillHoverBg, pal.pillBg)).
			Border(1, onOff(on || n.account.IsVIP(), pal.accent.Alpha(0.5), pal.pillBorder)).Children(func() {
			a.neteaseAvatar(c, n, n.account.AvatarURL, label, 22)
			ui.Text(c, tl(label)).FontSize(12.5).FontWeight(onOff(on, 600, 500)).TextColor(pal.text).SingleLine().MaxWidth(nameW)
		})
		if btn.Clicked() {
			n.accountOpen = !n.accountOpen
		}
		return
	}
	if n.svc != nil {
		btn := ui.ButtonBase(c.Key("netease-login")).Height(32).PaddingX(12).Gap(6).Radius(16).
			AlignItems(ui.Center).FocusRing(false).Label(tl("登录"))
		btn.Background(onOff(btn.Hovered(), pal.pillHoverBg, pal.pillBg)).Border(1, pal.pillBorder).Children(func() {
			ui.Icon(c, iconUser).Size(14, 14).TextColor(pal.text)
			ui.Text(c, tl("登录")).FontSize(12.5).FontWeight(500).TextColor(pal.text)
		})
		if btn.Clicked() {
			a.neteaseOpenLogin()
		}
	}
}

func (a *app) neteaseLoginDialog(c *ui.Context) {
	n := a.netease
	if a.mode != modeNetease || n == nil || !n.loginOpen {
		return
	}
	dlg := ui.DialogBase(c.Key("netease-login"), &n.loginOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.56))
		panel.Width(356).Padding(22, 24).Gap(14).Radius(18).
			AlignItems(ui.Center).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 20, 48, -12, pal.cardShadow).Label(tl("扫码登录网易云音乐"))
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Grow(1).Children(func() {
				if neteaseLogo != nil {
					ui.Image(c, neteaseLogo).Size(22, 22).Radius(6).Fit(ui.Cover)
				}
				ui.Text(c, tl("扫码登录网易云音乐")).FontSize(15.5).FontWeight(700).TextColor(pal.strong)
			})
			if iconButton(c.Key("netease-login-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
				a.neteaseCloseLogin()
			}
		})

		ui.Text(c, tl("登录后同步我喜欢的音乐、自建/收藏歌单、每日推荐与会员高音质")).
			FontSize(12).TextColor(pal.muted).TextAlign(ui.Center)

		ui.Box(c.Key("netease-qr-frame")).Size(216, 216).Padding(12).Radius(14).
			Background(white).Border(1, pal.hairline).Center().Children(func() {
			switch {
			case n.qrLoading:
				ui.Text(c, tl("正在生成二维码…")).FontSize(12.5).TextColor(ui.Hex("#555a66"))
			case n.qrErr != "":
				ui.Column(c).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, tl(n.qrErr)).FontSize(12).TextColor(neteaseAccent).TextAlign(ui.Center).MaxLines(3)
					if ui.Button(c.Key("netease-qr-retry"), tl("重新获取")).Clicked() {
						a.neteaseStartQR()
					}
				})
			case n.qrBmp != nil:
				ui.Image(c, n.qrBmp).Size(192, 192).Fit(ui.Contain)
				if n.qrStatus == netease.QRExpired {
					ui.Column(c.Key("netease-qr-expired")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
						Background(ui.RGBA(0, 0, 0, 0.74)).Center().Gap(10).Children(func() {
						ui.Text(c, tl("二维码已过期")).FontSize(13).FontWeight(600).TextColor(white)
						if ui.Button(c.Key("netease-qr-refresh"), tl("点击刷新")).Clicked() {
							a.neteaseStartQR()
						}
					})
				}
			default:
				ui.Text(c, tl("二维码准备中…")).FontSize(12.5).TextColor(ui.Hex("#555a66"))
			}
		})

		if n.qrMsg != "" {
			col := pal.muted
			weight := 500
			switch n.qrStatus {
			case netease.QRScanned:
				col = pal.accent
				weight = 600
			case netease.QRExpired:
				col = ui.Hex("#ff9f43")
			}
			ui.Text(c, tl(n.qrMsg)).FontSize(13).FontWeight(weight).TextColor(col).TextAlign(ui.Center)
		}

		ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
			if ui.Button(c.Key("netease-qr-reload"), tl("刷新二维码")).Disabled(n.qrLoading).Clicked() {
				a.neteaseStartQR()
			}
			if ui.Button(c.Key("netease-qr-cancel"), tl("取消")).Clicked() {
				a.neteaseCloseLogin()
			}
		})
	})
	if dlg.Dismissed() {
		a.neteaseCloseLogin()
	}
}

func (a *app) neteaseAccountDialog(c *ui.Context) {
	n := a.netease
	if a.mode != modeNetease || n == nil || !n.accountOpen {
		return
	}
	acc := n.account
	ui.DialogBase(c.Key("netease-acc"), &n.accountOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(320).Padding(20, 22).Gap(14).Radius(16).
			AlignItems(ui.Stretch).Background(pal.popover).Border(1, pal.popoverBd).
			Shadow(0, 18, 44, -10, pal.cardShadow).Label(tl("网易云音乐账号"))
		ui.Row(c).Gap(12).AlignItems(ui.Center).Children(func() {
			name := strings.TrimSpace(acc.Nickname)
			if name == "" {
				name = "云村用户"
			}
			a.neteaseAvatar(c, n, acc.AvatarURL, name, 48)
			ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, tl(name)).FontSize(15.5).FontWeight(700).TextColor(pal.strong).SingleLine()
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					if acc.IsVIP() {
						ui.Row(c).Height(18).PaddingX(6).Radius(4).AlignItems(ui.Center).Background(pal.accent.Alpha(0.16)).Children(func() {
							ui.Text(c, tl("黑胶 VIP")).FontSize(10.5).FontWeight(600).TextColor(pal.accent)
						})
					} else {
						ui.Text(c, tl("普通会员")).FontSize(11.5).TextColor(pal.muted)
					}
				})
			})
			if iconButton(c.Key("netease-acc-close"), iconClose, 16, pal.muted, "关闭").Clicked() {
				n.accountOpen = false
			}
		})

		if acc.Signature != "" {
			ui.Text(c, tl(acc.Signature)).FontSize(12).TextColor(pal.muted).MaxLines(2)
		}

		ui.Box(c).Height(1).Background(pal.hairline)

		ui.Row(c).Gap(16).AlignItems(ui.Center).Children(func() {
			if acc.UserID > 0 {
				ui.Text(c, fmt.Sprintf("UID %d", acc.UserID)).FontSize(12).TextColor(pal.faint)
			}
			ui.Spacer(c)
			ui.Text(c, tl(fmt.Sprintf("红心 %d 首", len(n.likedIDs)))).FontSize(12).TextColor(pal.muted)
		})

		ui.Row(c).Gap(10).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			if ui.Button(c.Key("netease-acc-logout"), tl(onOff(n.logoutBusy, "退出中…", "退出登录"))).Disabled(n.logoutBusy).Clicked() {
				a.neteaseLogout()
			}
		})
	})
}
