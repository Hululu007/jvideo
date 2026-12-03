package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/netease"
)

// settings are what the app keeps between launches: the choices of the
// settings dialog, and of the bar under the video that are the same ones
// (连播, the bullet comments, the definition, the volume). They live beside
// the login's cookies, and are saved as soon as one changes.
type settings struct {
	AutoNext       bool     `json:"autoNext"`
	SkipLive       bool     `json:"skipLive,omitempty"`
	LoudnessNorm   bool     `json:"loudnessNorm,omitempty"` // 音量均衡
	Danmaku        bool     `json:"danmaku"`
	DanmakuSpeed   float64  `json:"danmakuSpeed,omitempty"`
	DanmakuSize    float32  `json:"danmakuSize,omitempty"`
	DanmakuWeight  int      `json:"danmakuWeight,omitempty"`
	DanmakuStroke  string   `json:"danmakuStroke,omitempty"`
	DanmakuOpacity float32  `json:"danmakuOpacity,omitempty"`
	DanmakuArea    float32  `json:"danmakuArea,omitempty"`
	DanmakuMerge   *bool    `json:"danmakuMerge,omitempty"` // nil or true folds repeats into one, as 来了×12
	DanmakuBlock   []string `json:"danmakuBlock,omitempty"` // words whose bullet comments are not shown
	Quality        string   `json:"quality"`                // "" or 智能 for Douyin's pick
	LiveQuality    string   `json:"liveQuality,omitempty"`  // "" or 智能 for live default
	Volume         float64  `json:"volume"`
	PlaybackSpeed  float64  `json:"playbackSpeed"`
	SpeedStep      float64  `json:"speedStep,omitempty"` // 调速步进 of the speed keys
	Muted           bool     `json:"muted"`
	AutoCheckUpdate *bool    `json:"autoCheckUpdate,omitempty"` // nil or true enables automatic update checks
	Theme          string   `json:"theme,omitempty"`     // "", "light", or "dark"
	StartPage      string   `json:"startPage,omitempty"` // "" (推荐), "picks", "follow", "friends", "live", "drama"
	Mode           string   `json:"mode,omitempty"`
	NeteaseQuality string   `json:"neteaseQuality,omitempty"`
	HGDirect      *bool   `json:"hgDirect,omitempty"`
	HGSignerURL   string  `json:"hgSignerURL,omitempty"`
	HGSignerToken string  `json:"hgSignerToken,omitempty"`
	SubtitleSize  float32 `json:"subtitleSize,omitempty"` // 字幕大小, a scale of subSizes; 0 for 标准
	SeeThrough    float64 `json:"seeThrough,omitempty"`   // the pinned window's and 小窗's 透明度, 0 to maxSeeThrough
	CloseAction   string  `json:"closeAction,omitempty"`  // "", "ask", "tray", or "quit"
	CloseToTray   bool    `json:"closeToTray,omitempty"`  // legacy alias for closeAction == "tray"
	UIScale       float32 `json:"uiScale,omitempty"`      // 界面大小, one of uiScales; 0 for 100%

	// KeyBindings are the shortcuts bound to other keys than their defaults,
	// by keyAction id, as "speedUp": "Shift+Period"; "" for none.
	KeyBindings map[string]string `json:"keyBindings,omitempty"`
	// BossKey is the global boss key combo (e.g. "Alt+Backquote"); "" when unset.
	BossKey string `json:"bossKey,omitempty"`
}

func (s settings) equal(other settings) bool {
	d1, d2 := true, true
	if s.HGDirect != nil {
		d1 = *s.HGDirect
	}
	if other.HGDirect != nil {
		d2 = *other.HGDirect
	}
	eqBoolPtr := func(a, b *bool, def bool) bool {
		va, vb := def, def
		if a != nil {
			va = *a
		}
		if b != nil {
			vb = *b
		}
		return va == vb
	}
	return s.AutoNext == other.AutoNext &&
		s.SkipLive == other.SkipLive &&
		s.LoudnessNorm == other.LoudnessNorm &&
		s.Danmaku == other.Danmaku &&
		s.DanmakuSpeed == other.DanmakuSpeed &&
		s.DanmakuSize == other.DanmakuSize &&
		s.DanmakuWeight == other.DanmakuWeight &&
		s.DanmakuStroke == other.DanmakuStroke &&
		s.DanmakuOpacity == other.DanmakuOpacity &&
		s.DanmakuArea == other.DanmakuArea &&
		eqBoolPtr(s.DanmakuMerge, other.DanmakuMerge, true) &&
		slices.Equal(s.DanmakuBlock, other.DanmakuBlock) &&
		s.Quality == other.Quality &&
		s.LiveQuality == other.LiveQuality &&
		s.Volume == other.Volume &&
		s.PlaybackSpeed == other.PlaybackSpeed &&
		s.SpeedStep == other.SpeedStep &&
		s.Muted == other.Muted &&
		eqBoolPtr(s.AutoCheckUpdate, other.AutoCheckUpdate, true) &&
		s.Theme == other.Theme &&
		s.StartPage == other.StartPage &&
		s.Mode == other.Mode &&
		s.NeteaseQuality == other.NeteaseQuality &&
		d1 == d2 &&
		s.HGSignerURL == other.HGSignerURL &&
		s.HGSignerToken == other.HGSignerToken &&
		s.SubtitleSize == other.SubtitleSize &&
		s.SeeThrough == other.SeeThrough &&
		s.CloseAction == other.CloseAction &&
		s.CloseToTray == other.CloseToTray &&
		s.UIScale == other.UIScale &&
		maps.Equal(s.KeyBindings, other.KeyBindings) &&
		s.BossKey == other.BossKey
}

