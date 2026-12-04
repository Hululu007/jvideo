package dy

import (
	"reflect"
	"testing"
	"time"
)

// A conversation as the inbox sends it decodes to its peer and its
// messages: whose, Douyin's tips with their templates filled, text, and
// something else as a placeholder; the user's own sec_uid tells theirs.
func TestChatDecode(t *testing.T) {
	person := func(uid uint64, sec string) []byte { return pb(nil).uint(1, uid).str(5, sec) }
	info := pb(nil).str(1, "0:1:1:2").bytes(6, pb(nil).bytes(1, person(1, "me")).bytes(1, person(2, "them")))
	msg := func(kind, from uint64, content string, ms uint64) []byte {
		return pb(nil).uint(6, kind).uint(7, from).str(8, content).uint(10, ms)
	}
	conv := pb(nil).bytes(1, info).
		bytes(2, msg(1, 1, `{"tips":"请遵守{{0}}","template":[{"key":"0","name":"《公约》"}]}`, 1000)).
		bytes(2, msg(7, 2, `{"text":"你好"}`, 2000)).
		bytes(2, msg(7, 1, `{"text":"在的"}`, 3000)).
		bytes(2, msg(70, 2, `{"actions":{}}`, 4000)).
		bytes(2, msg(8, 2, `{"aweType":800,"itemId":"7097473243912621351","content_title":"猫 ","cover_url":{"url_list":["https://p/c.jpg"]}}`, 5000)).
		bytes(2, msg(8, 1, `{"aweType":800,"itemId":"7097473243912621352","content_title":""}`, 6000)).
		bytes(2, msg(105, 1, `{"aweType":10500,"itemId":"7097473243912621353","comment":"说得好","comment_user_name":"某人"}`, 7000)).
		bytes(2, msg(77, 2, `{"aweType":0,"itemId":"7097473243912621354","content_title":"文案"}`, 8000))
	ch, err := chat(conv, "me")
	if err != nil {
		t.Fatal(err)
	}
	want := []Message{
		{Mine: true, Tip: true, Text: "请遵守《公约》", Time: time.UnixMilli(1000)},
		{Text: "你好", Time: time.UnixMilli(2000)},
		{Mine: true, Text: "在的", Time: time.UnixMilli(3000)},
		{Text: "[分享或卡片，请在抖音里查看]", Time: time.UnixMilli(4000)},
		{Text: "[视频] 猫", Share: Share{ID: "7097473243912621351", Title: "猫", Cover: "https://p/c.jpg"}, Time: time.UnixMilli(5000)},
		{Mine: true, Text: "[视频]", Share: Share{ID: "7097473243912621352"}, Time: time.UnixMilli(6000)},
		{Mine: true, Text: "[评论] 说得好", Share: Share{ID: "7097473243912621353", Comment: "说得好", Commenter: "某人"}, Time: time.UnixMilli(7000)},
		{Text: "[图文] 文案", Share: Share{ID: "7097473243912621354", Album: true, Title: "文案"}, Time: time.UnixMilli(8000)},
	}
	if ch.ID != "0:1:1:2" || ch.Peer.ID != "them" || len(ch.Msgs) != len(want) {
		t.Fatalf("got %+v", ch)
	}
	for i, m := range ch.Msgs {
		if m != want[i] {
			t.Errorf("message %d: %+v, want %+v", i, m, want[i])
		}
	}
	// A chat with oneself, which a video shared to oneself makes, has the
	// user as its peer.
	self := pb(nil).bytes(1, pb(nil).str(1, "0:1:1:1").bytes(6, pb(nil).bytes(1, person(1, "me")).bytes(1, person(1, "me"))))
	if ch, err := chat(self, "me"); err != nil || ch.Peer.ID != "me" {
		t.Errorf("self chat: peer %q (%v)", ch.Peer.ID, err)
	}
	if _, err := fields([]byte{0x0a, 0x05, 'a'}); err == nil {
		t.Error("a field longer than its message decoded")
	}
}

