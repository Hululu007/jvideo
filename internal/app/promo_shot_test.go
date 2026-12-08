package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"douyin/internal/bili"
	"douyin/internal/dy"
	"douyin/internal/hg"
	"douyin/internal/hub"
	"douyin/internal/media"
	"douyin/internal/netease"

	"github.com/egoist/mygo/ui"
)

// TestPromoShots renders the real interface for the promo video
// (promo/douyin): each state as a PNG at twice the size, the videos in it
// drawn here so no one's footage shows. It runs only with JV_PROMO_SHOT=dir.
func TestPromoShots(t *testing.T) {
	dir := os.Getenv("JV_PROMO_SHOT")
	if dir == "" {
		t.Skip("no JV_PROMO_SHOT")
	}
	t.Run("douyin", func(t *testing.T) { promoDouyin(t, dir) })
	t.Run("modes", func(t *testing.T) { promoModes(t, dir) })
	t.Run("hub", func(t *testing.T) { promoHub(t, dir) })
	t.Run("settings", func(t *testing.T) { promoSettings(t, dir) })
}

const promoW, promoH, promoScale = 1280, 800, 2

func promoTester(a *app) *ui.Tester {
	tt := ui.NewTesterWith(a.view, promoW, promoH, ui.TesterOptions{Dark: true})
	tt.SetScale(promoScale)
	return tt
}

// promoArt draws a frame of a made-up clip: a sky, a sun and two hills,
// the sun rising with t (0..1).
func promoArt(w, h int, top, bottom color.RGBA, t float64) *image.RGBA {
	m := image.NewRGBA(image.Rect(0, 0, w, h))
	sx, sy := float64(w)*0.5, float64(h)*(0.42-0.06*t)
	sr := float64(min(w, h)) * 0.17
	hill := func(x float64, base, amp, ph float64) float64 {
		return float64(h) * (base - amp*math.Sin(x/float64(w)*math.Pi*2.2+ph))
	}
	for y := 0; y < h; y++ {
		k := float64(y) / float64(h)
		row := color.RGBA{lerp8(top.R, bottom.R, k), lerp8(top.G, bottom.G, k), lerp8(top.B, bottom.B, k), 255}
		for x := 0; x < w; x++ {
			c := row
			if math.Hypot(float64(x)-sx, float64(y)-sy) < sr {
				c = color.RGBA{255, 244, 222, 255}
			}
			fx := float64(x)
			if float64(y) > hill(fx, 0.66, 0.05, 0.4) {
				c = color.RGBA{bottom.R / 2, bottom.G / 2, bottom.B / 2, 255}
			}
			if float64(y) > hill(fx, 0.78, 0.04, 2.1) {
				c = color.RGBA{bottom.R / 3, bottom.G / 3, bottom.B / 3, 255}
			}
			m.SetRGBA(x, y, c)
		}
	}
	return m
}

func lerp8(a, b uint8, k float64) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*k) }

// artSource plays promoArt as a video, a frame each 1/30 s.
type artSource struct {
	w, h        int
	top, bottom color.RGBA
	n           int
}

func (s *artSource) Next() (ui.VideoFrame, error) {
	s.n++
	return ui.VideoFrame{Image: promoArt(s.w, s.h, s.top, s.bottom, math.Mod(float64(s.n)/150, 1)),
		Duration: time.Second / 30}, nil
}
func (s *artSource) Rewind() error { s.n = 0; return nil }

func promoPlayer(t *testing.T, s *slot, w, h int, top, bottom color.RGBA) {
	vp, err := ui.NewVideoPlayer(&artSource{w: w, h: h, top: top, bottom: bottom})
	if err != nil {
		t.Fatal(err)
	}
	s.loading, s.vp = false, vp
}

