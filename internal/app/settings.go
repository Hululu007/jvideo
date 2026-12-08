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
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/aisub"
	"douyin/internal/netease"
)

// settings are what the app keeps between launches: the choices of the
// settings dialog, and of the bar under the video that are the same ones
// (连播, the bullet comments, the definition, the volume). They live beside
// the login's cookies, and are saved as soon as one changes.
type settings struct {
	AutoNext       bool     `json:"autoNext"`
	ReverseNext    bool     `json:"reverseNext,omitempty"`  // 倒序连播 in an author's works or a 合集 (#229)
	FollowLatest   bool     `json:"followLatest,omitempty"` // 关注 sorted 最新, the newest videos first (#227)
	SearchVideos   bool     `json:"searchVideos,omitempty"` // 抖音 searches 视频 only, not 综合 (#358)
	SkipLive       bool     `json:"skipLive,omitempty"`
	SkipAds        bool     `json:"skipAds,omitempty"`     // 推荐 skips what Douyin marks an ad, 带货 among them (#183)
	AutoHideHUD    bool     `json:"autoHideHUD,omitempty"` // 抖音播放时自动隐藏底栏、标题与互动栏；默认关闭（常驻显示）
	LoudnessNorm   bool     `json:"loudnessNorm,omitempty"` // 音量均衡
	Danmaku        bool     `json:"danmaku"`
	DanmakuSpeed   float64  `json:"danmakuSpeed,omitempty"`
	DanmakuSize    float32  `json:"danmakuSize,omitempty"`
	DanmakuWeight  int      `json:"danmakuWeight,omitempty"`
	DanmakuStroke  string   `json:"danmakuStroke,omitempty"`
	DanmakuOpacity float32  `json:"danmakuOpacity,omitempty"`
	DanmakuArea    float32  `json:"danmakuArea,omitempty"`
	DanmakuMerge     *bool    `json:"danmakuMerge,omitempty"`     // nil or true folds repeats into one, as 来了×12
	DanmakuMergeText bool     `json:"danmakuMergeText,omitempty"` // the count as 来了(12) in the comment's white (#349)
	DanmakuOverBars  bool     `json:"danmakuOverBars,omitempty"`  // comments take the black bar above the picture (#349)
	DanmakuHoverHold bool     `json:"danmakuHoverHold,omitempty"` // hovering a bullet comment holds it still with a highlight pill
	DanmakuBlock     []string `json:"danmakuBlock,omitempty"`     // words whose bullet comments are not shown
	Quality        string   `json:"quality"`                // "" or 智能 for Douyin's pick
	LiveQuality    string   `json:"liveQuality,omitempty"`  // "" or 智能 for live default
	Volume         float64  `json:"volume"`
	PlaybackSpeed  float64  `json:"playbackSpeed"`
	SpeedStep      float64  `json:"speedStep,omitempty"` // 调速步进 of the speed keys
	Muted           bool     `json:"muted"`
	StartMute       *bool    `json:"startMute,omitempty"` // 启动时静音: nil or true starts Douyin silent
	AutoCheckUpdate *bool    `json:"autoCheckUpdate,omitempty"` // nil or true enables automatic update checks
	LastSeenVersion string   `json:"lastSeenVersion,omitempty"` // last app version whose release notes were seen
	Theme          string   `json:"theme,omitempty"`     // "", "light", or "dark"
	StartPage        string `json:"startPage,omitempty"`        // Douyin: "" (推荐), "picks", "follow", "friends", "live", "drama"
	DownloadDir      string `json:"downloadDir,omitempty"`      // Douyin download directory; "" for ~/Downloads
	DownloadConfirm  *bool  `json:"downloadConfirm,omitempty"`  // nil or true: confirm before starting a download
	Mode             string   `json:"mode,omitempty"`
	EnabledModes     []string `json:"enabledModes,omitempty"`
	HGStartPage      string   `json:"hgStartPage,omitempty"`      // Hongguo: "" (发现), "rank", "filter", "new", "track"
	HGAutoNext       *bool  `json:"hgAutoNext,omitempty"`       // nil or true: auto-advance Hongguo episodes
	HGNextSeason     *bool  `json:"hgNextSeason,omitempty"`     // nil or true: a season's last episode goes on to the next season's first (#189)
	HGQuality        string `json:"hgQuality,omitempty"`        // "" or 智能 for Hongguo's pick
	BiliStartPage    string `json:"biliStartPage,omitempty"`    // Bilibili: "" (首页), "dynamic", "popular", "rank", "pgc", "live", "mine"
	BiliAutoPip      *bool  `json:"biliAutoPip,omitempty"`      // nil or true: auto-open 小窗 when leaving a playing Bilibili video/live
	BiliAutoNext     *bool  `json:"biliAutoNext,omitempty"`     // nil or true: auto-advance Bilibili parts / PGC episodes
	BiliQuality      int    `json:"biliQuality,omitempty"`      // 0 for auto, or Bilibili QN
	BiliGridDensity  string `json:"biliGridDensity,omitempty"`  // Bilibili feed card density: "", "medium", or "compact"
	BiliWatchLayout  string `json:"biliWatchLayout,omitempty"`  // Bilibili watch page layout: "" (classic wide) or "immersive"
	BiliRightClick   string `json:"biliRightClick,omitempty"`   // a right click on the picture: a biliRightAction, "" for none (#361)
	BiliRightDouble  string `json:"biliRightDouble,omitempty"`  // a right double click on it
	BiliDrawerWidth  float32 `json:"biliDrawerWidth,omitempty"` // Bilibili video side panel width; 0 for default (#349)
	// 空降助手 (#278): off with no server until the user fills one in, and
	// each category's policy where not its default.
	BiliSponsor       bool              `json:"biliSponsor,omitempty"`
	BiliSponsorServer string            `json:"biliSponsorServer,omitempty"`
	BiliSponsorPolicy map[string]string `json:"biliSponsorPolicy,omitempty"`
	NeteaseStartPage string `json:"neteaseStartPage,omitempty"` // NetEase: "" (发现), "playlists", "toplists", "mine"
	NeteaseQuality   string `json:"neteaseQuality,omitempty"`
	NeteasePlayMode  string `json:"neteasePlayMode,omitempty"`  // "" (列表循环), "single", "shuffle"
	NeteaseShowTrans *bool  `json:"neteaseShowTrans,omitempty"` // nil or true: show translated lyrics
	HGDirect         *bool  `json:"hgDirect,omitempty"`
	HGSignerURL      string `json:"hgSignerURL,omitempty"`
	HGSignerToken    string `json:"hgSignerToken,omitempty"`
	HGSourceReader   bool   `json:"hgSourceReader,omitempty"` // Media Engine here rejected 红果's HEVC (#52)
	HGDenseGrid      bool   `json:"hgDenseGrid,omitempty"`    // 红果's series grids show smaller cards, more to a screen (#199)
	SubtitleSize  float32       `json:"subtitleSize,omitempty"` // 字幕大小, a scale of subSizes; 0 for 标准
	AISub         *aisub.Config `json:"aiSub,omitempty"`        // AI 实时字幕用户自填接口配置
	AISubAuto     bool          `json:"aiSubAuto,omitempty"`    // 无自带字幕时自动启用 AI 字幕
	SeeThrough    float64 `json:"seeThrough,omitempty"`   // the pinned window's and 小窗's 透明度, 0 to maxSeeThrough
	CloseAction   string  `json:"closeAction,omitempty"`  // "", "ask", "tray", or "quit"
	CloseToTray   bool    `json:"closeToTray,omitempty"`  // legacy alias for closeAction == "tray"
	CommentsWidth float32 `json:"commentsWidth,omitempty"` // 抖音右侧评论区宽度，拖动左边缘后记住；0 为跟随窗口默认 (#226)
	BlurAction    string  `json:"blurAction,omitempty"`   // 切走窗口时: "", "pause" or "pip" (#220)
	ClearScreen   bool    `json:"clearScreen,omitempty"`  // 清屏模式: video alone, no title/rail/danmaku or bar flash on switch (#247)
	DockLabels    bool    `json:"dockLabels,omitempty"`   // 侧栏显示文字: each dock entry's name under its icon (#151)
	UIScale       float32 `json:"uiScale,omitempty"`      // 界面大小, one of uiScales; 0 for 100%

	// KeyBindings are the shortcuts bound to other keys than their defaults,
	// by keyAction id, as "speedUp": "Shift+Period"; "" for none.
	KeyBindings map[string]string `json:"keyBindings,omitempty"`
	// BossKey is the global boss key combo (e.g. "Alt+Backquote"); "" when unset.
	BossKey string `json:"bossKey,omitempty"`

	// ModeSpeeds are each mode's speed by appMode.String, 1x left out (#217).
	// nil, as written before, plays every mode at PlaybackSpeed.
	ModeSpeeds map[string]float64 `json:"modeSpeeds,omitempty"`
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
	eqAISub := func(a, b *aisub.Config) bool {
		var va, vb aisub.Config
		if a != nil {
			va = a.Normalized()
		}
		if b != nil {
			vb = b.Normalized()
		}
		return va == vb
	}
	return s.AutoNext == other.AutoNext &&
		s.ReverseNext == other.ReverseNext &&
		s.FollowLatest == other.FollowLatest &&
		s.SearchVideos == other.SearchVideos &&
		s.SkipLive == other.SkipLive &&
		s.SkipAds == other.SkipAds &&
		s.AutoHideHUD == other.AutoHideHUD &&
		s.LoudnessNorm == other.LoudnessNorm &&
		s.Danmaku == other.Danmaku &&
		s.DanmakuSpeed == other.DanmakuSpeed &&
		s.DanmakuSize == other.DanmakuSize &&
		s.DanmakuWeight == other.DanmakuWeight &&
		s.DanmakuStroke == other.DanmakuStroke &&
		s.DanmakuOpacity == other.DanmakuOpacity &&
		s.DanmakuArea == other.DanmakuArea &&
		eqBoolPtr(s.DanmakuMerge, other.DanmakuMerge, true) &&
		s.DanmakuMergeText == other.DanmakuMergeText &&
		s.DanmakuOverBars == other.DanmakuOverBars &&
		s.DanmakuHoverHold == other.DanmakuHoverHold &&
		slices.Equal(s.DanmakuBlock, other.DanmakuBlock) &&
		s.Quality == other.Quality &&
		s.LiveQuality == other.LiveQuality &&
		s.Volume == other.Volume &&
		s.PlaybackSpeed == other.PlaybackSpeed &&
		maps.Equal(s.ModeSpeeds, other.ModeSpeeds) &&
		s.SpeedStep == other.SpeedStep &&
		s.Muted == other.Muted &&
		eqBoolPtr(s.StartMute, other.StartMute, true) &&
		eqBoolPtr(s.AutoCheckUpdate, other.AutoCheckUpdate, true) &&
		s.LastSeenVersion == other.LastSeenVersion &&
		s.Theme == other.Theme &&
		s.StartPage == other.StartPage &&
		s.DownloadDir == other.DownloadDir &&
		eqBoolPtr(s.DownloadConfirm, other.DownloadConfirm, true) &&
		s.Mode == other.Mode &&
		slices.Equal(normalizeModeStrings(s.EnabledModes), normalizeModeStrings(other.EnabledModes)) &&
		s.HGStartPage == other.HGStartPage &&
		eqBoolPtr(s.HGAutoNext, other.HGAutoNext, true) &&
		eqBoolPtr(s.HGNextSeason, other.HGNextSeason, true) &&
		s.HGQuality == other.HGQuality &&
		s.BiliStartPage == other.BiliStartPage &&
		eqBoolPtr(s.BiliAutoPip, other.BiliAutoPip, true) &&
		eqBoolPtr(s.BiliAutoNext, other.BiliAutoNext, true) &&
		s.BiliQuality == other.BiliQuality &&
		s.BiliGridDensity == other.BiliGridDensity &&
		s.BiliWatchLayout == other.BiliWatchLayout &&
		s.BiliRightClick == other.BiliRightClick &&
		s.BiliRightDouble == other.BiliRightDouble &&
		s.BiliDrawerWidth == other.BiliDrawerWidth &&
		s.BiliSponsor == other.BiliSponsor &&
		s.BiliSponsorServer == other.BiliSponsorServer &&
		maps.Equal(s.BiliSponsorPolicy, other.BiliSponsorPolicy) &&
		s.NeteaseStartPage == other.NeteaseStartPage &&
		s.NeteaseQuality == other.NeteaseQuality &&
		s.NeteasePlayMode == other.NeteasePlayMode &&
		eqBoolPtr(s.NeteaseShowTrans, other.NeteaseShowTrans, true) &&
		d1 == d2 &&
		s.HGSignerURL == other.HGSignerURL &&
		s.HGSignerToken == other.HGSignerToken &&
		s.HGSourceReader == other.HGSourceReader &&
		s.HGDenseGrid == other.HGDenseGrid &&
		s.SubtitleSize == other.SubtitleSize &&
		eqAISub(s.AISub, other.AISub) &&
		s.AISubAuto == other.AISubAuto &&
		s.SeeThrough == other.SeeThrough &&
		s.CloseAction == other.CloseAction &&
		s.CloseToTray == other.CloseToTray &&
		s.CommentsWidth == other.CommentsWidth &&
		s.BlurAction == other.BlurAction &&
		s.ClearScreen == other.ClearScreen &&
		s.DockLabels == other.DockLabels &&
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
	settingsExisted := false
	if b, err := os.ReadFile(file); err == nil {
		settingsExisted = true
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
	a.autoNext, a.autoHideHUD, a.dmOff, a.quality, a.liveQuality, a.upd.auto = s.AutoNext, s.AutoHideHUD, !s.Danmaku, s.Quality, s.LiveQuality, autoCheckUpdate
	a.reverseNext, a.followLatest, a.searchVideos = s.ReverseNext, s.FollowLatest, s.SearchVideos
	if a.follow != nil && a.follow.restart != nil && len(a.follow.list) == 0 && !a.follow.fetching {
		a.follow.next = a.follow.restart()
	}
	a.upd.lastSeenVersion = strings.TrimSpace(s.LastSeenVersion)
	a.setSkipLive(s.SkipLive)
	a.setSkipAds(s.SkipAds)
	a.setDanmakuStyle(danmakuStyle{
		Speed:   s.DanmakuSpeed,
		Size:    s.DanmakuSize,
		Weight:  s.DanmakuWeight,
		Stroke:  s.DanmakuStroke,
		Opacity: s.DanmakuOpacity,
		Area:    s.DanmakuArea,
	})
	a.dmMergeOff = s.DanmakuMerge != nil && !*s.DanmakuMerge
	a.dmMergeText = s.DanmakuMergeText
	a.dmOverBars = s.DanmakuOverBars
	a.dmHoverHold = s.DanmakuHoverHold
	a.setDanmakuBlock(s.DanmakuBlock)
	a.theme = s.Theme
	a.startPage = parseStartPage(s.StartPage)
	a.downloadDir = strings.TrimSpace(s.DownloadDir)
	a.downloadConfirmOff = s.DownloadConfirm != nil && !*s.DownloadConfirm
	a.enabledModes = parseEnabledModes(s.EnabledModes)
	a.mode = parseAppMode(s.Mode)
	if !a.isModeEnabled(a.mode) {
		a.mode = a.firstEnabledMode()
	}
	a.hgStartPage = parseHGStartPage(s.HGStartPage)
	a.hgAutoNextOff = s.HGAutoNext != nil && !*s.HGAutoNext
	a.hgNextSeasonOff = s.HGNextSeason != nil && !*s.HGNextSeason
	a.hgQuality = parseHGQuality(s.HGQuality)
	a.biliStartPage = parseBiliStartPage(s.BiliStartPage)
	a.biliAutoPipOff = s.BiliAutoPip != nil && !*s.BiliAutoPip
	a.biliAutoNextOff = s.BiliAutoNext != nil && !*s.BiliAutoNext
	a.biliQuality = parseBiliQuality(s.BiliQuality)
	a.biliGridDensity = normalizeBiliGridDensity(s.BiliGridDensity)
	a.biliWatchLayout = normalizeBiliWatchLayout(s.BiliWatchLayout)
	a.biliRight = [2]biliRightAction{parseBiliRightAction(s.BiliRightClick), parseBiliRightAction(s.BiliRightDouble)}
	a.biliDrawerW = max(0, s.BiliDrawerWidth)
	a.sponsor.on, a.sponsor.server, a.sponsor.policy = s.BiliSponsor, s.BiliSponsorServer, loadSponsorPolicy(s.BiliSponsorPolicy)
	a.neteaseStartPage = parseNeteaseStartPage(s.NeteaseStartPage)
	a.neteaseQuality = netease.ParseQuality(s.NeteaseQuality)
	a.neteasePlayMode = parseNeteasePlayMode(s.NeteasePlayMode)
	a.neteaseShowTransOff = s.NeteaseShowTrans != nil && !*s.NeteaseShowTrans
	a.hgDirect = hgDirect
	a.hgSignerURL = strings.TrimSpace(s.HGSignerURL)
	a.hgSignerToken = strings.TrimSpace(s.HGSignerToken)
	a.hgSourceReader = s.HGSourceReader
	a.hgDenseGrid = s.HGDenseGrid
	a.applyThemeSource()
	a.loudnessNorm = s.LoudnessNorm
	loudnessNormNow.Store(a.loudnessNorm)
	a.startMuteOff = s.StartMute != nil && !*s.StartMute
	a.applyVolume(s.Volume, s.Muted)
	for i := range modeCount {
		m := appMode(i)
		sp := s.ModeSpeeds[m.String()] // 0, read as 1x, for one left out
		if s.ModeSpeeds == nil {       // kept before #217: one speed for all
			sp = s.PlaybackSpeed
		}
		a.speeds[m] = clampSpeed(sp)
	}
	a.applyRate()
	a.speedStep = s.SpeedStep
	a.setKeyBindings(resolveKeys(s.KeyBindings))
	a.bossKey = parseBossKey(s.BossKey)
	a.subSize = s.SubtitleSize
	if s.AISub != nil {
		a.aiSub.cfg = s.AISub.Normalized()
	} else {
		a.aiSub.cfg = aisub.Config{}
	}
	a.aiSub.autoEnable = s.AISubAuto
	a.seeThrough = min(maxSeeThrough, max(0, s.SeeThrough))
	switch {
	case strings.TrimSpace(s.CloseAction) != "":
		a.setCloseAction(parseCloseAction(s.CloseAction))
	case s.CloseToTray:
		a.setCloseAction(closeActionTray)
	default:
		a.setCloseAction(closeActionAsk)
	}
	a.commentsW = max(0, s.CommentsWidth)
	if slices.ContainsFunc(blurActions, func(b struct{ value, label string }) bool { return b.value == s.BlurAction }) {
		a.blurAction = s.BlurAction
	}
	a.setClear(s.ClearScreen)
	a.dockLabels = s.DockLabels
	if slices.Contains(uiScales, s.UIScale) {
		a.uiScale = s.UIScale
	}
	a.settingsFile, a.saved = file, a.current()
	a.maybeOpenWhatsNew(settingsExisted)
}

// current is the settings as they are now.
func (a *app) current() settings {
	hgDirect := a.hgDirect
	dm := a.danmakuStyle()
	boolFalse := func(off bool) *bool {
		if !off {
			return nil
		}
		f := false
		return &f
	}
	autoCheckUpdate := boolFalse(!a.upd.auto)
	dmMerge := boolFalse(a.dmMergeOff)
	bossKey := ""
	if a.bossKey.key != 0 {
		bossKey = a.bossKey.String()
	}
	var aiSubCfg *aisub.Config
	if norm := a.aiSub.cfg.Normalized(); !norm.IsZero() {
		aiSubCfg = &norm
	}
	return settings{
		AutoNext:         a.autoNext,
		ReverseNext:      a.reverseNext,
		FollowLatest:     a.followLatest,
		SearchVideos:     a.searchVideos,
		SkipLive:         a.skipLive,
		SkipAds:          a.skipAds,
		AutoHideHUD:      a.autoHideHUD,
		LoudnessNorm:     a.loudnessNorm,
		Danmaku:          !a.dmOff,
		DanmakuSpeed:     dm.Speed,
		DanmakuSize:      dm.Size,
		DanmakuWeight:    dm.Weight,
		DanmakuStroke:    dm.Stroke,
		DanmakuOpacity:   dm.Opacity,
		DanmakuArea:      dm.Area,
		DanmakuMerge:     dmMerge,
		DanmakuMergeText: a.dmMergeText,
		DanmakuOverBars:  a.dmOverBars,
		DanmakuHoverHold: a.dmHoverHold,
		DanmakuBlock:     a.dmBlock,
		Quality:          a.quality,
		LiveQuality:      a.liveQuality,
		Volume:           a.volume,
		PlaybackSpeed:    a.playSpeed(),
		ModeSpeeds:       a.modeSpeeds(),
		SpeedStep:        a.playSpeedStep(),
		Muted:            a.muted && !a.startMuted,
		StartMute:        boolFalse(a.startMuteOff),
		AutoCheckUpdate:  autoCheckUpdate,
		LastSeenVersion:  strings.TrimSpace(a.upd.lastSeenVersion),
		Theme:            a.theme,
		StartPage:        a.startPage,
		DownloadDir:      strings.TrimSpace(a.downloadDir),
		DownloadConfirm:  boolFalse(a.downloadConfirmOff),
		Mode:             a.mode.String(),
		EnabledModes:     enabledModeStrings(a.enabledModes),
		HGStartPage:      a.hgStartPage,
		HGAutoNext:       boolFalse(a.hgAutoNextOff),
		HGNextSeason:     boolFalse(a.hgNextSeasonOff),
		HGQuality:        a.hgQuality,
		BiliStartPage:    a.biliStartPage,
		BiliAutoPip:      boolFalse(a.biliAutoPipOff),
		BiliAutoNext:     boolFalse(a.biliAutoNextOff),
		BiliQuality:      a.biliQuality,
		BiliGridDensity:   normalizeBiliGridDensity(a.biliGridDensity),
		BiliWatchLayout:   normalizeBiliWatchLayout(a.biliWatchLayout),
		BiliRightClick:    string(a.biliRight[0]),
		BiliRightDouble:   string(a.biliRight[1]),
		BiliDrawerWidth:   a.biliDrawerW,
		BiliSponsor:       a.sponsor.on,
		BiliSponsorServer: strings.TrimSpace(a.sponsor.server),
		BiliSponsorPolicy: cloneSponsorPolicy(a.sponsor.policy),
		NeteaseStartPage: a.neteaseStartPage,
		NeteaseQuality:   string(a.neteaseQuality),
		NeteasePlayMode:  neteasePlayModeKey(a.neteasePlayMode),
		NeteaseShowTrans: boolFalse(a.neteaseShowTransOff),
		HGDirect:         &hgDirect,
		HGSignerURL:      strings.TrimSpace(a.hgSignerURL),
		HGSignerToken:    strings.TrimSpace(a.hgSignerToken),
		HGSourceReader:   a.hgSourceReader,
		HGDenseGrid:      a.hgDenseGrid,
		SubtitleSize:     a.subSize,
		AISub:            aiSubCfg,
		AISubAuto:        a.aiSub.autoEnable,
		SeeThrough:       a.seeThrough,
		CloseAction:      onOff(a.closeAction == closeActionAsk, "", a.closeAction.String()),
		CloseToTray:      a.closeAction == closeActionTray,
		CommentsWidth:    a.commentsW,
		BlurAction:       a.blurAction,
		ClearScreen:      a.clear,
		DockLabels:       a.dockLabels,
		UIScale:          onOff(a.uiScale == 1, 0, a.uiScale),
		KeyBindings:      a.keyOverrides,
		BossKey:          bossKey,
	}
}

const settingsSaveDebounce = 400 * time.Millisecond

func (s settings) clone() settings {
	s.DanmakuBlock = slices.Clone(s.DanmakuBlock)
	s.KeyBindings = maps.Clone(s.KeyBindings)
	s.BiliSponsorPolicy = maps.Clone(s.BiliSponsorPolicy)
	if s.AISub != nil {
		cp := *s.AISub
		s.AISub = &cp
	}
	return s
}

func (a *app) saveSettings() {
	a.saveSettingsAt(time.Now(), true)
}

// saveSettingsAt persists changed settings atomically (owner-only 0600) and
// returns when the view should try again (for debounce or after a failed write).
func (a *app) saveSettingsAt(now time.Time, force bool) time.Duration {
	const retryDelay = 5 * time.Second
	s := a.current()
	if a.settingsFile == "" || s.equal(a.saved) {
		a.settingsRetryAt = time.Time{}
		a.settingsDirtyAt = time.Time{}
		a.settingsPendingValid = false
		return 0
	}
	if !force && a.settingsDebounce > 0 {
		if !a.settingsPendingValid || !s.equal(a.settingsPending) {
			a.settingsPending = s.clone()
			a.settingsPendingValid = true
			a.settingsDirtyAt = now
			return a.settingsDebounce
		}
		if wait := a.settingsDirtyAt.Add(a.settingsDebounce).Sub(now); wait > 0 {
			return wait
		}
	}
	if wait := a.settingsRetryAt.Sub(now); !force && wait > 0 {
		return wait
	}
	b, err := json.MarshalIndent(s, "", "  ")
	dir := filepath.Dir(a.settingsFile)
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	var tmpPath string
	if err == nil {
		var f *os.File
		f, err = os.CreateTemp(dir, ".settings-*.tmp")
		if err == nil {
			tmpPath = f.Name()
			_, err = f.Write(b)
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err == nil {
				_ = os.Chmod(tmpPath, 0o600)
			}
		}
	}
	if err == nil {
		err = os.Rename(tmpPath, a.settingsFile)
	}
	if err != nil {
		if tmpPath != "" {
			_ = os.Remove(tmpPath)
		}
		firstFailure := a.settingsRetryAt.IsZero()
		a.settingsRetryAt = now.Add(retryDelay)
		if firstFailure {
			a.toast = "设置没存上：" + err.Error()
			return time.Millisecond
		}
		return retryDelay
	}
	a.saved = s.clone()
	a.settingsRetryAt = time.Time{}
	a.settingsDirtyAt = time.Time{}
	a.settingsPendingValid = false
	return 0
}

// qualityChoices are the settings dialog's definitions, Douyin's pick first.
var qualityChoices = []string{"智能", "4K", "2K", "1080P", "720P", "540P"}

var hgQualityChoices = []string{"智能", "1080P", "720P", "540P"}

func parseHGQuality(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "1080P":
		return "1080P"
	case "720P":
		return "720P"
	case "540P":
		return "540P"
	default:
		return ""
	}
}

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