func TestChatStickerDecode(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
		label   string
		sticker Sticker
	}{
		{"互动表情", `{"aweType":507,"display_name":"晚上好","width":200,"height":200,"url":{"uri":"https://cdn.example/still.png","url_list":["https://cdn.example/motion.webp"]}}`, "[表情] 晚上好", Sticker{URLs: []string{"https://cdn.example/still.png", "https://cdn.example/motion.webp"}, Width: 200, Height: 200}},
		{"骰子", `{"aweType":507,"display_name":"摇骰子","url":{"url_list":["https://cdn.example/result.png"]},"animate_url":{"static_url":{"url_list":["https://cdn.example/roll.webp"]}}}`, "[表情] 摇骰子", Sticker{URLs: []string{"https://cdn.example/result.png", "https://cdn.example/roll.webp"}}},
		{"收藏表情", `{"aweType":501,"url":{"uri":"joker/object-id","url_list":["https://cdn.example/sticker.gif"],"width":240,"height":160}}`, "[表情]", Sticker{URLs: []string{"https://cdn.example/sticker.gif"}, Width: 240, Height: 160}},
		{"失效表情", `{"aweType":507,"display_name":"比心","url":{"url_list":["file:///var/sticker.png"]}}`, "[表情] 比心", Sticker{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ch, err := chat(pb(nil).bytes(2, pb(nil).uint(6, 5).str(8, tc.content)), "me")
			if err != nil || len(ch.Msgs) != 1 {
				t.Fatalf("chat: %+v, %v", ch, err)
			}
			m := ch.Msgs[0]
			if m.Share.ID != "" || m.Text != tc.label || !reflect.DeepEqual(m.Sticker, &tc.sticker) {
				t.Fatalf("message = %+v, sticker = %+v", m, m.Sticker)
			}
		})
	}
}

// A definition is the smallest H.264 mp4 of it, which has the sound: never
// the dash gear beside it, the picture alone, however small.
func TestPlayURLQualities(t *testing.T) {
	type gear = struct {
		Name   string `json:"gear_name"`
		H265   int    `json:"is_h265"`
		Format string
		Addr   addr `json:"play_addr"`
	}
	g := func(name, format string, w, h int, size int64) gear {
		return gear{Name: name, Format: format, Addr: addr{URLs: []string{"https://x/aweme/v1/play/?" + name + format}, W: w, H: h, Size: size}}
	}
	u, _, qs := playURL(addr{}, []gear{
		g("normal_720_0", "mp4", 1280, 720, 40),
		g("low_720_0", "dash", 1280, 720, 39),
		g("lower_540_0", "mp4", 1024, 576, 31),
		g("low_540_0", "dash", 1024, 576, 30),
		g("adapt_low_540_0", "mp4", 1024, 576, 25),
		func() gear { x := g("1080_1_1", "mp4", 1920, 1080, 20); x.H265 = 1; return x }(),
	}, true)
	if u != "https://x/aweme/v1/play/?lower_540_0mp4" {
		t.Fatalf("智能 picked %s", u)
	}
	if len(qs) != 2 || qs[0].Name != "720P" || qs[0].Size != 40 || qs[1].Name != "540P" || qs[1].Size != 31 {
		t.Fatalf("qualities %+v", qs)
	}
}

func TestPlayURLSupports4KAnd2K(t *testing.T) {
	type gear = struct {
		Name   string `json:"gear_name"`
		H265   int    `json:"is_h265"`
		Format string
		Addr   addr `json:"play_addr"`
	}
	g := func(name, format string, h265, w, h int, size int64) gear {
		return gear{Name: name, Format: format, H265: h265, Addr: addr{URLs: []string{"https://x/aweme/v1/play/?" + name + "_" + format}, W: w, H: h, Size: size}}
	}
	gears := []gear{
		g("ame_bvc1_adapt_lower_4_1", "mp4", 1, 4096, 2048, 624),
		g("ame_bvc1_adapt_lowest_4_1", "mp4", 1, 4096, 2048, 418),
		g("ame_bvc1_adapt_lowest_4_1", "dash", 1, 4096, 2048, 391),
		g("adapt_lowest_1440_1", "mp4", 1, 2880, 1440, 266),
		g("normal_1080_0", "mp4", 0, 2160, 1080, 221),
		g("normal_720_0", "mp4", 0, 1440, 720, 175),
		g("lower_540_0", "mp4", 0, 1152, 576, 116),
	}
	type quality struct {
		name string
		size int64
	}
	for _, tc := range []struct {
		hevc bool
		want []quality
	}{
		{true, []quality{{"4K", 418}, {"2K", 266}, {"1080P", 221}, {"720P", 175}, {"540P", 116}}},
		// No HEVC decoder (Windows without the extension): 4K and 2K exist
		// only as HEVC, so they are not offered at all (#127).
		{false, []quality{{"1080P", 221}, {"720P", 175}, {"540P", 116}}},
	} {
		u, _, qs := playURL(addr{}, gears, tc.hevc)
		if u != "https://x/aweme/v1/play/?lower_540_0_mp4" {
			t.Fatalf("hevc=%v: 智能 picked %s", tc.hevc, u)
		}
		if len(qs) != len(tc.want) {
			t.Fatalf("hevc=%v: qualities %+v", tc.hevc, qs)
		}
		for i, w := range tc.want {
			if qs[i].Name != w.name || qs[i].Size != w.size {
				t.Fatalf("hevc=%v: quality[%d] = %+v, want %+v", tc.hevc, i, qs[i], w)
			}
		}
	}
}
