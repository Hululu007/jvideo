package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/installer"
)

//go:embed logo.png
var logoPNG []byte

const (
	winWidth  = 560
	winHeight = 480
)

var (
	logoOnce sync.Once
	logoBmp  *ui.Bitmap
)

func appLogo() *ui.Bitmap {
	logoOnce.Do(func() {
		if img, err := png.Decode(bytes.NewReader(logoPNG)); err == nil {
			logoBmp = ui.NewBitmap(img)
		}
	})
	return logoBmp
}

func mustSVG(s string) *ui.SVG { return ui.MustParseSVG([]byte(s)) }

var (
	iconSun         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="4"/><path d="M12 2v2M12 20v2M4.93 4.93l1.41 1.41M17.66 17.66l1.41 1.41M2 12h2M20 12h2M4.93 19.07l1.41-1.41M17.66 6.34l1.41-1.41"/></svg>`)
	iconMoon        = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M20.985 12.486a9 9 0 1 1-9.473-9.472c.405-.022.617.46.402.803a6 6 0 0 0 8.268 8.268c.344-.215.825-.004.803.401"/></svg>`)
	iconMin         = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M5 12h14"/></svg>`)
	iconClose       = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round"><path d="M18 6 6 18M6 6l12 12"/></svg>`)
	iconChevronDown = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m6 9 6 6 6-6"/></svg>`)
	iconChevronUp   = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><path d="m18 15-6-6-6 6"/></svg>`)
	iconFolder      = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M20 20a2 2 0 0 0 2-2V8a2 2 0 0 0-2-2h-7.9a2 2 0 0 1-1.69-.9L9.6 3.9A2 2 0 0 0 7.93 3H4a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2Z"/></svg>`)
	iconCheck       = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round" stroke-linejoin="round"><path d="M20 6 9 17l-5-5"/></svg>`)
	iconAlert       = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="10"/><line x1="12" y1="8" x2="12" y2="12"/><line x1="12" y1="16" x2="12.01" y2="16"/></svg>`)
	iconTrash       = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="M3 6h18M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6m3 0V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2"/></svg>`)
	iconSparkle     = mustSVG(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="m12 3-1.9 5.8a2 2 0 0 1-1.3 1.3L3 12l5.8 1.9a2 2 0 0 1 1.3 1.3L12 21l1.9-5.8a2 2 0 0 1 1.3-1.3L21 12l-5.8-1.9a2 2 0 0 1-1.3-1.3Z"/></svg>`)
)

type setupPalette struct {
	dark          bool
	bgHex         string
	bg            ui.Color
	card          ui.Color
	cardAlt       ui.Color
	popover       ui.Color
	border        ui.Color
	inputBg       ui.Color
	inputBorder   ui.Color
	inputFocus    ui.Color
	text          ui.Color
	strong        ui.Color
	muted         ui.Color
	faint         ui.Color
	hover         ui.Color
	press         ui.Color
	accent        ui.Color
	accentHover   ui.Color
	accentSoft    ui.Color
	danger        ui.Color
	dangerHover   ui.Color
	dangerSoft    ui.Color
	success       ui.Color
	successSoft   ui.Color
	warning       ui.Color
	warningSoft   ui.Color
	shadow        ui.Color
	accentShadow  ui.Color
	veil          []ui.GradientStop
}

var (
	white    = ui.RGB(255, 255, 255)
	darkPal  = setupPalette{
		dark:         true,
		bgHex:        "#0b0c10",
		bg:           ui.Hex("#0b0c10"),
		card:         ui.Hex("#151720"),
		cardAlt:      ui.Hex("#1a1c27"),
		popover:      ui.Hex("#1c1e28"),
		border:       ui.RGBA(255, 255, 255, 0.09),
		inputBg:      ui.Hex("#0f1016"),
		inputBorder:  ui.RGBA(255, 255, 255, 0.12),
		inputFocus:   ui.RGBA(254, 44, 85, 0.65),
		text:         ui.RGBA(255, 255, 255, 0.92),
		strong:       white,
		muted:        ui.RGBA(255, 255, 255, 0.58),
		faint:        ui.RGBA(255, 255, 255, 0.36),
		hover:        ui.RGBA(255, 255, 255, 0.07),
		press:        ui.RGBA(255, 255, 255, 0.12),
		accent:       ui.Hex("#fe2c55"),
		accentHover:  ui.Hex("#ff4267"),
		accentSoft:   ui.RGBA(254, 44, 85, 0.14),
		danger:       ui.Hex("#ef4444"),
		dangerHover:  ui.Hex("#f87171"),
		dangerSoft:   ui.RGBA(239, 68, 68, 0.14),
		success:      ui.Hex("#22c55e"),
		successSoft:  ui.RGBA(34, 197, 94, 0.14),
		warning:      ui.Hex("#f59e0b"),
		warningSoft:  ui.RGBA(245, 158, 11, 0.14),
		shadow:       ui.RGBA(0, 0, 0, 0.55),
		accentShadow: ui.RGBA(254, 44, 85, 0.32),
		veil: []ui.GradientStop{
			{Color: ui.RGBA(254, 44, 85, 0.11), At: 0},
			{Color: ui.RGBA(96, 128, 235, 0.06), At: 0.42},
			{Color: ui.Hex("#0b0c10"), At: 1},
		},
	}
	lightPal = setupPalette{
		dark:         false,
		bgHex:        "#f5f7fb",
		bg:           ui.Hex("#f5f7fb"),
		card:         ui.Hex("#ffffff"),
		cardAlt:      ui.Hex("#f8f9fc"),
		popover:      ui.Hex("#ffffff"),
		border:       ui.RGBA(15, 23, 42, 0.08),
		inputBg:      ui.Hex("#f8fafc"),
		inputBorder:  ui.RGBA(15, 23, 42, 0.11),
		inputFocus:   ui.RGBA(254, 44, 85, 0.55),
		text:         ui.RGBA(17, 20, 30, 0.92),
		strong:       ui.Hex("#11141e"),
		muted:        ui.RGBA(17, 20, 30, 0.56),
		faint:        ui.RGBA(17, 20, 30, 0.38),
		hover:        ui.RGBA(15, 23, 42, 0.05),
		press:        ui.RGBA(15, 23, 42, 0.09),
		accent:       ui.Hex("#fe2c55"),
		accentHover:  ui.Hex("#e62248"),
		accentSoft:   ui.RGBA(254, 44, 85, 0.10),
		danger:       ui.Hex("#dc2626"),
		dangerHover:  ui.Hex("#b91c1c"),
		dangerSoft:   ui.RGBA(220, 38, 38, 0.10),
		success:      ui.Hex("#16a34a"),
		successSoft:  ui.RGBA(22, 163, 74, 0.10),
		warning:      ui.Hex("#d97706"),
		warningSoft:  ui.RGBA(217, 119, 6, 0.10),
		shadow:       ui.RGBA(15, 23, 42, 0.10),
		accentShadow: ui.RGBA(254, 44, 85, 0.24),
		veil: []ui.GradientStop{
			{Color: ui.RGBA(254, 44, 85, 0.07), At: 0},
			{Color: ui.Hex("#fafbfe"), At: 0.45},
			{Color: ui.Hex("#eef2f8"), At: 1},
		},
	}
)

func paletteFor(dark bool) setupPalette {
	if dark {
		return darkPal
	}
	return lightPal
}

func (s *setupApp) view(c *ui.Context) {
	if !s.themePicked && s.win != nil {
		s.dark = mygo.Theme.IsDark()
	}
	pal := paletteFor(s.dark)
	if s.win != nil && s.winBg != pal.bgHex {
		s.winBg = pal.bgHex
		s.win.SetBackgroundColor(pal.bgHex)
	}

	var t ui.Theme
	if pal.dark {
		t = *ui.DarkTheme()
		t.Surface = ui.Hex("#222531")
		t.SurfaceHover = ui.Hex("#2c3040")
		t.SurfacePressed = ui.Hex("#353a4d")
	} else {
		t = *ui.LightTheme()
		t.Surface = ui.Hex("#f1f3f8")
		t.SurfaceHover = ui.Hex("#e7eaf2")
		t.SurfacePressed = ui.Hex("#dce0eb")
	}
	t.Background = pal.popover
	t.Border = pal.border
	t.Text = pal.text
	t.TextMuted = pal.muted
	t.Accent = pal.accent
	t.AccentHover = pal.accentHover
	t.AccentText = white
	t.Selection = pal.accent.Alpha(0.32)
	t.Radius = 8
	t.Spacing = 4
	t.FontSize = 13
	t.Font = appFont
	c.SetTheme(&t)
	c.SetMenuPresentation(ui.PopoverMenus)

	s.mu.Lock()
	screen := s.screen
	prog := s.progress
	errMsg := s.errMsg
	s.mu.Unlock()

	root := ui.Box(c.Key("setup-root")).Fill().Background(pal.bg)
	root.Children(func() {
		// Subtle ambient gradient veil matching Jvideo's signature backdrop.
		ui.Box(c.Key("veil")).Absolute().Top(0).Left(0).Right(0).Bottom(0).
			RadialGradient(ui.RadialGradient{Center: ui.Point{X: 0.5, Y: 0.14}, Oklab: true, Stops: pal.veil}).PassThrough()

		ui.Column(c.Key("frame")).Fill().Children(func() {
			s.titleBar(c, pal, screen)
			body := ui.Column(c.Key("body")).Grow(1).Padding(6, 28, 22, 28).Gap(14).Justify(ui.Center)
			body.Children(func() {
				switch screen {
				case screenInstallReady:
					s.installReadyView(c, pal)
				case screenConfirmClose:
					s.confirmCloseView(c, pal)
				case screenInstalling:
					s.progressView(c, pal, "正在安装 Jvideo", prog)
				case screenInstallDone:
					s.installDoneView(c, pal)
				case screenUninstallReady:
					s.uninstallReadyView(c, pal)
				case screenUninstalling:
					s.progressView(c, pal, "正在卸载 Jvideo", prog)
				case screenUninstallDone:
					s.uninstallDoneView(c, pal)
				case screenError:
					s.errorView(c, pal, errMsg)
				}
			})
		})
	})
}

func (s *setupApp) titleBar(c *ui.Context, pal setupPalette, screen setupScreen) {
	busy := screen == screenInstalling || screen == screenUninstalling
	bar := ui.Row(c.Key("titlebar")).Height(44).Padding(0, 14, 0, 18).AlignItems(ui.Center).Gap(8)
	bar.Children(func() {
		// Drag zone covers the left title area.
		drag := ui.Row(c.Key("drag-zone")).Grow(1).Height(44).AlignItems(ui.Center).Gap(8).DragWindow()
		drag.Children(func() {
			label := "Jvideo 安装向导"
			if s.uninstallMode {
				label = "Jvideo 卸载向导"
			}
			ui.Text(c, label).FontSize(12).FontWeight(500).TextColor(pal.muted).SingleLine()
		})

		// Theme toggle button.
		themeIcon := iconSun
		themeTip := "切换到浅色主题"
		if !pal.dark {
			themeIcon = iconMoon
			themeTip = "切换到深色主题"
		}
		if winIconButton(c, "theme-toggle", themeIcon, pal, false, themeTip).Clicked() {
			s.dark = !s.dark
			s.themePicked = true
		}

		// Minimize button.
		if winIconButton(c, "win-min", iconMin, pal, false, "最小化").Clicked() && s.win != nil {
			s.win.Minimize()
		}

		// Close button (disabled during active file writes).
		closeBtn := winIconButton(c, "win-close", iconClose, pal, true, "关闭")
		if busy {
			closeBtn.Disabled(true).Opacity(0.35)
		} else if closeBtn.Clicked() {
			s.quit()
		}
	})
}

func winIconButton(c *ui.Context, key string, ic *ui.SVG, pal setupPalette, dangerHover bool, label string) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Size(28, 28).Center().Radius(8).Label(label).FocusRing(false)
	bg := ui.Transparent
	fg := pal.muted
	if b.Hovered() {
		if dangerHover {
			bg = pal.danger
			fg = white
		} else {
			bg = pal.hover
			fg = pal.strong
		}
	}
	b.Background(b.AnimateColor("bg", bg, ui.Animation{Duration: 120 * time.Millisecond}))
	return b.Children(func() {
		ui.Icon(c, ic).Size(14, 14).TextColor(fg)
	}).Tooltip(label)
}

func (s *setupApp) heroHeader(c *ui.Context, pal setupPalette, title, subtitle string) {
	ui.Row(c.Key("hero")).AlignItems(ui.Center).Gap(16).Children(func() {
		iconBox := ui.Box(c.Key("logo-box")).Size(58, 58).Radius(16).Clip().
			Background(pal.card).Border(1, pal.border).Shadow(0, 10, 26, -6, pal.shadow).Shrink(0)
		iconBox.Children(func() {
			if bmp := appLogo(); bmp != nil {
				ui.Image(c, bmp).Fill().Fit(ui.Cover)
			}
		})
		ui.Column(c.Key("hero-text")).Grow(1).MinWidth(0).Gap(4).Children(func() {
			ui.Row(c.Key("hero-title-row")).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, title).FontSize(22).FontWeight(700).TextColor(pal.strong).SingleLine()
				if s.version != "" {
					ui.Box(c.Key("ver-pill")).Padding(2, 8).Radius(999).Background(pal.accentSoft).Children(func() {
						ui.Text(c, "v"+s.version).FontSize(11.5).FontWeight(600).TextColor(pal.accent).SingleLine()
					})
				}
			})
			ui.Text(c, subtitle).FontSize(12.5).TextColor(pal.muted).SingleLine()
		})
	})
}

func (s *setupApp) installReadyView(c *ui.Context, pal setupPalette) {
	s.refreshDiskSpace()
	s.heroHeader(c, pal, "Jvideo", "抖音 · 红果短剧 · 哔哩哔哩 原生桌面客户端")

	if s.existing.Found {
		msg := "检测到本机已安装 Jvideo，将自动保留配置并覆盖升级"
		if s.existing.Version != "" {
			msg = fmt.Sprintf("检测到已安装 Jvideo v%s，将自动保留配置并升级", s.existing.Version)
		}
		ui.Row(c.Key("upgrade-banner")).Padding(9, 12).Radius(10).Gap(8).AlignItems(ui.Center).
			Background(pal.accentSoft).Border(1, pal.accent.Alpha(0.22)).Children(func() {
			ui.Icon(c, iconSparkle).Size(14, 14).TextColor(pal.accent).Shrink(0)
			ui.Text(c, msg).FontSize(12).TextColor(pal.text).Grow(1).Shrink(1).MinWidth(0).SingleLine()
		})
	}

	// Main action card.
	card := ui.Column(c.Key("install-card")).Padding(16).Gap(12).Radius(16).
		Background(pal.card).Border(1, pal.border).Shadow(0, 12, 32, -8, pal.shadow)
	card.Children(func() {
		ctaLabel := "立即安装"
		if s.existing.Found {
			ctaLabel = "立即升级"
		}
		cta := primaryButton(c, "start-install", ctaLabel, pal.accent, pal.accentHover, pal.accentShadow)
		if cta.Clicked() {
			s.startInstall(false)
		}

		// Expandable custom options header.
		toggle := ui.ButtonBase(c.Key("toggle-custom")).Height(32).Padding(0, 6).Radius(8).
			AlignItems(ui.Center).Justify(ui.SpaceBetween).FocusRing(false).Label("自定义安装选项")
		if toggle.Hovered() {
			toggle.Background(pal.hover)
		}
		toggle.Children(func() {
			ui.Row(c.Key("custom-left")).AlignItems(ui.Center).Gap(6).Grow(1).MinWidth(0).Children(func() {
				ui.Icon(c, iconFolder).Size(14, 14).TextColor(pal.muted).Shrink(0)
				ui.Text(c, "自定义安装选项").FontSize(12.5).FontWeight(500).TextColor(pal.text).SingleLine()
				if !s.customOpen {
					ui.Text(c, "· "+s.installDir).FontSize(11.5).TextColor(pal.faint).Grow(1).Shrink(1).MinWidth(0).SingleLine()
				}
			})
			chev := iconChevronDown
			if s.customOpen {
				chev = iconChevronUp
			}
			ui.Icon(c, chev).Size(14, 14).TextColor(pal.muted).Shrink(0)
		})
		if toggle.Clicked() {
			s.customOpen = !s.customOpen
		}

		if s.customOpen {
			ui.Box(c.Key("custom-sep")).Height(1).Background(pal.border)

			// Directory picker row.
			ui.Column(c.Key("dir-section")).Gap(6).Children(func() {
				ui.Row(c.Key("dir-row")).Gap(8).AlignItems(ui.Center).Children(func() {
					focused := c.Focused(s.dirInput)
					bd := pal.inputBorder
					if focused {
						bd = pal.inputFocus
					}
					box := ui.Row(c.Key("dir-input-box")).Grow(1).Height(34).Padding(0, 10).Radius(9).
						AlignItems(ui.Center).Background(pal.inputBg).Border(1, bd)
					box.Children(func() {
						in := ui.TextInputBase(c.Key("install-dir-input"), &s.installDir).Bind(&s.dirInput).
							Grow(1).MinWidth(0).FontSize(12.5).TextColor(pal.text).Placeholder("输入或选择安装目录").
							PlaceholderColor(pal.faint).Label("安装目录")
						if in.Changed() {
							s.refreshDiskSpace()
						}
					})
					if secondaryButton(c, "browse-dir", "浏览…", pal).Height(34).Padding(0, 14).Clicked() {
						s.browseDir()
					}
				})

				// Disk space summary.
				var parts []string
				if s.bundle != nil && s.bundle.Meta.InstalledSize > 0 {
					parts = append(parts, "预计占用 "+installer.FormatBytes(uint64(s.bundle.Meta.InstalledSize)))
				}
				if s.freeBytesOK {
					parts = append(parts, "目标磁盘可用 "+installer.FormatBytes(s.freeBytes))
				}
				if len(parts) > 0 {
					ui.Text(c, strings.Join(parts, "  ·  ")).FontSize(11.5).TextColor(pal.faint).SingleLine()
				}
			})

			// Option checkboxes row.
			ui.Row(c.Key("options-row")).Gap(18).AlignItems(ui.Center).Children(func() {
				optionCheck(c, "opt-desktop", "创建桌面快捷方式", &s.desktopShortcut, pal)
				optionCheck(c, "opt-startmenu", "开始菜单快捷方式", &s.startMenuShortcut, pal)
			})
		}
	})

	// Footer hint.
	ui.Row(c.Key("footer-hint")).Justify(ui.SpaceBetween).AlignItems(ui.Center).Padding(0, 4).Children(func() {
		ui.Text(c, "仅安装到当前用户目录，无需管理员权限").FontSize(11.5).TextColor(pal.faint).SingleLine()
		ui.Text(c, "右键输入框可复制粘贴").FontSize(11.5).TextColor(pal.faint).SingleLine()
	})
}

func (s *setupApp) confirmCloseView(c *ui.Context, pal setupPalette) {
	action := "安装"
	if s.uninstallMode {
		action = "卸载"
	}
	card := ui.Column(c.Key("confirm-close-card")).Padding(24).Gap(16).Radius(16).
		Background(pal.card).Border(1, pal.border).Shadow(0, 12, 32, -8, pal.shadow)
	card.Children(func() {
		ui.Row(c.Key("cc-head")).Gap(14).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("cc-badge")).Size(44, 44).Radius(12).Center().Background(pal.warningSoft).Shrink(0).Children(func() {
				ui.Icon(c, iconAlert).Size(22, 22).TextColor(pal.warning)
			})
			ui.Column(c.Key("cc-titles")).Gap(3).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, "检测到 Jvideo 正在运行").FontSize(17).FontWeight(700).TextColor(pal.strong)
				ui.Text(c, fmt.Sprintf("需要关闭正在运行的 Jvideo 后才能继续%s。", action)).FontSize(12.5).TextColor(pal.muted)
			})
		})
		ui.Row(c.Key("cc-actions")).Gap(10).Justify(ui.End).Children(func() {
			if secondaryButton(c, "cc-back", "返回", pal).Height(38).Padding(0, 18).Clicked() {
				if s.uninstallMode {
					s.screen = screenUninstallReady
				} else {
					s.screen = screenInstallReady
				}
			}
			if primaryButton(c, "cc-continue", "关闭 Jvideo 并继续", pal.accent, pal.accentHover, pal.accentShadow).Height(38).Padding(0, 20).Clicked() {
				if s.uninstallMode {
					s.startUninstall(true)
				} else {
					s.startInstall(true)
				}
			}
		})
	})
}

func (s *setupApp) progressView(c *ui.Context, pal setupPalette, heading string, prog installer.Progress) {
	frac := prog.Fraction
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	pct := int(math.Round(float64(frac) * 100))

	card := ui.Column(c.Key("progress-card")).Padding(24).Gap(18).Radius(16).
		Background(pal.card).Border(1, pal.border).Shadow(0, 12, 32, -8, pal.shadow)
	card.Children(func() {
		ui.Row(c.Key("prog-head")).AlignItems(ui.Center).Gap(14).Children(func() {
			iconBox := ui.Box(c.Key("prog-logo")).Size(46, 46).Radius(13).Clip().
				Background(pal.cardAlt).Border(1, pal.border).Shrink(0)
			iconBox.Children(func() {
				if bmp := appLogo(); bmp != nil {
					ui.Image(c, bmp).Fill().Fit(ui.Cover)
				}
			})
			ui.Column(c.Key("prog-titles")).Grow(1).MinWidth(0).Gap(3).Children(func() {
				ui.Text(c, heading).FontSize(17).FontWeight(700).TextColor(pal.strong).SingleLine()
				stage := prog.Stage
				if stage == "" {
					stage = "正在处理…"
				}
				ui.Text(c, stage).FontSize(12.5).TextColor(pal.muted).SingleLine()
			})
			ui.Text(c, fmt.Sprintf("%d%%", pct)).FontSize(22).FontWeight(700).TextColor(pal.accent).SingleLine()
		})

		// Smooth animated progress bar.
		track := ui.Box(c.Key("prog-track")).Height(8).Radius(999).Clip().Background(pal.hover)
		animFrac := track.AnimateTo("frac", frac, ui.Animation{Duration: 180 * time.Millisecond})
		track.Draw(func(p *ui.Painter, r ui.Rect) {
			w := r.W * animFrac
			if w > 0 {
				if w < r.H {
					w = r.H
				}
				p.Fill(ui.Rect{X: r.X, Y: r.Y, W: w, H: r.H}, pal.accent, r.H/2)
			}
		})

		detail := prog.Detail
		if detail == "" {
			detail = "请稍候，很快就好…"
		}
		ui.Text(c, detail).FontSize(11.5).TextColor(pal.faint).SingleLine()
	})
}

func (s *setupApp) installDoneView(c *ui.Context, pal setupPalette) {
	dir := s.finalInstallDir
	if dir == "" {
		dir = s.installDir
	}
	card := ui.Column(c.Key("done-card")).Padding(24).Gap(18).Radius(16).
		Background(pal.card).Border(1, pal.border).Shadow(0, 12, 32, -8, pal.shadow)
	card.Children(func() {
		ui.Row(c.Key("done-head")).Gap(14).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("done-badge")).Size(48, 48).Radius(14).Center().Background(pal.successSoft).Shrink(0).Children(func() {
				ui.Icon(c, iconCheck).Size(24, 24).TextColor(pal.success)
			})
			ui.Column(c.Key("done-titles")).Gap(3).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, "Jvideo 安装完成").FontSize(19).FontWeight(700).TextColor(pal.strong)
				ui.Text(c, "已准备就绪，随时畅享抖音、红果短剧与哔哩哔哩。").FontSize(12.5).TextColor(pal.muted)
			})
		})

		ui.Column(c.Key("done-path-box")).Padding(10, 12).Radius(10).Gap(3).
			Background(pal.cardAlt).Border(1, pal.border).Children(func() {
			ui.Text(c, "安装位置").FontSize(11).TextColor(pal.faint)
			ui.Text(c, dir).FontSize(12).TextColor(pal.text).Selectable()
		})

		ui.Row(c.Key("done-actions")).Gap(10).Children(func() {
			if primaryButton(c, "done-launch", "立即启动 Jvideo", pal.accent, pal.accentHover, pal.accentShadow).Grow(1).Clicked() {
				s.launchAndQuit()
			}
			if secondaryButton(c, "done-close", "完成", pal).Height(42).Padding(0, 22).Clicked() {
				s.quit()
			}
		})
	})
}

func (s *setupApp) uninstallReadyView(c *ui.Context, pal setupPalette) {
	s.heroHeader(c, pal, "卸载 Jvideo", "将从当前计算机移除 Jvideo 及其快捷方式")

	card := ui.Column(c.Key("uninst-card")).Padding(18).Gap(14).Radius(16).
		Background(pal.card).Border(1, pal.border).Shadow(0, 12, 32, -8, pal.shadow)
	card.Children(func() {
		ui.Column(c.Key("uninst-dir")).Padding(10, 12).Radius(10).Gap(3).
			Background(pal.cardAlt).Border(1, pal.border).Children(func() {
			ui.Text(c, "安装目录").FontSize(11).TextColor(pal.faint)
			ui.Text(c, s.installDir).FontSize(12).TextColor(pal.text).Selectable()
		})

		ui.Row(c.Key("uninst-userdata-row")).Padding(10, 12).Radius(10).Gap(10).AlignItems(ui.Center).
			Background(pal.cardAlt).Border(1, pal.border).Children(func() {
			ui.Column(c.Key("uu-text")).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, "同时清除本机设置与缓存数据").FontSize(13).FontWeight(500).TextColor(pal.text)
				ui.Text(c, "不勾选则保留偏好与登录状态，重装后可自动恢复").FontSize(11.5).TextColor(pal.faint)
			})
			ui.Switch(c.Key("opt-userdata"), &s.removeUserData).Label("同时清除本机设置与缓存数据")
		})

		ui.Row(c.Key("uninst-actions")).Gap(10).Children(func() {
			if secondaryButton(c, "uninst-cancel", "取消", pal).Height(42).Padding(0, 22).Clicked() {
				s.quit()
			}
			btn := primaryButton(c, "uninst-confirm", "确认卸载", pal.danger, pal.dangerHover, pal.dangerSoft).Grow(1)
			if btn.Clicked() {
				s.startUninstall(false)
			}
		})
	})
}

func (s *setupApp) uninstallDoneView(c *ui.Context, pal setupPalette) {
	card := ui.Column(c.Key("uninst-done-card")).Padding(24).Gap(18).Radius(16).
		Background(pal.card).Border(1, pal.border).Shadow(0, 12, 32, -8, pal.shadow)
	card.Children(func() {
		ui.Row(c.Key("ud-head")).Gap(14).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("ud-badge")).Size(48, 48).Radius(14).Center().Background(pal.successSoft).Shrink(0).Children(func() {
				ui.Icon(c, iconTrash).Size(22, 22).TextColor(pal.success)
			})
			ui.Column(c.Key("ud-titles")).Gap(3).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, "已卸载 Jvideo").FontSize(19).FontWeight(700).TextColor(pal.strong)
				ui.Text(c, "应用文件、快捷方式及系统卸载项已清理完成。").FontSize(12.5).TextColor(pal.muted)
			})
		})
		if primaryButton(c, "ud-close", "完成", pal.accent, pal.accentHover, pal.accentShadow).Clicked() {
			s.quit()
		}
	})
}

func (s *setupApp) errorView(c *ui.Context, pal setupPalette, errMsg string) {
	title := "安装未能完成"
	if s.uninstallMode {
		title = "卸载未能完成"
	}
	card := ui.Column(c.Key("err-card")).Padding(24).Gap(16).Radius(16).
		Background(pal.card).Border(1, pal.border).Shadow(0, 12, 32, -8, pal.shadow)
	card.Children(func() {
		ui.Row(c.Key("err-head")).Gap(14).AlignItems(ui.Center).Children(func() {
			ui.Box(c.Key("err-badge")).Size(46, 46).Radius(13).Center().Background(pal.dangerSoft).Shrink(0).Children(func() {
				ui.Icon(c, iconAlert).Size(22, 22).TextColor(pal.danger)
			})
			ui.Column(c.Key("err-titles")).Gap(3).Grow(1).MinWidth(0).Children(func() {
				ui.Text(c, title).FontSize(18).FontWeight(700).TextColor(pal.strong)
				ui.Text(c, "请查看下方原因后重试。").FontSize(12.5).TextColor(pal.muted)
			})
		})
		ui.Box(c.Key("err-detail")).Padding(10, 12).Radius(10).Background(pal.cardAlt).Border(1, pal.border).Children(func() {
			ui.Text(c, errMsg).FontSize(12).TextColor(pal.danger).Selectable()
		})
		ui.Row(c.Key("err-actions")).Gap(10).Justify(ui.End).Children(func() {
			if secondaryButton(c, "err-close", "关闭", pal).Height(38).Padding(0, 18).Clicked() {
				s.quit()
			}
			if primaryButton(c, "err-retry", "重试", pal.accent, pal.accentHover, pal.accentShadow).Height(38).Padding(0, 22).Clicked() {
				if s.uninstallMode {
					s.screen = screenUninstallReady
				} else {
					s.screen = screenInstallReady
				}
			}
		})
	})
}

func primaryButton(c *ui.Context, key, label string, bg, hover, shadow ui.Color) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Height(42).Center().Radius(11).Label(label).FocusRing(false)
	fill := bg
	if b.Hovered() {
		fill = hover
	}
	b.Background(b.AnimateColor("bg", fill, ui.Animation{Duration: 120 * time.Millisecond})).
		Shadow(0, 8, 20, -6, shadow)
	return b.Children(func() {
		ui.Text(c, label).FontSize(14).FontWeight(600).TextColor(white).SingleLine()
	})
}

func secondaryButton(c *ui.Context, key, label string, pal setupPalette) ui.Element {
	b := ui.ButtonBase(c.Key(key)).Center().Radius(10).Label(label).FocusRing(false).Border(1, pal.border)
	fill := pal.cardAlt
	if b.Hovered() {
		fill = pal.hover
	}
	b.Background(b.AnimateColor("bg", fill, ui.Animation{Duration: 120 * time.Millisecond}))
	return b.Children(func() {
		ui.Text(c, label).FontSize(13).FontWeight(500).TextColor(pal.text).SingleLine()
	})
}

func optionCheck(c *ui.Context, key, label string, val *bool, pal setupPalette) {
	b := ui.ButtonBase(c.Key(key)).Role(ui.RoleCheckBox).Checked(*val).Label(label).
		Gap(8).AlignItems(ui.Center).Padding(3, 2).Radius(6).FocusRing(false)
	b.Children(func() {
		box := ui.Box(c.Key(key+"-box")).Size(16, 16).Radius(5).Center().Shrink(0)
		if *val {
			box.Background(pal.accent).Children(func() {
				ui.Icon(c, iconCheck).Size(11, 11).TextColor(white)
			})
		} else {
			box.Background(pal.inputBg).Border(1.2, pal.inputBorder)
		}
		ui.Text(c, label).FontSize(12.5).TextColor(pal.text).SingleLine()
	})
	if b.Clicked() {
		*val = !*val
	}
}