var hgStartPages = []startPageSpec{
	{key: "", label: "发现"},
	{key: "rank", label: "榜单"},
	{key: "filter", label: "分类"},
	{key: "new", label: "上新"},
	{key: "track", label: "追剧"},
}

func parseHGStartPage(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "rank":
		return "rank"
	case "filter":
		return "filter"
	case "new":
		return "new"
	case "track":
		return "track"
	default:
		return ""
	}
}

func parseHGStartPageRoot(s string) hgRootKind {
	switch parseHGStartPage(s) {
	case "rank":
		return hgRootRank
	case "filter":
		return hgRootFilter
	case "new":
		return hgRootNew
	case "track":
		return hgRootTrack
	default:
		return hgRootDiscover
	}
}

var biliStartPages = []startPageSpec{
	{key: "", label: "首页"},
	{key: "dynamic", label: "动态"},
	{key: "popular", label: "热门"},
	{key: "rank", label: "排行榜"},
	{key: "pgc", label: "番剧"},
	{key: "live", label: "直播"},
	{key: "mine", label: "我的"},
}

func parseBiliStartPage(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "dynamic":
		return "dynamic"
	case "popular":
		return "popular"
	case "rank":
		return "rank"
	case "pgc":
		return "pgc"
	case "live":
		return "live"
	case "mine":
		return "mine"
	default:
		return ""
	}
}

