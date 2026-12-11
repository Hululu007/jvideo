package app

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"douyin/internal/fq"
	"douyin/internal/fq/tts"
	"douyin/internal/media"
)

type stubNativeAudioPlayer struct {
	mu      sync.Mutex
	url     string
	opts    media.StreamOptions
	playing bool
	closed  bool
	loop    bool
	muted   bool
	volume  float64
	speed   float64
	pos     time.Duration
	dur     time.Duration
	ended   bool
	err     error
	onEnd   func()
}

func (p *stubNativeAudioPlayer) Play() {
	p.mu.Lock()
	p.playing = true
	p.ended = false
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) Pause() {
	p.mu.Lock()
	p.playing = false
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) Playing() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.playing && !p.closed
}

func (p *stubNativeAudioPlayer) Seek(at time.Duration) {
	p.mu.Lock()
	if at < 0 {
		at = 0
	}
	if p.dur > 0 && at > p.dur {
		at = p.dur
	}
	p.pos = at
	p.ended = false
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) SetLoop(loop bool) {
	p.mu.Lock()
	p.loop = loop
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) OnEnd(fn func()) {
	p.mu.Lock()
	p.onEnd = fn
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) Ended() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ended
}

func (p *stubNativeAudioPlayer) SetMuted(m bool) {
	p.mu.Lock()
	p.muted = m
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) SetVolume(v float64) {
	p.mu.Lock()
	p.volume = v
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) SetLoudnessNorm(bool) {}

func (p *stubNativeAudioPlayer) SetSpeed(s float64) {
	p.mu.Lock()
	p.speed = s
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pos
}

func (p *stubNativeAudioPlayer) Duration() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.dur
}

func (p *stubNativeAudioPlayer) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

func (p *stubNativeAudioPlayer) Close() {
	p.mu.Lock()
	p.playing = false
	p.closed = true
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) setPos(pos time.Duration) {
	p.mu.Lock()
	p.pos = pos
	p.mu.Unlock()
}

func (p *stubNativeAudioPlayer) triggerEnd() {
	p.mu.Lock()
	p.playing = false
	p.ended = true
	fn := p.onEnd
	p.mu.Unlock()
	if fn != nil {
		go fn()
	}
}

func TestFQTTSDefaultsToNativeMultiRoleAndSettingsRoundTrip(t *testing.T) {
	var a app
	if got := a.fqTTSProviderValue(); got != fqTTSProviderFanqie {
		t.Fatalf("default provider = %q, want %q", got, fqTTSProviderFanqie)
	}
	if got := a.fqTTSNativeToneValue(); got != fq.DefaultNativeToneID {
		t.Fatalf("default native tone = %q, want %q", got, fq.DefaultNativeToneID)
	}
	tone := a.fqTTSCurrentNativeTone()
	if !tone.MultiRole || tone.DisplayName() != "多角色 · 升级版" {
		t.Fatalf("unexpected default tone metadata: %+v", tone)
	}
	// Untouched default settings omit FQTTS completely in settings.json.
	if exp := a.exportFQTTSSettings(); exp != nil {
		t.Fatalf("expected nil exportFQTTSSettings for defaults, got %+v", exp)
	}

	// Custom Fanqie tone round-trips cleanly.
	a.fqTTS.fanqieTone = "1"
	exp := a.exportFQTTSSettings()
	if exp == nil || exp.Provider != "" || exp.FanqieTone != "1" {
		t.Fatalf("unexpected export for custom tone: %+v", exp)
	}
	var b app
	b.applyFQTTSSettings(exp)
	if b.fqTTSProviderValue() != fqTTSProviderFanqie || b.fqTTSNativeToneValue() != "1" {
		t.Fatalf("round-trip mismatch: provider=%q tone=%q", b.fqTTSProviderValue(), b.fqTTSNativeToneValue())
	}
	if !eqFQTTSSettings(exp, b.exportFQTTSSettings()) {
		t.Fatal("eqFQTTSSettings reported difference after round-trip")
	}
}