// defaultSettings are a first launch's. HGDirect stays nil so unmarshaling
// cannot mutate a shared pointer and absent values default to true.
var defaultSettings = settings{Danmaku: true, Volume: 1, PlaybackSpeed: 1}

// settingsFile is where they are kept; "" without a configuration
// directory, as in a test.
func settingsFile() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "Jvideo", "settings.json")
}

// loadSettings reads the settings, the defaults for what is not there, and
// puts them in place.
func (a *app) loadSettings(file string) {
	s := defaultSettings
	if b, err := os.ReadFile(file); err == nil {
		json.Unmarshal(b, &s) // a damaged file leaves the defaults
	} else if !errors.Is(err, os.ErrNotExist) {
		a.toast = "设置没读出来：" + err.Error()
	}
	hgDirect := true
	if s.HGDirect != nil {
		hgDirect = *s.HGDirect
	}
	autoCheckUpdate := true
	if s.AutoCheckUpdate != nil {
		autoCheckUpdate = *s.AutoCheckUpdate
	}
	a.autoNext, a.dmOff, a.quality, a.liveQuality, a.upd.auto = s.AutoNext, !s.Danmaku, s.Quality, s.LiveQuality, autoCheckUpdate
	a.setSkipLive(s.SkipLive)
	a.setDanmakuStyle(danmakuStyle{
		Speed:   s.DanmakuSpeed,
		Size:    s.DanmakuSize,
		Weight:  s.DanmakuWeight,
		Stroke:  s.DanmakuStroke,
		Opacity: s.DanmakuOpacity,
		Area:    s.DanmakuArea,
	})
	a.dmMergeOff = s.DanmakuMerge != nil && !*s.DanmakuMerge
	a.setDanmakuBlock(s.DanmakuBlock)
	a.theme = s.Theme
	a.startPage = parseStartPage(s.StartPage)
	a.mode = parseAppMode(s.Mode)
	a.neteaseQuality = netease.ParseQuality(s.NeteaseQuality)
	a.hgDirect = hgDirect
	a.hgSignerURL = strings.TrimSpace(s.HGSignerURL)
	a.hgSignerToken = strings.TrimSpace(s.HGSignerToken)
	a.applyThemeSource()
	a.loudnessNorm = s.LoudnessNorm
	loudnessNormNow.Store(a.loudnessNorm)
	a.setVolume(s.Volume, s.Muted)
	a.setSpeed(s.PlaybackSpeed)
	a.speedStep = s.SpeedStep
	a.setKeyBindings(resolveKeys(s.KeyBindings))
	a.bossKey = parseBossKey(s.BossKey)
	a.subSize = s.SubtitleSize
	a.seeThrough = min(maxSeeThrough, max(0, s.SeeThrough))
	switch {
	case strings.TrimSpace(s.CloseAction) != "":
		a.setCloseAction(parseCloseAction(s.CloseAction))
	case s.CloseToTray:
		a.setCloseAction(closeActionTray)
	default:
		a.setCloseAction(closeActionAsk)
	}
	if slices.Contains(uiScales, s.UIScale) {
		a.uiScale = s.UIScale
	}
	a.settingsFile, a.saved = file, a.current()
}

