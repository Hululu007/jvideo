package app

import (
	"github.com/egoist/mygo/ui"

	"douyin/internal/aisub"
	"douyin/internal/media"
)

// subSizes are 字幕大小's choices, each scaling the size the stage gives
// subtitles; every player's take it.
var subSizes = []struct {
	label string
	scale float32
}{{"小", 0.8}, {"标准", 1}, {"大", 1.25}, {"特大", 1.5}}

func (a *app) subtitleScale() float32 {
	for _, s := range subSizes {
		if s.scale == a.subSize {
			return s.scale
		}
	}
	return 1
}

// subtitleFont is the size of subtitles on a stage h high: 3.2% of it, as
// players grow captions with the picture, 15 at least, times 字幕大小.
func (a *app) subtitleFont(h float32) float32 {
	return max(15, h*0.032) * a.subtitleScale()
}

// subtitleSizeRow picks 字幕大小 at the foot of a subtitle menu.
func (a *app) subtitleSizeRow(c *ui.Context, key string) {
	ui.Box(c).FillWidth().Height(1).Margin(3, 0, 3, 0).Background(ui.RGBA(255, 255, 255, 0.12))
	ui.Row(c.Key(key)).Gap(3).Justify(ui.Center).Role(ui.RoleRadioGroup).Label(tl("字幕大小")).Children(func() {
		cur := a.subtitleScale()
		for _, s := range subSizes {
			on := s.scale == cur
			b := ui.ButtonBase(c.Key(key + ":" + s.label)).Role(ui.RoleRadio).Checked(on).Label(tl("字幕大小：" + s.label)).
				Height(26).PaddingX(8).Radius(6).Center().FocusRing(false)
			if on || b.Hovered() || b.FocusVisible() {
				b.Background(vid.press)
			}
			b.Children(func() {
				ui.Text(c, tl(s.label)).FontSize(12).FontWeight(onOff(on, 700, 500)).TextColor(onOff(on, vid.accent, vid.text)).SingleLine()
			})
			if b.Clicked() {
				a.subSize = s.scale
			}
		}
	})
}

func (a *app) slotAISubKey(s *slot) string {
	if s == nil || s.v.ID == "" {
		return ""
	}
	return "dy:" + s.v.ID
}

func (a *app) slotAISubSource(s *slot) aisub.StreamSource {
	if s == nil || s.v.ID == "" {
		return aisub.StreamSource{}
	}
	rawURL := s.v.PlayURL
	var opts media.StreamOptions
	if a.aiSub.on || a.aiSub.autoEnable && a.aiSub.cfg.Ready() {
		if s.v.Live != nil {
			opts = a.liveOptions()
		} else {
			opts = a.videoOptions(s.v)
		}
	}
	if s.v.Live != nil {
		if cands := liveCandidates(s.v, a.liveQuality, media.PreferH264); len(cands) > 0 {
			idx := min(max(s.stream, 0), len(cands)-1)
			rawURL = cands[idx]
		}
	}
	return aisub.StreamSource{
		Key:      a.slotAISubKey(s),
		URL:      rawURL,
		Headers:  opts.Headers,
		Client:   opts.Client,
		Live:     s.v.Live != nil,
		Duration: s.v.Duration,
		Media:    s.live,
	}
}

// subtitleMenu renders the Douyin player-bar AI real-time subtitle controls.
func (a *app) subtitleMenu(c *ui.Context, s *slot) {
	if s == nil || s.v.IsAlbum() {
		return
	}
	label := onOff(a.aiSub.on, "AI 字幕", "字幕")
	b := chip(c.Key("subtitle"), label, a.aiSub.on)
	b.Label(tl("字幕：" + label))
	if b.Clicked() {
		a.subtitleOpen = !a.subtitleOpen
		if a.subtitleOpen {
			a.qualityOpen, a.speedOpen, a.volumeOpen, a.dmSettingsOpen = false, false, false, false
		}
	}
	key := a.slotAISubKey(s)
	barMenu(c, "subtitle-menu", b, &a.subtitleOpen, 184, func() {
		if choice(c, "关闭字幕", !a.aiSub.on).Clicked() {
			a.subtitleOpen = false
			a.setAISubEnabled(false, key)
		}
		a.aiSubMenuItems(c, "dy-sub", key, func() { a.subtitleOpen = false }, nil)
		a.subtitleSizeRow(c, "subtitle-size")
	})
}