// promoShoot saves the frame and, beside it, where each text and labelled
// element is (in DIPs), so the promo can cover names it must not show.
func promoShoot(t *testing.T, tt *ui.Tester, dir, name string) {
	t.Helper()
	shoot(t, tt, filepath.Join(dir, name+".png"))
	type box struct {
		Text       string
		X, Y, W, H float32
	}
	var boxes []box
	seen := map[string]bool{}
	for _, s := range tt.Texts() {
		if seen[s] {
			continue
		}
		seen[s] = true
		if r, ok := tt.Find(s); ok {
			boxes = append(boxes, box{s, r.X, r.Y, r.W, r.H})
		}
	}
	for _, n := range tt.AccessAll() {
		if n.Name != "" && n.Bounds.W > 0 {
			boxes = append(boxes, box{"@" + n.Name, n.Bounds.X, n.Bounds.Y, n.Bounds.W, n.Bounds.H})
		}
	}
	b, _ := json.MarshalIndent(boxes, "", " ")
	if err := os.WriteFile(filepath.Join(dir, name+".json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// promoCover draws "shape:#rrggbb" as a made-up scene in that colour, in
// place of fakeCover's stripes.
func promoCover(u string) ([]byte, error) {
	shape, hex, _ := strings.Cut(u, ":")
	w, h := 640, 360
	switch shape {
	case "tall":
		w, h = 360, 640
	case "poster":
		w, h = 360, 480
	}
	var r, g, b uint8
	fmt.Sscanf(strings.TrimPrefix(hex, "#"), "%02x%02x%02x", &r, &g, &b)
	top := color.RGBA{lerp8(r, 255, 0.35), lerp8(g, 255, 0.35), lerp8(b, 255, 0.35), 255}
	bottom := color.RGBA{lerp8(r, 20, 0.45), lerp8(g, 20, 0.45), lerp8(b, 30, 0.45), 255}
	var buf bytes.Buffer
	err := png.Encode(&buf, promoArt(w, h, top, bottom, float64(r%7)/7))
	return buf.Bytes(), err
}

// promoSettle draws frames over d of the Tester's time, for players and
// animations to catch up.
func promoSettle(tt *ui.Tester, d time.Duration) {
	for el := time.Duration(0); el < d; el += time.Second / 30 {
		tt.Advance(time.Second / 30)
		tt.Frame()
	}
}

func promoDouyin(t *testing.T, dir string) {
	p := &page{title: "推荐", done: true}
	vids := []dy.Video{
		{ID: "p1", Desc: "傍晚的山顶，等一场日落 #旅行 #风景", Author: "山野日记", W: 1080, H: 1920, Duration: 32 * time.Second, Likes: 12800, Comments: 864, Collects: 2310, Shares: 517},
		{ID: "p2", Desc: "海边的风，吹走一周的疲惫", Author: "海盐汽水", W: 1080, H: 1920, Duration: 21 * time.Second, Likes: 9420, Comments: 301, Collects: 1200, Shares: 210},
	}
	tops := []color.RGBA{{255, 154, 98, 255}, {88, 196, 220, 255}}
	bots := []color.RGBA{{140, 50, 110, 255}, {36, 60, 140, 255}}
	for i, v := range vids {
		s := &slot{v: v}
		promoPlayer(t, s, 540, 960, tops[i], bots[i])
		p.list = append(p.list, s)
	}
	p.list[0].danmaku = []dy.Danmaku{{At: 0, Text: "这光线绝了"}, {At: 300 * time.Millisecond, Text: "收藏了周末就去"}, {At: 700 * time.Millisecond, Text: "好治愈"}}
	a := withRoots(newPromoApp(t, p))
	a.setTheme("dark")
	tt := promoTester(a)
	tt.Frame()
	promoSettle(tt, 1500*time.Millisecond)
	promoShoot(t, tt, dir, "dy-feed")
	// the next video, as ↓ brings it
	tt.Key(0, ui.KeyDown)
	for i := 0; i < 12; i++ {
		promoSettle(tt, time.Second/30)
		promoShoot(t, tt, dir, fmt.Sprintf("dy-next-%02d", i))
	}
	promoSettle(tt, time.Second)
	promoShoot(t, tt, dir, "dy-feed-2")
	tt.Key(0, ui.KeyUp)
	promoSettle(tt, time.Second)
	// the brand menu that switches modes
	if err := tt.Click("切换模式"); err != nil {
		t.Fatal(err)
	}
	promoSettle(tt, 400*time.Millisecond)
	promoShoot(t, tt, dir, "menu")
	tt.Key(0, ui.KeyEscape)
	promoSettle(tt, 300*time.Millisecond)
	// light, for the theme switch
	a.setTheme("light")
	promoSettle(tt, 300*time.Millisecond)
	promoShoot(t, tt, dir, "dy-feed-light")
	a.setTheme("dark")
}

// newPromoApp is newHubApp with the given first page.
func newPromoApp(t *testing.T, first *page) *app {
	a := newHubApp(t)
	a.pages = []*page{first}
	return a
}

// promoImages points every image loader of a at fakeCover, posting to pics.
func promoImages(a *app, pics chan func()) {
	post := func(fn func()) { pics <- fn }
	a.img = newImages(promoCover, post)
	for _, src := range []hub.Source{hub.Hongguo, hub.Bili, hub.Netease} {
		if h := a.hubImages(src); h != nil {
			*h = *newImages(promoCover, post)
		}
	}
}

// promoWait runs what workers post and draws, over d.
func promoWait(a *app, tt *ui.Tester, pics chan func(), d time.Duration) {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		select {
		case fn := <-a.posted:
			fn()
		case fn := <-pics:
			fn()
		case <-time.After(30 * time.Millisecond):
		}
		tt.Advance(time.Second / 30)
		tt.Frame()
	}
}

var promoPalette = []string{"#e07a5f", "#3d5a80", "#81b29a", "#f2cc8f", "#9b5de5", "#f15bb5", "#00bbf9", "#00f5d4", "#ef476f", "#ffd166", "#06d6a0", "#118ab2"}

func promoModes(t *testing.T, dir string) {
	a := newHubApp(t)
	a.setTheme("dark")
	titles := []string{"重启人生从摆摊开始", "她在雨夜回到十八岁", "隐藏的冠军", "外卖员也有春天", "我的室友是只猫", "山海小饭馆", "穿越成了县令千金", "退休后我成了网红", "时光便利店", "星辰大海的约定", "老街侦探社", "一夜暴富之后"}
	cats := []string{"逆袭", "重生", "热血", "都市", "萌宠", "美食", "古装", "喜剧", "奇幻", "爱情", "悬疑", "喜剧"}
	var series []hg.Series
	for i, ti := range titles {
		series = append(series, hg.Series{ID: fmt.Sprint("hs", i), Title: ti, Category: cats[i], EpisodeCount: 40 + i*7%60,
			Score: fmt.Sprintf("%d万热度", 300+i*137%900), CoverURL: "poster:" + promoPalette[i%len(promoPalette)]})
	}
	a.newHGService = func(hg.Config) (hg.Service, error) {
		return &stubHGService{discoverFn: func(context.Context, string, string) (hg.Page[hg.Series], error) {
			return hg.Page[hg.Series]{Items: series}, nil
		}}, nil
	}
	btitles := []string{"一个人的山野露营：在星空下煮一碗面", "【延时摄影】城市的四季，十分钟看完一年", "用三个月做了一台木头小车", "猫咪第一次见到雪的反应", "零基础学吉他的第 100 天", "在海边小镇住了一周", "复刻妈妈的红烧肉，终于成功了", "骑行三千公里，从春天到秋天"}
	owners := []string{"山野日记", "时间切片", "木工阿明", "喵喵日常", "六弦笔记", "海盐汽水", "厨房小白", "车轮上的诗"}
	var bvids []bili.Video
	for i, ti := range btitles {
		bvids = append(bvids, bili.Video{AID: int64(100 + i), BVID: fmt.Sprint("BVpromo", i), Title: ti, Cover: "wide:" + promoPalette[(i+3)%len(promoPalette)],
			Duration: time.Duration(3+i*2) * time.Minute, Owner: bili.Author{MID: int64(i + 1), Name: owners[i]},
			Stat: bili.Stat{View: int64(12000 + i*53111), Danmaku: int64(300 + i*211)}})
	}
	a.newBiliService = func(bili.Config) bili.Service {
		return &stubBiliService{recommendFn: func(context.Context, int) ([]bili.Video, error) { return bvids, nil }}
	}
	songs := []netease.Song{
		{ID: 9001, Name: "晚风与街灯", Artists: []string{"示例乐队"}, Album: "城市夜行", Duration: 3*time.Minute + 52*time.Second, CoverURL: "poster:#7b2cbf"},
		{ID: 9002, Name: "海边的星期天", Artists: []string{"示例乐队"}, Album: "城市夜行", Duration: 4*time.Minute + 5*time.Second, CoverURL: "poster:#3a86ff"},
	}
	pl := netease.Playlist{ID: 7001, Name: "下班路上听的歌", Creator: "Jvideo", PlayCount: 88000, TrackCount: 2, Tracks: songs, CoverURL: "poster:#ff006e"}
	ne := &stubNeteaseService{
		playlists: []netease.Playlist{pl}, newSongs: songs, mine: []netease.Playlist{pl}, daily: songs,
		detail:   map[int64]netease.Playlist{7001: pl},
		songURLs: map[int64]netease.SongURL{9001: {ID: 9001, URL: "https://cdn.example/9001.mp3", Bitrate: 999000, Type: "flac", Duration: songs[0].Duration}},
		lyrics: map[int64][]netease.LyricLine{9001: {
			{Time: 0, Text: "晚风把街灯一盏盏点亮", Trans: "The evening wind lights up the street"},
			{Time: 4 * time.Second, Text: "我在窗边等一首歌", Trans: "By the window, waiting for a song"},
			{Time: 8 * time.Second, Text: "把今天的疲惫都放下", Trans: "Let go of all of today's weight"},
			{Time: 12 * time.Second, Text: "让旋律替我说完", Trans: "Let the melody say the rest"},
			{Time: 16 * time.Second, Text: "明天还会有好天气", Trans: "Tomorrow will be bright again"},
			{Time: 20 * time.Second, Text: "我们慢慢走回家", Trans: "We slowly walk back home"},
		}},
		likes: map[int64]bool{},
	}
	a.newNeteaseService = func(netease.Config) netease.Service { return ne }
	var audio *fakeNeteaseAudio
	a.openNeteaseTrack = func(context.Context, string, media.StreamOptions) (neteaseAudioPlayer, error) {
		audio = &fakeNeteaseAudio{dur: songs[0].Duration}
		return audio, nil
	}
	pics := make(chan func(), 256)
	tt := promoTester(a)
	tt.Frame()

	a.switchMode(modeHongguo)
	a.hgSelectRoot(hgRootDiscover)
	promoWait(a, tt, pics, 300*time.Millisecond)
	promoImages(a, pics)
	promoWait(a, tt, pics, 1500*time.Millisecond)
	promoShoot(t, tt, dir, "hg-discover")
	a.setTheme("light")
	promoWait(a, tt, pics, 400*time.Millisecond)
	promoShoot(t, tt, dir, "hg-discover-light")
	a.setTheme("dark")
	promoWait(a, tt, pics, 200*time.Millisecond)

	a.switchMode(modeBili)
	promoWait(a, tt, pics, 300*time.Millisecond)
	promoImages(a, pics)
	promoWait(a, tt, pics, 1500*time.Millisecond)
	promoShoot(t, tt, dir, "bili-home")

	a.switchMode(modeNetease)
	promoWait(a, tt, pics, 300*time.Millisecond)
	promoImages(a, pics)
	promoWait(a, tt, pics, 1200*time.Millisecond)
	promoShoot(t, tt, dir, "ne-discover")
	a.neteasePlayQueue(songs, 0)
	promoWait(a, tt, pics, 800*time.Millisecond)
	a.netease.lyricsOpen = true
	for i, at := range []time.Duration{0, 4, 8, 12} {
		if audio != nil {
			audio.Seek(at*time.Second + 500*time.Millisecond)
		}
		promoWait(a, tt, pics, 700*time.Millisecond)
		promoShoot(t, tt, dir, fmt.Sprintf("ne-lyrics-%d", i))
	}
}

func promoHub(t *testing.T, dir string) {
	a := newHubApp(t)
	a.setTheme("dark")
	pics := make(chan func(), 256)
	tt := promoTester(a)
	tt.Frame()
	promoImages(a, pics)
	tt.ClickAt(600, 28)
	tt.Frame()
	for i, ch := range []string{"日", "落"} {
		tt.Type(ch)
		promoWait(a, tt, pics, 200*time.Millisecond)
		promoShoot(t, tt, dir, fmt.Sprintf("search-type-%d", i))
	}
	a.hubUI.open, a.hubUI.mode, a.hubUI.query = true, hubPanelSearch, "日落"
	a.hubUI.sections = []hub.Section{
		{Source: hub.Douyin, Items: []hub.Item{
			{Source: hub.Douyin, ID: "s1", Title: "山顶看日落，云海翻涌", Author: "山野日记", Cover: "tall:#e07a5f", Duration: 32 * time.Second},
			{Source: hub.Douyin, ID: "s2", Title: "海边日落延时，三分钟看完", Author: "海盐汽水", Cover: "tall:#f2cc8f", Duration: 18 * time.Second},
		}},
		{Source: hub.Hongguo, Items: []hub.Item{
			{Source: hub.Hongguo, ID: "s3", Title: "日落之前回到你身边", Author: "全 60 集", Cover: "poster:#9b5de5"},
		}},
		{Source: hub.Bili, Items: []hub.Item{
			{Source: hub.Bili, ID: "BVs4", Title: "【4K】追了一整年的日落，剪成三分钟", Author: "时间切片", Cover: "wide:#3d5a80", Duration: 3 * time.Minute},
		}},
		{Source: hub.Netease, Items: []hub.Item{
			{Source: hub.Netease, ID: "n5", Title: "日落大道", Author: "示例乐队", Cover: "poster:#ff006e", Duration: 4 * time.Minute},
		}},
	}
	a.hubUI.itemsRev++
	promoWait(a, tt, pics, 1200*time.Millisecond)
	promoShoot(t, tt, dir, "search-all")

	a.hubUI.open = false
	now := time.Now()
	for i, it := range []hub.Item{
		{Source: hub.Douyin, ID: "d1", Title: "傍晚的山顶，等一场日落", Author: "山野日记", Cover: "tall:#e07a5f", Duration: 32 * time.Second, Progress: 20 * time.Second},
		{Source: hub.Hongguo, ID: "h1", Title: "重启人生从摆摊开始", Cover: "poster:#9b5de5", Episode: 12, Duration: 2 * time.Minute, Progress: time.Minute},
		{Source: hub.Bili, ID: "BV1", Title: "一个人的山野露营：在星空下煮一碗面", Author: "山野日记", Cover: "wide:#3d5a80", Duration: 12 * time.Minute, Progress: 3 * time.Minute},
		{Source: hub.Netease, ID: "n1", Title: "晚风与街灯", Author: "示例乐队", Cover: "poster:#7b2cbf", Duration: 4 * time.Minute},
	} {
		it.WatchedAt = now.Add(-time.Duration(i*17+2) * time.Minute)
		a.hub.Record(it)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if err := tt.Click("历史"); err != nil {
		t.Errorf("history: %v (texts %q)", err, tt.Texts())
	}
	promoWait(a, tt, pics, 1200*time.Millisecond)
	promoShoot(t, tt, dir, "history")
}

func promoSettings(t *testing.T, dir string) {
	p := &page{title: "推荐", done: true}
	s := &slot{v: dy.Video{ID: "p1", Desc: "傍晚的山顶，等一场日落", Author: "山野日记", W: 1080, H: 1920}}
	promoPlayer(t, s, 540, 960, color.RGBA{255, 154, 98, 255}, color.RGBA{140, 50, 110, 255})
	p.list = append(p.list, s)
	a := withRoots(newPromoApp(t, p))
	a.setTheme("dark")
	tt := promoTester(a)
	tt.Frame()
	for _, sp := range []struct {
		page   settingsPage
		name   string
		scroll int
	}{
		{settingsWatch, "set-play", 0},
		{settingsWatch, "set-danmaku", 10},
		{settingsChannels, "set-modules", 0},
		{settingsKeys, "set-keys", 0},
		{settingsGeneral, "set-update", 0},
	} {
		a.openSettings(sp.page)
		promoSettle(tt, 500*time.Millisecond)
		if sp.scroll > 0 {
			for k := 0; k < sp.scroll; k++ {
				tt.Wheel(760, 500, 0, -200)
				promoSettle(tt, 100*time.Millisecond)
			}
			promoSettle(tt, 400*time.Millisecond)
		}
		promoShoot(t, tt, dir, sp.name)
		if sp.name == "set-play" {
			for k := 0; k < 6; k++ {
				tt.Wheel(760, 500, 0, -200)
				promoSettle(tt, 100*time.Millisecond)
			}
			promoSettle(tt, 400*time.Millisecond)
			promoShoot(t, tt, dir, "set-play-2")
		}
	}
}