func parseBiliStartPageRoot(s string) biliRootKind {
	switch parseBiliStartPage(s) {
	case "dynamic":
		return biliRootDynamic
	case "popular":
		return biliRootPopular
	case "rank":
		return biliRootRank
	case "pgc":
		return biliRootPGC
	case "live":
		return biliRootLive
	case "mine":
		return biliRootMine
	default:
		return biliRootHome
	}
}

type biliQualitySpec struct {
	qn    int
	label string
}

var biliQualitySpecs = []biliQualitySpec{
	{qn: 0, label: "智能"},
	{qn: 120, label: "4K"},
	{qn: 116, label: "1080P60"},
	{qn: 112, label: "1080P+"},
	{qn: 80, label: "1080P"},
	{qn: 64, label: "720P"},
	{qn: 32, label: "480P"},
	{qn: 16, label: "360P"},
}

func parseBiliQuality(qn int) int {
	for _, spec := range biliQualitySpecs {
		if spec.qn == qn {
			return qn
		}
	}
	return 0
}

func biliQualitySettingLabel(qn int) string {
	for _, spec := range biliQualitySpecs {
		if spec.qn == qn {
			return spec.label
		}
	}
	return "智能"
}

var neteaseStartPages = []startPageSpec{
	{key: "", label: "发现"},
	{key: "playlists", label: "歌单"},
	{key: "toplists", label: "排行榜"},
	{key: "mine", label: "我的"},
}