// current is the settings as they are now.
func (a *app) current() settings {
	hgDirect := a.hgDirect
	dm := a.danmakuStyle()
	var dmMerge *bool
	if a.dmMergeOff {
		f := false
		dmMerge = &f
	}
	var autoCheckUpdate *bool
	if !a.upd.auto {
		f := false
		autoCheckUpdate = &f
	}
	bossKey := ""
	if a.bossKey.key != 0 {
		bossKey = a.bossKey.String()
	}
	return settings{
		AutoNext:       a.autoNext,
		SkipLive:       a.skipLive,
		LoudnessNorm:   a.loudnessNorm,
		Danmaku:        !a.dmOff,
		DanmakuSpeed:   dm.Speed,
		DanmakuSize:    dm.Size,
		DanmakuWeight:  dm.Weight,
		DanmakuStroke:  dm.Stroke,
		DanmakuOpacity: dm.Opacity,
		DanmakuArea:    dm.Area,
		DanmakuMerge:   dmMerge,
		DanmakuBlock:   a.dmBlock,
		Quality:        a.quality,
		LiveQuality:    a.liveQuality,
		Volume:         a.volume,
		PlaybackSpeed:  a.playSpeed(),
		SpeedStep:      a.playSpeedStep(),
		Muted:           a.muted,
		AutoCheckUpdate: autoCheckUpdate,
		Theme:          a.theme,
		StartPage:      a.startPage,
		Mode:           a.mode.String(),
		NeteaseQuality: string(a.neteaseQuality),
		HGDirect:       &hgDirect,
		HGSignerURL:    strings.TrimSpace(a.hgSignerURL),
		HGSignerToken:  strings.TrimSpace(a.hgSignerToken),
		SubtitleSize:   a.subSize,
		SeeThrough:     a.seeThrough,
		CloseAction:    onOff(a.closeAction == closeActionAsk, "", a.closeAction.String()),
		CloseToTray:    a.closeAction == closeActionTray,
		UIScale:        onOff(a.uiScale == 1, 0, a.uiScale),
		KeyBindings:    a.keyOverrides,
		BossKey:        bossKey,
	}
}

// saveSettings writes the settings once they changed, as each frame ends.
func (a *app) saveSettings() {
	s := a.current()
	if a.settingsFile == "" || s.equal(a.saved) {
		return
	}
	a.saved = s
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := a.settingsFile + ".tmp"
	err := os.MkdirAll(filepath.Dir(a.settingsFile), 0o755)
	if err == nil {
		err = os.WriteFile(tmp, b, 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, a.settingsFile)
	}
	if err != nil {
		a.toast = "设置没存上：" + err.Error()
	}
}

// qualityChoices are the settings dialog's definitions, Douyin's pick first.
var qualityChoices = []string{"智能", "4K", "2K", "1080P", "720P", "540P"}

type startPageSpec struct {
	key   string
	label string
}

// douyinStartPages lists the selectable opening pages for Douyin mode.
// The empty key defaults to 推荐, which immediately plays the first video.
var douyinStartPages = []startPageSpec{
	{key: "", label: "推荐"},
	{key: "picks", label: "精选"},
	{key: "follow", label: "关注"},
	{key: "friends", label: "朋友"},
	{key: "live", label: "直播"},
	{key: "drama", label: "短剧"},
}

func parseStartPage(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "picks":
		return "picks"
	case "follow":
		return "follow"
	case "friends":
		return "friends"
	case "live":
		return "live"
	case "drama":
		return "drama"
	default:
		return ""
	}
}

// settingsPage is a page of the settings, which the dialog's side lists.
type settingsPage int

const (
	settingsPlay settingsPage = iota
	settingsDanmaku
	settingsHongguo
	settingsKeys
	settingsAccount
	settingsUpdate
)

var settingsPageNames = [...]string{"播放", "弹幕", "红果短剧", "快捷键", "账号", "更新"}

// openSettings opens the settings on page p rather than the mode's own.
func (a *app) openSettings(p settingsPage) {
	a.settingsOpen, a.settingsWasOpen, a.settingsPage = true, true, p
}