func TestFQTTSNativePlaybackToneSwitchTimelineAndAutoAdvance(t *testing.T) {
	const (
		bookID     = "7400000000000000001"
		ch1ID      = "7400000000000000101"
		ch2ID      = "7400000000000000102"
		testSpadeA = "nbwTwF23F/5phBHDb4Qjz3KBC/lBtzrJcLI4y2qGEc9dhRWhoQ=="
		wantKeyHex = "0f7a32fda0f04388ba27cf1d0a95b024"
	)
	ch1Paras := []string{
		"第一段：暴雨倾盆而下，整座古老钟楼在雷鸣中微微震颤。",
		"第二段：「你终于来了。」阴影里的男人缓缓抬起头，声音低沉沙哑。",
		"第三段：少女握紧手中的铜钥匙，目光穿过摇曳的烛火望向高塔深处。",
		"第四段：钟声敲响第十二下，尘封百年的铁门悄然滑开一道缝隙。",
	}
	ch2Paras := []string{
		"第二章第一段：走廊尽头铺满星辉，夜风吹散了最后一丝迷雾。",
		"第二章第二段：新的旅程由此展开。",
	}

	var (
		reqMu     sync.Mutex
		reqTones  []string
		reqItems  []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/reader/" + ch1ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch1ID, "终焉之钟", "墨客", "第一章 钟楼", "", ch2ID, ch1Paras, nil))
		case "/reader/" + ch2ID:
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch2ID, "终焉之钟", "墨客", "第二章 星辉", ch1ID, "", ch2Paras, nil))
		case "/service/2/device_register/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"device_id_str":"22334455","install_id_str":"66778899"}`))
		case "/reading/bookapi/audio/toneinfo/":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"code": 0,
				"data": {
					"tts_tones": [
						{"id": 80, "title": "升级版", "is_multi_tone": true, "description": "自然流畅", "badge": "多角色"},
						{"id": 51, "title": "经典版", "is_multi_tone": true, "description": "很多人听", "badge": "多角色"},
						{"id": 1,  "title": "甜美少女音", "is_multi_tone": false, "description": "感染力", "badge": ""}
					]
				}
			}`))
		case "/reading/reader/audio/playinfo/":
			tone := r.URL.Query().Get("tone_id")
			item := r.URL.Query().Get("item_ids")
			reqMu.Lock()
			reqTones = append(reqTones, tone)
			reqItems = append(reqItems, item)
			reqMu.Unlock()

			vm, _ := json.Marshal(map[string]any{
				"status":         10,
				"media_type":     "audio",
				"video_duration": 100.0,
			})
			resp, _ := json.Marshal(map[string]any{
				"code": 0,
				"data": []map[string]any{
					{
						"item_id":        item,
						"main_url":       fmt.Sprintf("https://cdn.example.com/%s_%s.m4a", item, tone),
						"is_encrypt":     true,
						"encryption_key": testSpadeA,
						"quality":        128,
						"video_model":    string(vm),
					},
				},
			})
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(resp)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	defer a.fqTTSStop()

	var (
		plMu    sync.Mutex
		players []*stubNativeAudioPlayer
	)
	a.fqTTS.openNativeAudio = func(_ context.Context, rawURL string, opts media.StreamOptions) (fqNativeAudioPlayer, error) {
		p := &stubNativeAudioPlayer{
			url: rawURL,
			opts: opts,
			dur: 100 * time.Second,
		}
		plMu.Lock()
		players = append(players, p)
		plMu.Unlock()
		return p, nil
	}

	tt.SetSize(1080, 720)
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "ch1 load")
	tt.Frame()

	// Click 听书 -> must default to Fanqie native tone 80 ("多角色 · 升级版").
	if err := tt.Click("听书"); err != nil {
		t.Fatalf("click 听书: %v", err)
	}
	waitFQ(t, a, tt, func() bool {
		return a.fq.tts.state.Playing && a.fq.tts.state.ItemID == ch1ID
	}, "native tts playing")
	tt.Frame()

	if !tt.HasText("多角色 · 升级版") {
		t.Fatalf("expected floating bar voice pill '多角色 · 升级版'; texts=%q", tt.Texts())
	}
	plMu.Lock()
	p0 := players[len(players)-1]
	plMu.Unlock()
	if gotHex := hex.EncodeToString(p0.opts.DecryptKey); gotHex != wantKeyHex {
		t.Fatalf("player DecryptKey = %q, want %q", gotHex, wantKeyHex)
	}

	// Simulate playback advancing near the end of chapter 1 -> paragraph highlight advances automatically.
	p0.setPos(88 * time.Second)
	waitFQ(t, a, tt, func() bool {
		return a.fq.tts.state.ParaIdx == 3
	}, "paragraph timeline auto-advance to para 4")
	tt.Frame()
	if !tt.HasText("第 4 / 4 段") {
		t.Fatalf("expected '第 4 / 4 段' after timeline advance; texts=%q", tt.Texts())
	}

	// Open floating voice popover and switch to "甜美少女音（感染力）" (tone_id=1) while at paragraph 4!
	if err := tt.Click("切换听书音色"); err != nil {
		t.Fatalf("click 切换听书音色: %v", err)
	}
	tt.Frame()
	if !tt.HasText("番茄官方音色") || !tt.HasText("甜美少女音") {
		t.Fatalf("expected voice popover open; texts=%q", tt.Texts())
	}
	if shotPath := os.Getenv("FQ_NATIVE_TTS_SHOT_PATH"); shotPath != "" {
		tt.Frame()
		f, err := os.Create(shotPath)
		if err != nil {
			t.Fatalf("create screenshot: %v", err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatalf("encode screenshot: %v", err)
		}
		_ = f.Close()
	}
	if err := tt.Click("甜美少女音（感染力）"); err != nil {
		t.Fatalf("click 甜美少女音（感染力）: %v", err)
	}
	waitFQ(t, a, tt, func() bool {
		plMu.Lock()
		n := len(players)
		plMu.Unlock()
		return n >= 2 && a.fq.tts.state.Playing && a.fqTTSNativeToneValue() == "1"
	}, "switch to tone 1 playing")
	tt.Frame()

	if a.fqTTS.toneMenuOpen {
		t.Fatal("expected voice popover closed after picking a voice")
	}
	if !tt.HasText("甜美少女音") {
		t.Fatalf("expected floating bar pill updated to '甜美少女音'; texts=%q", tt.Texts())
	}
	plMu.Lock()
	p1 := players[len(players)-1]
	plMu.Unlock()
	// Switching voice mid-chapter must seek to paragraph 4 rather than resetting to 0s!
	if p1.Position() <= 50*time.Second || a.fq.tts.state.ParaIdx != 3 {
		t.Fatalf("expected tone switch to preserve paragraph 4 seek offset, got pos=%v paraIdx=%d", p1.Position(), a.fq.tts.state.ParaIdx)
	}

	// Finish chapter 1 -> auto-advances to chapter 2 paragraph 0 with tone_id=1!
	p1.triggerEnd()
	waitFQ(t, a, tt, func() bool {
		return a.fq.reader.itemID == ch2ID && a.fq.tts.state.Playing && a.fq.tts.state.ItemID == ch2ID && a.fq.tts.state.ParaIdx == 0
	}, "auto-advance to ch2 with native voice")

	reqMu.Lock()
	gotTones := append([]string(nil), reqTones...)
	gotItems := append([]string(nil), reqItems...)
	reqMu.Unlock()
	if len(gotTones) < 3 || gotTones[0] != "80" || gotTones[1] != "1" || gotTones[2] != "1" || gotItems[2] != ch2ID {
		t.Fatalf("unexpected playinfo sequence: tones=%v items=%v", gotTones, gotItems)
	}
}

func TestFQTTSNativeFallbackToOfflineSystemAndEnglishUI(t *testing.T) {
	const (
		bookID = "7400000000000000009"
		ch1ID  = "7400000000000000901"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/reader/"+ch1ID {
			fmt.Fprint(w, fqReaderHTMLChapter(bookID, ch1ID, "Dawn", "Author", "Chapter 1", "", "", []string{
				"First English paragraph.",
				"Second English paragraph.",
			}, nil))
			return
		}
		// Return 503 for device_register / playinfo to simulate offline/unavailable official audio.
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	a, tt := newFQTestApp(t, srv)
	defer a.fqTTSStop()
	sys := &stubTTSProvider{id: tts.ProviderSystem}
	installStubTTS(a, sys, nil)
	// Explicitly select Fanqie official provider so native -> system fallback is exercised.
	a.fqTTS.provider = fqTTSProviderFanqie
	a.fqTTS.openNativeAudio = func(context.Context, string, media.StreamOptions) (fqNativeAudioPlayer, error) {
		return nil, errors.New("unreachable")
	}

	setUILang(langEnglish)
	defer setUILang("")

	tt.SetSize(1080, 720)
	a.switchMode(modeFanqie)
	a.fqOpenChapter(fq.BuiltinSourceID, bookID, ch1ID, 1)
	waitFQ(t, a, tt, func() bool { return a.fq.reader.chapter != nil }, "ch load")
	tt.Frame()

	if err := tt.Click("Listen"); err != nil {
		t.Fatalf("click Listen: %v", err)
	}
	waitFQ(t, a, tt, func() bool {
		return a.fq.tts.state.Playing && a.fq.tts.state.UsingFallback
	}, "fallback to system TTS")
	tt.Frame()

	if !tt.HasText("System fallback") || !tt.HasText("Multi-role · Enhanced") {
		t.Fatalf("missing English fallback or voice pill; texts=%q", tt.Texts())
	}

	// Open the voice popover in English UI and verify zero leftover Chinese characters!
	if err := tt.Click("Switch voice"); err != nil {
		t.Fatalf("click Switch voice: %v", err)
	}
	tt.Frame()
	if !tt.HasText("Fanqie official voice") || !tt.HasText("Sweet Girl") {
		t.Fatalf("missing English voice menu entries; texts=%q", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if hasHan(txt) {
			t.Errorf("leftover Chinese text rendered under English UI: %q", txt)
		}
	}
}