func parseNeteaseStartPage(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "playlists":
		return "playlists"
	case "toplists":
		return "toplists"
	case "mine":
		return "mine"
	default:
		return ""
	}
}

func parseNeteaseStartPageRoot(s string) neteaseRootKind {
	switch parseNeteaseStartPage(s) {
	case "playlists":
		return neteaseRootPlaylists
	case "toplists":
		return neteaseRootToplists
	case "mine":
		return neteaseRootMine
	default:
		return neteaseRootDiscover
	}
}

type neteasePlayModeSpec struct {
	mode  neteasePlayMode
	key   string
	label string
}

var neteasePlayModeSpecs = []neteasePlayModeSpec{
	{mode: neteaseModeListLoop, key: "", label: "列表循环"},
	{mode: neteaseModeSingleLoop, key: "single", label: "单曲循环"},
	{mode: neteaseModeShuffle, key: "shuffle", label: "随机播放"},
}

func parseNeteasePlayMode(s string) neteasePlayMode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "single":
		return neteaseModeSingleLoop
	case "shuffle":
		return neteaseModeShuffle
	default:
		return neteaseModeListLoop
	}
}

func neteasePlayModeKey(m neteasePlayMode) string {
	switch m {
	case neteaseModeSingleLoop:
		return "single"
	case neteaseModeShuffle:
		return "shuffle"
	default:
		return ""
	}
}

// settingsPage is a page of the settings, which the dialog's side lists.
type settingsPage int