// settingsDialog is the settings, over the window while open: its pages
// listed down the side, the one chosen beside them in cards of rows. It
// opens on the mode's own page.
func (a *app) settingsDialog(c *ui.Context) {
	if a.settingsOpen && !a.settingsWasOpen {
		switch a.mode {
		case modeHongguo:
			a.settingsPage = settingsHongguo
		default:
			a.settingsPage = settingsPlay
		}
	}
	// The signer's fields apply as they lose focus, the page or the dialog
	// closing with them.
	urlFocused, tokFocused := c.Focused(a.hgSignerURLBox), c.Focused(a.hgSignerTokenBox)
	if (a.hgSignerURLFocused && !urlFocused || a.hgSignerTokenFocused && !tokFocused) && a.hg != nil && a.hgConfig() != a.hg.cfg {
		a.reconfigureHG()
	}
	a.hgSignerURLFocused, a.hgSignerTokenFocused = urlFocused, tokFocused
	_, winH := c.Size()
	ui.DialogBase(c.Key("settings"), &a.settingsOpen, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(720).Height(min(520, winH-48)).Radius(14).Clip().Background(pal.popover).
			Border(1, pal.popoverBd).Shadow(0, 10, 30, -6, pal.cardShadow).Label("设置")
		// Window theme leaves Background transparent for the native video hole;
		// restore an opaque background inside the dialog so ui.Select popups do
		// not render transparent over the rows behind them.
		dlgTheme := *c.Theme()
		dlgTheme.Background = pal.popover
		ui.Themed(c, &dlgTheme).Grow(1).Background(ui.Transparent).Children(func() {
			ui.Row(c).Grow(1).AlignItems(ui.Stretch).Children(func() {
				ui.Column(c.Key("settings-nav")).Width(172).Padding(22, 12, 22, 12).Gap(2).
					Background(onOff(pal.dark, pal.raised, pal.bg)).Role(ui.RoleTabList).Children(func() {
					ui.Text(c, "设置").FontSize(17).FontWeight(700).TextColor(pal.strong).Padding(0, 10, 14, 10)
					for i, name := range settingsPageNames {
						p := settingsPage(i)
						if p == settingsAccount && a.c == nil && a.mode != modeHongguo && a.mode != modeBili && a.mode != modeNetease {
							continue
						}
						on := p == a.settingsPage
						b := ui.ButtonBase(c.Key("settings-nav-" + name)).Role(ui.RoleTab).AccessSelected(on).Label(name).
							Height(36).PaddingX(12).Radius(8).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)
						switch {
						case on:
							b.Background(pal.press)
						case b.Hovered() || b.FocusVisible():
							b.Background(pal.hover)
						}
						b.Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, name).FontSize(14).FontWeight(onOff(on, 600, 400)).TextColor(onOff(on, pal.strong, pal.muted))
								if p == settingsUpdate && a.upd.found != nil {
									ui.Box(c).Size(6, 6).Radius(3).Background(pal.accent)
								}
							})
						})
						if b.Clicked() {
							a.settingsPage = p
							if p != settingsKeys {
								a.keyRec = nil
							}
							a.cancelBossKeyRec()
						}
					}
				})
				ui.Box(c).Width(1).Background(pal.hairline)
				ui.Column(c).Grow(1).MinWidth(0).Padding(22, 16, 0, 28).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Padding(0, barGutter, 0, 0).Margin(0, 0, 16, 0).Children(func() {
						ui.Text(c, settingsPageNames[a.settingsPage]).FontSize(15).FontWeight(700).TextColor(pal.strong).Grow(1)
						if iconButton(c.Key("close"), iconClose, 16, pal.muted, "关闭设置").Clicked() {
							a.settingsOpen = false
						}
					})
					ui.Scroll(c.Key(fmt.Sprint("settings-page", a.settingsPage))).Grow(1).Padding(0, barGutter, 24, 0).Children(func() {
						a.settingsBody(c)
					})
				})
			})
		})
	})
	if a.settingsWasOpen && !a.settingsOpen {
		a.keyRec = nil
		a.cancelBossKeyRec()
		a.hgSignerURLFocused, a.hgSignerTokenFocused = false, false
		if a.hg != nil && a.hgConfig() != a.hg.cfg {
			a.reconfigureHG()
		}
	}
	a.settingsWasOpen = a.settingsOpen
}