const (
	settingsPlay settingsPage = iota
	settingsAISub
	settingsDanmaku
	settingsModules
	settingsDouyin
	settingsHongguo
	settingsBili
	settingsNetease
	settingsKeys
	settingsAccount
	settingsUpdate
)

var settingsPageNames = [...]string{"播放", "AI 字幕", "弹幕", "功能模块", "抖音", "红果短剧", "哔哩哔哩", "网易云音乐", "快捷键", "账号", "更新"}

func (a *app) isSettingsPageVisible(p settingsPage) bool {
	switch p {
	case settingsDouyin:
		return a.isModeEnabled(modeDouyin)
	case settingsHongguo:
		return a.isModeEnabled(modeHongguo)
	case settingsBili:
		return a.isModeEnabled(modeBili)
	case settingsNetease:
		return a.isModeEnabled(modeNetease)
	case settingsAccount:
		return !(a.c == nil && a.mode != modeHongguo && a.mode != modeBili && a.mode != modeNetease)
	default:
		return true
	}
}

// openSettings opens the settings on page p rather than the mode's own.
func (a *app) openSettings(p settingsPage) {
	a.settingsOpen, a.settingsWasOpen, a.settingsPage = true, true, p
}

// settingsDialog is the settings, over the window while open: its pages
// listed down the side, the one chosen beside them in cards of rows. It
// opens on the active interface's own page.
func (a *app) settingsDialog(c *ui.Context) {
	if a.settingsOpen && !a.settingsWasOpen {
		switch a.mode {
		case modeDouyin:
			a.settingsPage = settingsDouyin
		case modeHongguo:
			a.settingsPage = settingsHongguo
		case modeBili:
			a.settingsPage = settingsBili
		case modeNetease:
			a.settingsPage = settingsNetease
		default:
			a.settingsPage = settingsPlay
		}
	}
	if !a.isSettingsPageVisible(a.settingsPage) {
		a.settingsPage = settingsModules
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
				ui.Column(c.Key("settings-nav")).Width(172).Padding(18, 12, 18, 12).Gap(2).
					Background(onOff(pal.dark, pal.raised, pal.bg)).Role(ui.RoleTabList).Children(func() {
					ui.Text(c, "设置").FontSize(17).FontWeight(700).TextColor(pal.strong).Padding(0, 10, 12, 10)
					seenPlatformNav := false
					for i, name := range settingsPageNames {
						p := settingsPage(i)
						if !a.isSettingsPageVisible(p) {
							continue
						}
						isPlatformPage := p == settingsDouyin || p == settingsHongguo || p == settingsBili || p == settingsNetease
						if isPlatformPage && !seenPlatformNav {
							seenPlatformNav = true
							ui.Box(c.Key("settings-nav-div-platforms")).Height(1).Margin(6, 10).Background(pal.hairline)
						} else if p == settingsKeys {
							ui.Box(c.Key("settings-nav-div-" + name)).Height(1).Margin(6, 10).Background(pal.hairline)
						}
						on := p == a.settingsPage
						b := ui.ButtonBase(c.Key("settings-nav-" + name)).Role(ui.RoleTab).AccessSelected(on).Label(name).
							Height(34).PaddingX(12).Radius(8).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false)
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
	startPageRow := func(key, note, labelName string, specs []startPageSpec, cur *string) {
		row("启动默认页", note, func() {
			labels := make([]string, len(specs))
			label := specs[0].label
			for i, sp := range specs {
				labels[i] = sp.label
				if sp.key == *cur {
					label = sp.label
				}
			}
			if ui.Select(c.Key(key), &label, labels).Width(120).Label(labelName).Changed() {
				*cur = specs[slices.Index(labels, label)].key
			}
		})
	}
	douyinAccountRow := func() {
		who := "没登录"
		if a.signedIn {
			who = a.me.Name
		}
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
	}
	biliAccountRow := func() {
		signedIn := a.bili != nil && a.bili.signedIn
		who := "没登录"
		if signedIn {
			who = a.bili.account.Name
			if who == "" {
				who = "已登录"
			}
		}
		row("哔哩哔哩账号", who, func() {
			if !signedIn {
				if ui.Button(c.Key("bili-settings-login"), "扫码登录").Clicked() {
					a.settingsOpen = false
					a.biliOpenLogin()
				}
			} else if ui.Button(c.Key("bili-settings-logout"), "退出登录").Clicked() {
				a.settingsOpen = false
				a.biliLogout()
			}
		})
	}
	neteaseAccountRow := func() {
		signedIn := a.netease != nil && a.netease.signedIn
		who := "没登录"
		if signedIn {
			who = a.netease.account.Nickname
			if who == "" {
				who = "已登录"
			}
		}
		row("网易云音乐账号", who, func() {
			if !signedIn {
				if ui.Button(c.Key("netease-settings-login"), "扫码登录").Clicked() {
					a.settingsOpen = false
					a.neteaseOpenLogin()
				}
			} else if ui.Button(c.Key("netease-settings-logout"), "退出登录").Clicked() {
				a.settingsOpen = false
				a.neteaseLogout()
			}
		})
	}
	switch a.settingsPage {
	case settingsPlay:
		group("", func() {
			row("音量均衡", "自动平衡不同视频、直播间和音乐的响度差异", func() {
				on := a.loudnessNorm
				if ui.Switch(c.Key("loudnessNorm"), &on).Label("音量均衡开关").Changed() {
					a.setLoudnessNorm(on)
				}
			})
			speedMode := a.mode // the mode whose speed this row sets; music has none
			if speedMode == modeNetease {
				speedMode = modeDouyin
			}
			row("倍速", modeTitle(speedMode)+"的倍速；各模式分别记住，重启后保留，直播和音乐除外", func() {
				choices := speeds
				if sp := a.speedOf(speedMode); !slices.Contains(speeds, sp) { // set by the speed keys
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
				label := fmt.Sprintf("%gx", a.speedOf(speedMode))
				if ui.Select(c.Key("playbackSpeed"), &label, labels).Width(120).Label("倍速选择").Changed() {
					a.setSpeed(speedMode, choices[slices.Index(labels, label)])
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
			row("清屏模式", "只显示视频画面，隐藏标题、右侧按钮和弹幕，切视频时不弹出播放条；也可按 J 切换", func() {
				on := a.clear
				if ui.Switch(c.Key("clearScreen"), &on).Label("清屏模式开关").Changed() {
					a.setClear(on)
				}
			})
		})
		group("窗口", func() {
			row("外观主题", "浅色、深色或跟随系统外观", func() {
				labels := make([]string, len(themeChoices))
				label := themeChoices[0].label
				for i, tc := range themeChoices {
					labels[i] = tc.label
					if tc.key == a.theme {
						label = tc.label
					}
				}
				sel := ui.Select(c.Key("themeMode"), &label, labels).Width(120).Label("外观主题选择")
				if sel.Changed() {
					if idx := slices.Index(labels, label); idx >= 0 {
						var origin ui.Point
						if b := sel.Bounds(); b.W > 0 && b.H > 0 {
							origin = ui.Point{X: b.X + b.W/2, Y: b.Y + b.H/2}
						}
						a.setThemeAt(c, themeChoices[idx].key, origin)
					}
				}
			})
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
			row("侧栏显示文字", "左侧栏每个图标下面一直显示名称，侧栏宽度不变", func() {
				ui.Switch(c.Key("dockLabels"), &a.dockLabels).Label("侧栏显示文字开关")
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
			row("切走窗口时", "切到别的程序时暂停或转到小窗，切回来接着播；小窗支持抖音、红果和 B 站，网易云音乐不弹小窗", func() {
				labels, label := make([]string, len(blurActions)), ""
				for i, b := range blurActions {
					labels[i] = b.label
					if b.value == a.blurAction {
						label = b.label
					}
				}
				if ui.Select(c.Key("blurAction"), &label, labels).Width(140).Label("切走窗口时选择").Changed() {
					a.blurAction, a.blurResume, a.blurPip = blurActions[slices.Index(labels, label)].value, nil, false
				}
			})
			bossKeyRow("老板键", "全局快捷键，按下立即暂停并隐藏到托盘，再按恢复")
		})
	case settingsModules:
		enabledCount := len(a.enabledModeList())
		ui.Text(c, "按需开启或停用平台功能。未启用的平台会从切换菜单与全站搜索中隐藏，也不占用后台资源；已停用平台的本地配置与登录状态会保留，随时可重新添加。").
			FontSize(12.5).LineHeight(1.5).TextColor(pal.muted).Margin(0, 4, 12, 4)

		group(fmt.Sprintf("已启用 %d / %d 个功能", enabledCount, len(modeCatalog)), func() {
			for idx, item := range modeCatalog {
				item := item
				enabled := a.isModeEnabled(item.mode)
				active := a.mode == item.mode
				onlyOne := enabled && enabledCount <= 1
				if idx > 0 {
					ui.Box(c).Height(1).Background(pal.hairline)
				}
				rows++
				ui.Row(c.Key("mod-row-"+item.mode.String())).Gap(14).AlignItems(ui.Center).MinHeight(64).Padding(12, 16, 12, 16).Children(func() {
					ui.Image(c, item.icon()).Size(28, 28).Shrink(0)
					ui.Column(c).Gap(3).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, item.title).FontSize(14).FontWeight(600).TextColor(onOff(enabled, pal.strong, pal.muted)).SingleLine()
							statusText := "未安装"
							statusBg := pal.raised
							statusCol := pal.faint
							switch {
							case active:
								statusText = "当前使用"
								statusBg = pal.accent.Alpha(0.16)
								statusCol = pal.accent
							case enabled:
								statusText = "已启用"
								statusBg = pal.raised
								statusCol = pal.muted
							}
							ui.Box(c).Padding(2, 7).Radius(999).Background(statusBg).Children(func() {
								ui.Text(c, statusText).FontSize(11).FontWeight(600).TextColor(statusCol).SingleLine()
							})
						})
						desc := item.summary
						switch item.mode {
						case modeDouyin:
							if !a.hasWebView2Runtime() {
								desc += " · 缺少 WebView2 运行时（登录必需，添加后自动安装）"
							}
						case modeHongguo:
							if !a.hasHEVCDecoder() {
								desc += " · 缺少 HEVC 视频扩展（播放必需，添加后自动安装）"
							}
						case modeBili:
							if !a.hasHEVCDecoder() {
								desc += " · 推荐安装 HEVC 视频扩展（开启高清硬解）"
							}
						case modeNetease:
							desc += " · 无需额外系统组件"
						}
						ui.Text(c, desc).FontSize(12).TextColor(pal.faint)
					})
					ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						if enabled {
							if !active {
								if ui.Button(c.Key("mod-open-"+item.mode.String()), "打开").Label("打开"+item.title).Clicked() {
									a.settingsOpen = false
									a.switchMode(item.mode)
								}
							}
							on := true
							sw := ui.Switch(c.Key("mod-sw-"+item.mode.String()), &on).Label("启用" + item.title)
							if onlyOne {
								sw.Disabled(true).Tooltip("至少保留一个功能模块")
							} else if sw.Changed() {
								a.setModeEnabled(item.mode, on)
							}
						} else {
							if ui.Button(c.Key("mod-add-"+item.mode.String()), "添加").Label("添加"+item.title).Clicked() {
								a.setModeEnabled(item.mode, true)
							}
						}
					})
				})
			}
		})
		needWV2 := a.isModeEnabled(modeDouyin)
		needHEVC := a.isModeEnabled(modeHongguo) || a.isModeEnabled(modeDouyin) || a.isModeEnabled(modeBili)
		if needWV2 || needHEVC {
			group("所需运行组件", func() {
				if needWV2 {
					wvReady := a.hasWebView2Runtime()
					note := "抖音登录与互动必需，当前未检测到可用运行时"
					switch {
					case wvReady:
						note = "已安装 · 抖音登录与互动已就绪"
					case a.wv2ModInstalling:
						note = a.wv2ModStatus
						if note == "" {
							note = "正在安装 WebView2 运行时…"
						}
					case a.wv2ModErr != "":
						note = "自动安装未完成：" + a.wv2ModErr
					}
					row("WebView2 运行时", note, func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							switch {
							case wvReady:
								ui.Text(c, "已就绪").FontSize(12.5).FontWeight(600).TextColor(pal.muted).SingleLine()
							case a.wv2ModInstalling:
								ui.Button(c.Key("mod-wv2-installing"), "安装中…").Disabled(true)
							default:
								if a.wv2ModErr != "" {
									if ui.Button(c.Key("mod-wv2-browser"), "浏览器下载").Clicked() {
										a.openWebView2DownloadPage()
									}
								}
								btnLabel := onOff(a.wv2ModErr != "", "重试安装", "一键安装")
								if ui.Button(c.Key("mod-wv2-install"), btnLabel).Label("安装 WebView2 运行时").Clicked() {
									a.installWebView2ForModule()
								}
							}
						})
					})
				}
				if needHEVC {
					hevcReady := a.hasHEVCDecoder()
					note := "红果短剧播放必需，抖音/B站 1080P/4K 高清硬解推荐"
					switch {
					case hevcReady:
						note = "已安装 · 支持红果短剧播放与高清视频硬解"
					case a.hevc.state == hevcFixInstalling:
						note = fmt.Sprintf("正在下载并安装微软免费 HEVC 视频扩展… %d%%", a.hevc.percent)
					case a.hevc.state == hevcFixFailed:
						note = "自动安装未成功，可重试或前往微软商店免费获取"
					}
					row("HEVC 视频扩展", note, func() {
						ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
							switch {
							case hevcReady:
								ui.Text(c, "已就绪").FontSize(12.5).FontWeight(600).TextColor(pal.muted).SingleLine()
							case a.hevc.state == hevcFixInstalling:
								ui.Button(c.Key("mod-hevc-installing"), "安装中…").Disabled(true)
							default:
								if a.hevc.state == hevcFixFailed {
									if ui.Button(c.Key("mod-hevc-store"), "打开微软商店").Clicked() {
										if a.openExternalURL != nil {
											_ = a.openExternalURL(hevcStoreURL)
										} else {
											_ = openExternalBrowser(hevcStoreURL)
										}
									}
								}
								btnLabel := onOff(a.hevc.state == hevcFixFailed, "重试安装", "一键安装")
								if ui.Button(c.Key("mod-hevc-install"), btnLabel).Label("安装 HEVC 视频扩展").Clicked() {
									a.startHEVCInstall(false, false, func() {
										a.toast = "HEVC 视频扩展安装完成"
									})
								}
							}
						})
					})
				}
			})
		}
		if disabled := a.disabledModeList(); len(disabled) > 0 {
			group("快捷操作", func() {
				row("启用全部功能", "一次性添加所有未启用的平台模块，并自动补齐所需组件", func() {
					if ui.Button(c.Key("mod-enable-all"), "全部添加").Clicked() {
						a.enabledModes = nil
						a.saveSettings()
						a.toast = "已启用全部 4 个功能模块"
						for _, dm := range disabled {
							if msg := a.ensureModuleResources(dm); msg != "已添加 "+modeTitle(dm) {
								a.toast = "已启用全部功能，正在自动补齐所需运行组件…"
							}
						}
						a.redraw()
					}
				})
			})
		}
	case settingsDouyin:
		q := a.quality
		if q == "" {
			q = "智能"
		}
		group("播放", func() {
			startPageRow("startPage", "打开抖音时默认进入的页面，选「推荐」直接播放第一个视频", "启动默认页选择", douyinStartPages, &a.startPage)
			row("连播", "播完自动下一个", func() { ui.Switch(c.Key("autoNext"), &a.autoNext).Label("连播开关") })
			row("启动时静音", "打开应用进入抖音时先不出声，手动开启声音后恢复原音量", func() {
				on := !a.startMuteOff
				if ui.Switch(c.Key("startMute"), &on).Label("启动时静音开关").Changed() {
					a.startMuteOff = !on
					a.soundChosen = true // for the next launch, not what plays now
				}
			})
			row("跳过直播", "推荐、关注等视频流自动跳过直播间（「直播」页不受影响）", func() {
				on := a.skipLive
				if ui.Switch(c.Key("skipLive"), &on).Label("跳过直播开关").Changed() {
					a.setSkipLive(on)
				}
			})
			row("跳过广告带货", "推荐流自动跳过抖音标为广告的视频，包括带货推广（作者主页、搜索不受影响）", func() {
				on := a.skipAds
				if ui.Switch(c.Key("skipAds"), &on).Label("跳过广告带货开关").Changed() {
					a.setSkipAds(on)
				}
			})
			row("自动隐藏界面", "鼠标静止时自动隐藏底栏、标题与互动栏；关闭则常驻显示（清屏时仍隐藏）", func() {
				ui.Switch(c.Key("autoHideHUD"), &a.autoHideHUD).Label("自动隐藏界面开关")
			})
			row("清晰度", "智能：按网速自动选择", func() {
				if ui.Select(c.Key("quality"), &q, qualityChoices).Width(120).Label("清晰度").Changed() {
					a.setQuality(q)
				}
			})
		})
		a.localSettings(c, group, row)
		group("下载", func() {
			dlDir, _, custom, _ := a.resolvedDownloadDir()
			dirNote := "默认：系统「下载」文件夹"
			if dlDir != "" {
				if custom {
					dirNote = dlDir
				} else {
					dirNote = "默认：" + dlDir
				}
			}
			row("下载目录", dirNote, func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					pickBtn := ui.Button(c.Key("download-dir-pick"), onOff(a.pickingDownloadDir, "选择中…", "选择目录")).Label("选择下载目录")
					if a.pickingDownloadDir {
						pickBtn.Disabled(true)
					} else if pickBtn.Clicked() {
						a.chooseDownloadDir(dlDir, func(picked string) {
							a.downloadDir = picked
							a.saveSettings()
							a.toast = "下载目录已设为 " + picked
						})
					}
					if dlDir != "" {
						if ui.Button(c.Key("download-dir-open"), "打开").Label("打开下载目录").Clicked() {
							a.openDownloadPath(dlDir, false)
						}
					}
					if custom {
						if ui.Button(c.Key("download-dir-reset"), "恢复默认").Label("恢复默认下载目录").Clicked() {
							a.downloadDir = ""
							a.saveSettings()
							a.toast = "已恢复默认下载目录"
						}
					}
				})
			})
			confirmBefore := !a.downloadConfirmOff
			row("下载前确认", "点击下载时先确认保存位置和文件名，避免误触直接开始下载", func() {
				if ui.Switch(c.Key("downloadConfirm"), &confirmBefore).Label("下载前确认开关").Changed() {
					a.downloadConfirmOff = !confirmBefore
				}
			})
		})
		if a.c != nil {
			group("账号", func() {
				douyinAccountRow()
			})
		}
	case settingsAISub:
		a.aiSubSettings(c, group, row)
	case settingsDanmaku:
		on := !a.dmOff
		hoverHold := a.dmHoverHold
		group("", func() {
			row("显示弹幕", "", func() {
				if ui.Switch(c.Key("danmaku"), &on).Label("显示弹幕开关").Changed() {
					a.dmOff = !on
				}
			})
			row("悬停高亮弹幕", "鼠标移到弹幕上时原地停住并高亮显示；默认关闭以避免与点击暂停冲突", func() {
				if ui.Switch(c.Key("dmHoverHold"), &hoverHold).Label("悬停高亮弹幕开关").Changed() {
					a.dmHoverHold = hoverHold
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
			if merge {
				row("合并计数样式", "彩色角标「来了×12」，或同色括号「来了(12)」", func() {
					cur := onOff(a.dmMergeText, "同色括号", "彩色角标")
					if ui.Select(c.Key("dmMergeText"), &cur, []string{"彩色角标", "同色括号"}).Width(120).Label("合并计数样式").Changed() {
						a.dmMergeText = cur == "同色括号"
					}
				})
			}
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
		hgQ := a.hgQuality
		if hgQ == "" {
			hgQ = "智能"
		}
		hgAutoNext := !a.hgAutoNextOff
		group("播放", func() {
			startPageRow("hgStartPage", "打开红果短剧时默认进入的页面", "红果启动默认页选择", hgStartPages, &a.hgStartPage)
			row("自动连播下一集", "播完当前剧集后自动切换到下一集", func() {
				if ui.Switch(c.Key("hgAutoNext"), &hgAutoNext).Label("红果自动连播开关").Changed() {
					a.hgAutoNextOff = !hgAutoNext
				}
			})
			hgNextSeason := !a.hgNextSeasonOff
			row("自动连播下一季", "多季短剧播完一季的最后一集，接着播下一季第 1 集", func() {
				if ui.Switch(c.Key("hgNextSeason"), &hgNextSeason).Label("自动连播下一季开关").Changed() {
					a.hgNextSeasonOff = !hgNextSeason
				}
			})
			row("清晰度", "智能：按网速自动选择", func() {
				if ui.Select(c.Key("hgQuality"), &hgQ, hgQualityChoices).Width(120).Label("红果清晰度").Changed() {
					a.setHGDefaultQuality(hgQ)
				}
			})
		})
		group("网络与账号", func() {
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
		ui.Text(c, "签名服务").FontSize(12).FontWeight(600).TextColor(pal.faint).Margin(18, 4, 8, 4)
		warnBg := onOff(pal.dark, ui.RGBA(245, 158, 11, 0.12), ui.RGBA(245, 158, 11, 0.10))
		warnBd := onOff(pal.dark, ui.RGBA(251, 191, 36, 0.28), ui.RGBA(217, 119, 6, 0.28))
		warnInk := onOff(pal.dark, ui.Hex("#fbbf24"), ui.Hex("#b45309"))
		warnBody := onOff(pal.dark, ui.RGBA(253, 230, 138, 0.88), ui.RGBA(146, 64, 14, 0.90))
		ui.Row(c.Key("hg-signer-warning")).Gap(10).Padding(10, 14).Margin(0, 0, 10, 0).Radius(12).
			AlignItems(ui.Start).Background(warnBg).Border(1, warnBd).Children(func() {
			ui.Icon(c, iconWarning).Size(15, 15).TextColor(warnInk).Margin(2, 0, 0, 0)
			ui.Column(c).Gap(3).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Text(c, "安全警告：仅限自建或可信签名服务").FontSize(12.5).FontWeight(600).TextColor(warnInk)
				ui.Text(c, "日常请留空使用内置签名。配置外部签名服务会将红果请求参数发送至该服务器，请勿填写不可信的第三方地址，远程服务建议使用 HTTPS 并配置 Token。").
					FontSize(11.5).LineHeight(1.45).TextColor(warnBody)
			})
		})
		group("", func() {
			row("地址", "留空使用内置签名", func() {
				field("hgSignerURL", &a.hgSignerURLBox, &a.hgSignerURL, "https://...", "红果签名服务地址")
			})
			row("Token", "可选", func() {
				field("hgSignerToken", &a.hgSignerTokenBox, &a.hgSignerToken, "Token", "红果签名服务 Token")
			})
		})
	case settingsBili:
		autoPip := !a.biliAutoPipOff
		biliAutoNext := !a.biliAutoNextOff
		group("播放", func() {
			startPageRow("biliStartPage", "打开哔哩哔哩时默认进入的页面", "B站启动默认页选择", biliStartPages, &a.biliStartPage)
			row("离开播放页自动小窗", "视频、番剧或直播播放时，返回或切换页面自动弹出小窗继续播放", func() {
				if ui.Switch(c.Key("biliAutoPip"), &autoPip).Label("B站自动小窗开关").Changed() {
					a.biliAutoPipOff = !autoPip
				}
			})
			row("分 P / 番剧自动连播", "播完当前分 P 或剧集后自动播放下一集", func() {
				if ui.Switch(c.Key("biliAutoNext"), &biliAutoNext).Label("B站自动连播开关").Changed() {
					a.biliAutoNextOff = !biliAutoNext
				}
			})
			row("默认清晰度", "智能：按账号权限自动选择最高画质", func() {
				labels := make([]string, len(biliQualitySpecs))
				for i, spec := range biliQualitySpecs {
					labels[i] = spec.label
				}
				label := biliQualitySettingLabel(a.biliQuality)
				if ui.Select(c.Key("biliQuality"), &label, labels).Width(120).Label("B站清晰度").Changed() {
					a.setBiliDefaultQuality(biliQualitySpecs[slices.Index(labels, label)].qn)
				}
			})
			for i, what := range [2]struct{ key, title, note string }{
				{"biliRightClick", "B 站画面右键单击", "在 B 站视频画面上按一下鼠标右键"},
				{"biliRightDouble", "B 站画面右键双击", "设了双击时，单击会稍等片刻确认不是双击"},
			} {
				row(what.title, what.note, func() {
					labels, cur := make([]string, len(biliRightActions)), ""
					for j, r := range biliRightActions {
						labels[j] = r.label
						if r.value == a.biliRight[i] {
							cur = r.label
						}
					}
					if ui.Select(c.Key(what.key), &cur, labels).Width(120).Label(what.title).Changed() {
						a.biliRight[i] = biliRightActions[slices.Index(labels, cur)].value
					}
				})
			}
		})
		group("账号", func() {
			biliAccountRow()
		})
		group("空降助手", func() {
			a.sponsorRows(c, row)
		})
	case settingsNetease:
		showTrans := !a.neteaseShowTransOff
		group("播放", func() {
			startPageRow("neteaseStartPage", "打开网易云音乐时默认进入的页面", "网易云启动默认页选择", neteaseStartPages, &a.neteaseStartPage)
			row("默认音质", "无损音质可能需要网易云会员账号", func() {
				labels := make([]string, len(netease.AllQualities))
				curQ := netease.ParseQuality(string(a.neteaseQuality))
				label := curQ.Label()
				for i, q := range netease.AllQualities {
					labels[i] = q.Label()
				}
				if ui.Select(c.Key("neteaseQuality"), &label, labels).Width(120).Label("网易云音质").Changed() {
					a.neteaseSetQuality(netease.AllQualities[slices.Index(labels, label)])
				}
			})
			row("默认播放模式", "队列播完后的切换方式", func() {
				labels := make([]string, len(neteasePlayModeSpecs))
				label := neteasePlayModeSpecs[0].label
				for i, spec := range neteasePlayModeSpecs {
					labels[i] = spec.label
					if spec.mode == a.neteasePlayMode {
						label = spec.label
					}
				}
				if ui.Select(c.Key("neteasePlayMode"), &label, labels).Width(120).Label("网易云播放模式").Changed() {
					a.neteaseSetPlayMode(neteasePlayModeSpecs[slices.Index(labels, label)].mode)
				}
			})
			row("显示翻译歌词", "外语歌曲在歌词页同时显示中文翻译", func() {
				if ui.Switch(c.Key("neteaseShowTrans"), &showTrans).Label("翻译歌词开关").Changed() {
					a.neteaseSetShowTrans(showTrans)
				}
			})
		})
		group("账号", func() {
			neteaseAccountRow()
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
			a.ensureBili()
			group("", func() {
				biliAccountRow()
			})
			return
		}
		if a.mode == modeNetease {
			a.ensureNetease()
			group("", func() {
				neteaseAccountRow()
			})
			return
		}
		group("", func() {
			douyinAccountRow()
		})
	case settingsUpdate:
		cur := a.currentAppVersion()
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
							a.upd.whatsNewOpen = false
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
			row("诊断信息", "反馈问题时附上：版本、系统、显卡、最近的日志和闪退记录", func() {
				if ui.Button(c.Key("diag-folder"), "打开文件夹").Clicked() {
					if err := mygo.Shell.OpenPath(logDir()); err != nil {
						a.toast = "打不开日志文件夹：" + err.Error()
					}
				}
				if ui.Button(c.Key("diag-copy"), "复制").Clicked() {
					a.copyDiagnostics()
				}
			})
		})

		if a.upd.found != nil {
			foundItems := parseReleaseNoteItems(a.upd.found.Notes)
			group("新版本 v"+a.upd.found.Version+" 更新内容", func() {
				ui.Column(c).Gap(8).Padding(12, 16, 14, 16).Children(func() {
					if len(foundItems) > 0 {
						renderReleaseNoteItems(c, foundItems)
					} else {
						ui.Text(c, "包含最新功能改进与问题修复，点击上方「查看更新」了解详情并安装。").FontSize(12.5).TextColor(pal.muted)
					}
				})
			})
		}

		if releases := a.changelogReleases(); len(releases) > 0 {
			defaultOpenVer := releases[0].Version
			if cur != "" {
				for _, rel := range releases {
					if rel.Version == cur {
						defaultOpenVer = rel.Version
						break
					}
				}
			}
			group("更新内容", func() {
				for idx, rel := range releases {
					if idx > 0 {
						ui.Box(c).Height(1).Background(pal.hairline)
					}
					expanded, hasState := a.upd.changelogOpen[rel.Version]
					if !hasState {
						expanded = rel.Version == defaultOpenVer
					}
					hdr := ui.ButtonBase(c.Key("changelog-ver-"+rel.Version)).MinHeight(46).Padding(10, 12, 10, 12).Margin(2, 4).
						Radius(10).AlignItems(ui.Center).FocusRing(false).Label("版本 v" + rel.Version + " 更新内容")
					if hdr.Hovered() {
						hdr.Background(pal.press)
					}
					hdr.Children(func() {
						ui.Row(c).Gap(8).Grow(1).AlignItems(ui.Center).Children(func() {
							ui.Text(c, "v"+rel.Version).FontSize(14).FontWeight(600).TextColor(pal.strong)
							tag := ""
							switch {
							case cur != "" && rel.Version == cur:
								tag = "当前版本"
							case idx == 0 && cur == "":
								tag = "最新"
							}
							if tag != "" {
								ui.Box(c).Height(20).PaddingX(7).Radius(6).AlignItems(ui.Center).
									Background(pal.accent.Alpha(0.14)).Children(func() {
									ui.Text(c, tag).FontSize(11).FontWeight(600).TextColor(pal.accent).SingleLine()
								})
							}
							ui.Box(c).Grow(1)
							ui.Icon(c, onOff(expanded, iconChevronDown, iconNext)).Size(14, 14).TextColor(pal.faint)
						})
					})
					if hdr.Clicked() {
						if a.upd.changelogOpen == nil {
							a.upd.changelogOpen = map[string]bool{}
						}
						a.upd.changelogOpen[rel.Version] = !expanded
					}
					if expanded {
						ui.Column(c).Gap(8).Padding(2, 16, 14, 16).Children(func() {
							if rel.Intro != "" {
								ui.Text(c, rel.Intro).FontSize(12.5).TextColor(pal.muted)
							}
							renderReleaseNoteItems(c, rel.Items)
						})
					}
				}
			})
		}
	}
}

// modeSpeeds is each mode's speed as the settings keep it: nil while every
// mode plays at 1x.
func (a *app) modeSpeeds() map[string]float64 {
	var out map[string]float64
	for i := range modeCount {
		if sp := a.speedOf(appMode(i)); sp != 1 {
			if out == nil {
				out = map[string]float64{}
			}
			out[appMode(i).String()] = sp
		}
	}
	return out
}