// settingsBody is the rows of the page chosen, in cards.
func (a *app) settingsBody(c *ui.Context) {
	rows := 0 // in the card being built, each after the first under a line
	group := func(title string, body func()) {
		if title != "" {
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(pal.faint).Margin(18, 4, 8, 4)
		}
		ui.Column(c).Radius(12).Background(pal.hover).Children(func() {
			rows = 0
			body()
		})
	}
	row := func(label, note string, control func()) {
		if rows > 0 {
			ui.Box(c).Height(1).Background(pal.hairline)
		}
		rows++
		ui.Row(c).Gap(16).AlignItems(ui.Center).MinHeight(52).Padding(10, 16, 10, 16).Children(func() {
			ui.Column(c).Gap(3).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, label).FontSize(14).TextColor(pal.text)
				if note != "" {
					ui.Text(c, note).FontSize(12).TextColor(pal.faint)
				}
			})
			if control != nil {
				control()
			}
		})
	}
	pill := func(e ui.Element, name string, color ui.Color) {
		e.Height(26).PaddingX(10).Radius(6).AlignItems(ui.Center).Background(pal.raised).Border(1, color).Children(func() {
			ui.Text(c, name).FontSize(12.5).FontWeight(600).TextColor(pal.text).SingleLine()
		})
	}
	bossKeyRow := func(title, desc string) {
		r := a.bossKeyRec
		if r == nil {
			note := desc
			if a.bossKeyErr != "" {
				note = a.bossKeyErr
			}
			row(title, note, func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					bk := a.currentBossKey()
					b := ui.ButtonBase(c.Key("boss-key-btn")).FocusRing(false).Label("修改老板键")
					border := onOff(a.bossKeyErr != "", pal.accent, pal.hairline)
					pill(b, bossKeyLabel(bk), onOff(b.Hovered(), pal.accent, border))
					if b.Clicked() {
						a.startBossKeyRec()
					}
					if bk.key != 0 {
						clr := ui.ButtonBase(c.Key("boss-key-clear")).Height(26).PaddingX(8).Radius(6).
							AlignItems(ui.Center).FocusRing(false).Label("清除老板键")
						if clr.Hovered() {
							clr.Background(pal.press)
						}
						clr.Children(func() {
							ui.Text(c, "清除").FontSize(12).TextColor(pal.muted).SingleLine()
						})
						if clr.Clicked() {
							a.setBossKey(keyCombo{})
						}
					}
				})
			})
			return
		}
		note := desc
		if r.note != "" {
			note = r.note
		}
		row(title, note, func() {
			rec := ui.Row(c.Key("boss-key-rec")).Gap(8).Focusable().FocusRing(false).Label("录制老板键").ObserveInput(a.recordBossKey)
			rec.OnShortcut(0, ui.KeyEscape, func() { a.cancelBossKeyRec() })
			if r.focus {
				rec.Focus()
				r.focus = false
			} else if rec.FocusLeft() {
				a.cancelBossKeyRec()
			}
			pill(rec, "按下新的老板键，Esc 取消", pal.accent)
		})
	}
	field := func(key string, box *ui.Handle, text *string, placeholder, label string) {
		ui.Row(c.Key(key+"-wrap")).Width(230).Height(32).PaddingX(10).Radius(8).AlignItems(ui.Center).
			Background(pal.searchTint).Border(1, onOff(c.Focused(*box), pal.focusBorder, pal.searchBorder)).Children(func() {
			in := ui.TextInputBase(c.Key(key), text).Bind(box).Grow(1).Placeholder(placeholder).FontSize(12.5).Label(label)
			if in.Submitted() {
				a.reconfigureHG()
				a.toast = "已应用红果签名配置"
			}
		})
	}
	switch a.settingsPage {
	case settingsPlay:
		q := a.quality
		if q == "" {
			q = "智能"
		}
		group("", func() {
			row("启动默认页", "打开抖音时默认进入的页面，选「推荐」直接播放第一个视频", func() {
				labels := make([]string, len(douyinStartPages))
				label := douyinStartPages[0].label
				for i, sp := range douyinStartPages {
					labels[i] = sp.label
					if sp.key == a.startPage {
						label = sp.label
					}
				}
				if ui.Select(c.Key("startPage"), &label, labels).Width(120).Label("启动默认页选择").Changed() {
					a.startPage = douyinStartPages[slices.Index(labels, label)].key
				}
			})
			row("连播", "播完自动下一个", func() { ui.Switch(c.Key("autoNext"), &a.autoNext).Label("连播开关") })
			row("跳过直播", "推荐、关注等视频流自动跳过直播间（「直播」页不受影响）", func() {
				on := a.skipLive
				if ui.Switch(c.Key("skipLive"), &on).Label("跳过直播开关").Changed() {
					a.setSkipLive(on)
				}
			})
			row("音量均衡", "自动平衡不同视频和直播间的响度差异", func() {
				on := a.loudnessNorm
				if ui.Switch(c.Key("loudnessNorm"), &on).Label("音量均衡开关").Changed() {
					a.setLoudnessNorm(on)
				}
			})
			row("全局倍速", "切换及重启后保留，直播除外", func() {
				choices := speeds
				if sp := a.playSpeed(); !slices.Contains(speeds, sp) { // set by the speed keys
					i := slices.IndexFunc(speeds, func(p float64) bool { return p < sp })
					if i < 0 {
						i = len(speeds)
					}
					choices = slices.Insert(slices.Clone(speeds), i, sp)
				}
				labels := make([]string, len(choices))
				for i, speed := range choices {
					labels[i] = fmt.Sprintf("%gx", speed)
				}
				label := fmt.Sprintf("%gx", a.playSpeed())
				if ui.Select(c.Key("playbackSpeed"), &label, labels).Width(120).Label("全局倍速选择").Changed() {
					a.setSpeed(choices[slices.Index(labels, label)])
				}
			})
			row("调速步进", "加速、减速快捷键每按一次变化多少", func() {
				labels := make([]string, len(speedSteps))
				for i, step := range speedSteps {
					labels[i] = fmt.Sprintf("%gx", step)
				}
				label := fmt.Sprintf("%gx", a.playSpeedStep())
				if ui.Select(c.Key("speedStep"), &label, labels).Width(120).Label("调速步进选择").Changed() {
					a.speedStep = speedSteps[slices.Index(labels, label)]
				}
			})
			row("字幕大小", "所有播放页的字幕，会随画面大小自动缩放；播放时也能在字幕菜单里调", func() {
				labels := make([]string, len(subSizes))
				label := "标准"
				for i, s := range subSizes {
					labels[i] = s.label
					if s.scale == a.subtitleScale() {
						label = s.label
					}
				}
				if ui.Select(c.Key("subtitleSize"), &label, labels).Width(120).Label("字幕大小选择").Changed() {
					a.subSize = subSizes[slices.Index(labels, label)].scale
				}
			})
			row("清晰度", "智能：按网速自动选择", func() {
				if ui.Select(c.Key("quality"), &q, qualityChoices).Width(120).Label("清晰度").Changed() {
					a.setQuality(q)
				}
			})
		})
		group("窗口", func() {
			row("界面大小", "文字和按钮一起放大缩小，也可按 "+zoomKeyName, func() {
				labels := make([]string, len(uiScales))
				label := ""
				for i, s := range uiScales {
					labels[i] = fmt.Sprintf("%d%%", int(math.Round(float64(s)*100)))
					if s == a.zoomScale() {
						label = labels[i]
					}
				}
				if ui.Select(c.Key("uiScale"), &label, labels).Width(120).Label("界面大小选择").Changed() {
					a.uiScale = uiScales[slices.Index(labels, label)]
				}
			})
			row("透明度", "窗口置顶和小窗时生效，也可按 "+seeThroughKeyName+" 或右键置顶按钮", func() {
				tenths := math.Round(a.seeThrough * 10) // whole steps: a step of 0.1 snaps 0.7 down to 0.6
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					if ui.Slider(c.Key("seeThrough"), &tenths, 0, maxSeeThrough*10).Step(1).Width(160).Label("窗口透明度").Changed() {
						a.setSeeThrough(tenths / 10)
					}
					ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(a.seeThrough*100)))).FontSize(13).TextColor(pal.muted).Width(36)
				})
			})
			row("关闭主窗口时", "保留到后台会释放播放器、网页内核与缓存，保持极低占用；点托盘图标恢复，右键退出", func() {
				label := a.closeAction.label()
				if ui.Select(c.Key("closeAction"), &label, closeActionLabels).Width(120).Label("关闭主窗口时行为").Changed() {
					a.setCloseAction(closeActionForLabel(label))
				}
			})
			bossKeyRow("老板键", "全局快捷键，按下立即暂停并隐藏到托盘，再按恢复")
		})
	case settingsDanmaku:
		on := !a.dmOff
		group("", func() {
			row("显示弹幕", "", func() {
				if ui.Switch(c.Key("danmaku"), &on).Label("显示弹幕开关").Changed() {
					a.dmOff = !on
				}
			})
		})
		merge := !a.dmMergeOff
		group("过滤", func() {
			row("合并重复弹幕", "同一句在飞过屏幕期间只出一条，显示成「来了×12」", func() {
				if ui.Switch(c.Key("dmMerge"), &merge).Label("合并重复弹幕开关").Changed() {
					a.dmMergeOff = !merge
				}
			})
			row("屏蔽词", "弹幕里有这些词就不显示，只存在这台电脑上", func() {
				ui.Row(c.Key("dmBlock-wrap")).Width(230).Height(32).PaddingX(10).Radius(8).AlignItems(ui.Center).
					Background(pal.searchTint).Border(1, onOff(c.Focused(a.dmBlockBox), pal.focusBorder, pal.searchBorder)).Children(func() {
					in := ui.TextInputBase(c.Key("dmBlock"), &a.dmBlockText).Bind(&a.dmBlockBox).Grow(1).Placeholder("输入词，回车添加").FontSize(12.5).Label("添加屏蔽词")
					if in.Submitted() && strings.TrimSpace(a.dmBlockText) != "" {
						a.setDanmakuBlock(append(slices.Clone(a.dmBlock), a.dmBlockText))
						a.dmBlockText = ""
					}
				})
			})
			if len(a.dmBlock) == 0 {
				return
			}
			ui.Row(c.Key("dmBlock-list")).Wrap().Gap(6).Padding(0, 16, 14, 16).Children(func() {
				for i, w := range a.dmBlock {
					b := ui.ButtonBase(c.Key("dmBlock:"+w)).Row().Height(26).PaddingX(10).Gap(5).Radius(13).AlignItems(ui.Center).
						FocusRing(false).Label("移除屏蔽词 "+w).Border(1, pal.hairline)
					b.Background(onOff(b.Hovered() || b.FocusVisible(), pal.press, pal.pillBg))
					b.Children(func() {
						ui.Text(c, w).FontSize(12.5).TextColor(pal.text).SingleLine()
						ui.Icon(c, iconClose).Size(10, 10).TextColor(pal.muted)
					})
					if b.Clicked() {
						a.setDanmakuBlock(slices.Delete(slices.Clone(a.dmBlock), i, i+1))
					}
				}
			})
		})
		dm := a.danmakuStyle()
		styleRow := func(key, title, label string, labels []string, set func(v string)) {
			row(title, "", func() {
				if ui.Select(c.Key(key), &label, labels).Width(120).Label("弹幕" + title).Changed() {
					set(label)
					a.setDanmakuStyle(dm)
				}
			})
		}
		group("样式", func() {
			styleRow("dmStroke", "描边", dmLabelFor(dmStrokeChoices, dm.Stroke, "重墨"), dmChoiceLabels(dmStrokeChoices), func(v string) {
				dm.Stroke = dmValueFor(dmStrokeChoices, v, defaultDanmakuStyle.Stroke)
			})
			styleRow("dmSize", "字号", dmLabelFor(dmSizeChoices, dm.Size, "标准"), dmChoiceLabels(dmSizeChoices), func(v string) {
				dm.Size = dmValueFor(dmSizeChoices, v, defaultDanmakuStyle.Size)
			})
			styleRow("dmWeight", "字重", dmLabelFor(dmWeightChoices, dm.Weight, "粗体"), dmChoiceLabels(dmWeightChoices), func(v string) {
				dm.Weight = dmValueFor(dmWeightChoices, v, defaultDanmakuStyle.Weight)
			})
			styleRow("dmOpacity", "不透明度", dmLabelFor(dmOpacityChoices, dm.Opacity, "100%"), dmChoiceLabels(dmOpacityChoices), func(v string) {
				dm.Opacity = dmValueFor(dmOpacityChoices, v, defaultDanmakuStyle.Opacity)
			})
			styleRow("dmArea", "显示区域", dmLabelFor(dmAreaChoices, dm.Area, "半屏"), dmChoiceLabels(dmAreaChoices), func(v string) {
				dm.Area = dmValueFor(dmAreaChoices, v, defaultDanmakuStyle.Area)
			})
			styleRow("dmSpeed", "速度", dmLabelFor(dmSpeedChoices, dm.Speed, "1x"), dmChoiceLabels(dmSpeedChoices), func(v string) {
				dm.Speed = dmValueFor(dmSpeedChoices, v, defaultDanmakuStyle.Speed)
			})
		})
	case settingsHongguo:
		group("", func() {
			row("绕过系统代理", "红果接口和视频直连", func() {
				if ui.Switch(c.Key("hgDirect"), &a.hgDirect).Label("红果直连开关").Changed() {
					a.reconfigureHG()
				}
			})
			a.hgAccountSettingsRow(c, row)
			row("匿名设备", "出问题时可以重置", func() {
				b := ui.Button(c.Key("hg-reset-device"), onOff(a.hgResetBusy, "重置中…", "重置"))
				if a.hgResetBusy {
					b.Disabled(true)
				} else if b.Clicked() {
					a.resetHGDevice()
				}
			})
		})
		group("签名服务", func() {
			row("地址", "留空使用内置签名", func() {
				field("hgSignerURL", &a.hgSignerURLBox, &a.hgSignerURL, "https://...", "红果签名服务地址")
			})
			row("Token", "可选", func() {
				field("hgSignerToken", &a.hgSignerTokenBox, &a.hgSignerToken, "Token", "红果签名服务 Token")
			})
		})
	case settingsKeys:
		for _, g := range keyGroups {
			group(g.title, func() {
				if g.title == "窗口" {
					bossKeyRow("老板键", "全局快捷键，按下立即暂停并隐藏到托盘，再按恢复")
				}
				for _, k := range g.fixed {
					row(k.what, "", func() { pill(ui.Row(c), k.name, pal.hairline) })
				}
				for _, id := range g.acts {
					act := keyActions[id]
					r := a.keyRec
					if r == nil || r.id != id {
						row(act.what, "", func() {
							b := ui.ButtonBase(c.Key("key-" + act.id)).FocusRing(false).Label("修改" + act.what + "的快捷键")
							pill(b, a.bound(id).name, onOff(b.Hovered(), pal.accent, pal.hairline))
							if b.Clicked() {
								a.cancelBossKeyRec()
								a.keyRec = &keyRecording{id: id, focus: true, other: actNone}
							}
						})
						continue
					}
					row(act.what, r.note, func() {
						// It holds the focus, so that Escape comes to it before 设置,
						// which would close.
						rec := ui.Row(c.Key("key-rec")).Gap(8).Focusable().FocusRing(false).Label("录制" + act.what + "的快捷键").ObserveInput(a.recordKey)
						rec.OnShortcut(0, ui.KeyEscape, func() { a.keyRec = nil })
						if r.focus {
							rec.Focus()
							r.focus = false
						} else if rec.FocusLeft() {
							a.keyRec = nil
						}
						if r.other == actNone {
							pill(rec, "按下新的快捷键，Esc 取消", pal.accent)
							return
						}
						rec.Children(func() {
							if ui.Button(c.Key("key-swap"), "交换").Clicked() {
								a.bindKey(id, r.combo)
								a.keyRec = nil
							}
							if ui.Button(c.Key("key-cancel"), "取消").Clicked() {
								a.keyRec = nil
							}
						})
					})
				}
			})
		}
		group("", func() {
			row("恢复默认快捷键", "所有快捷键回到初始设置", func() {
				b := ui.Button(c.Key("keys-reset"), "恢复默认")
				if a.keyOverrides == nil && a.currentBossKey() == defaultBossKey {
					b.Disabled(true)
				} else if b.Clicked() {
					a.resetKeys()
				}
			})
		})
	case settingsAccount:
		if a.mode == modeHongguo {
			group("", func() {
				a.hgAccountSettingsRow(c, row)
			})
			return
		}
		if a.mode == modeBili {
			b := a.ensureBili()
			who := "没登录"
			if b.signedIn {
				who = b.account.Name
				if who == "" {
					who = "已登录"
				}
			}
			group("", func() {
				row("哔哩哔哩账号", who, func() {
					if !b.signedIn {
						if ui.Button(c.Key("bili-settings-login"), "扫码登录").Clicked() {
							a.settingsOpen = false
							a.biliOpenLogin()
						}
					} else if ui.Button(c.Key("bili-settings-logout"), "退出登录").Clicked() {
						a.settingsOpen = false
						a.biliLogout()
					}
				})
			})
			return
		}
		if a.mode == modeNetease {
			n := a.ensureNetease()
			who := "没登录"
			if n.signedIn {
				who = n.account.Nickname
				if who == "" {
					who = "已登录"
				}
			}
			group("", func() {
				row("网易云音乐账号", who, func() {
					if !n.signedIn {
						if ui.Button(c.Key("netease-settings-login"), "扫码登录").Clicked() {
							a.settingsOpen = false
							a.neteaseOpenLogin()
						}
					} else if ui.Button(c.Key("netease-settings-logout"), "退出登录").Clicked() {
						a.settingsOpen = false
						a.neteaseLogout()
					}
				})
			})
			return
		}
		who := "没登录"
		if a.signedIn {
			who = a.me.Name
		}
		group("", func() {
			row("抖音账号", who, func() {
				if !a.signedIn {
					if ui.Button(c.Key("login"), "扫码登录").Clicked() {
						a.settingsOpen = false
						a.openLogin()
					}
				} else if ui.Button(c.Key("logout"), "退出登录").Clicked() {
					a.settingsOpen = false
					a.logout()
				}
			})
		})
	case settingsUpdate:
		cur := strings.TrimSpace(mygo.App.Version())
		verTitle := "当前版本（开发版）"
		if cur != "" {
			verTitle = "当前版本 v" + cur
		}
		note := "优先通过国内直连镜像检查，失败自动回退 GitHub Release"
		switch {
		case a.upd.checking:
			note = "正在检查新版本…"
		case a.upd.busy && a.upd.progress < 1:
			note = "正在下载新版本 " + percent(a.upd.progress)
		case a.upd.busy:
			note = "正在安装更新，完成后自动重启"
		case a.upd.err != "":
			note = a.upd.err
		case a.upd.checkErr != "":
			note = a.upd.checkErr
		case a.upd.found != nil:
			note = "发现新版本 v" + a.upd.found.Version
		case a.upd.latest:
			note = "已是最新版本"
		}
		group("版本与更新", func() {
			row(verTitle, note, func() {
				ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
					if a.upd.found != nil {
						actionLabel := "查看更新"
						if a.upd.busy {
							actionLabel = "查看进度"
						}
						if ui.Button(c.Key("update-open-dialog"), actionLabel).Clicked() {
							a.settingsOpen = false
							a.upd.dialogOpen = true
						}
					}
					checkLabel := "检查更新"
					if a.upd.checking {
						checkLabel = "检查中…"
					}
					b := ui.Button(c.Key("update-check-now"), checkLabel)
					if a.upd.checking || a.upd.busy || a.upd.check == nil {
						b.Disabled(true)
					} else if b.Clicked() {
						a.checkUpdate(true)
					}
				})
			})
			row("自动检查更新", "启动时与后台定期检查 Jvideo 正式版更新", func() {
				ui.Switch(c.Key("autoCheckUpdate"), &a.upd.auto).Label("自动检查更新开关")
			})
			row("发布页面", "在浏览器中查看 Jvideo 正式版与完整更新日志", func() {
				if ui.Button(c.Key("update-open-releases"), "打开发布页").Clicked() {
					if err := mygo.Shell.OpenExternal(defaultReleasesPageURL); err != nil {
						a.toast = "无法打开发布页：" + err.Error()
					}
				}
			})
		})
	}
}
