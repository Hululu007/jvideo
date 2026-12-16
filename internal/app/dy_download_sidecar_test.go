package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/dy"
	"douyin/internal/hg"
	"douyin/internal/media"
)

// #473: sidecars sit beside the video under its basename, in formats media
// libraries and danmaku tools read: standard Bilibili XML and SubRip.
func TestDownloadSidecarFormats(t *testing.T) {
	t.Parallel()
	if got := videoSidecarBase(filepath.Join("a", "第1集.mp4")); got != filepath.Join("a", "第1集") {
		t.Fatalf("videoSidecarBase = %q", got)
	}
	if got := sanitizeLangCode(" zh CN/ai "); got != "zh-CN-ai" {
		t.Fatalf("sanitizeLangCode = %q", got)
	}
	if got := sanitizeLangCode("..//"); got != "sub" {
		t.Fatalf("sanitizeLangCode fallback = %q", got)
	}

	xml := string(formatDanmakuXML(42, []danmakuXMLEntry{
		{At: 3 * time.Second, Text: "后<一>条"},
		{At: 1500 * time.Millisecond, Text: "先\x01一条", Mode: 5, Color: 0xFF0000, ID: "9"},
		{At: time.Second, Text: "   "},
	}))
	for _, want := range []string{
		"<chatid>42</chatid>",
		`<d p="1.500,5,25,16711680,0,0,0,9">先一条</d>`,
		`<d p="3.000,1,25,16777215,0,0,0,2">后&lt;一&gt;条</d>`,
	} {
		if !strings.Contains(xml, want) {
			t.Fatalf("danmaku xml missing %q in:\n%s", want, xml)
		}
	}
	if strings.Index(xml, "先一条") > strings.Index(xml, "后&lt;一&gt;条") {
		t.Fatalf("danmaku xml not sorted by time:\n%s", xml)
	}
	if formatDanmakuXML(0, []danmakuXMLEntry{{Text: " "}}) != nil {
		t.Fatal("empty danmaku should write no file")
	}

	cues := parseWebVTTToSRT([]byte("\uFEFFWEBVTT\n\n00:00:01.500 --> 00:00:03.250 align:start\n第一句\n第二行\n\n01:02.000 --> 01:03.000\n后一句\n"))
	srt := string(formatSRT(cues))
	want := "1\n00:00:01,500 --> 00:00:03,250\n第一句\n第二行\n\n2\n00:01:02,000 --> 00:01:03,000\n后一句\n\n"
	if srt != want {
		t.Fatalf("srt = %q, want %q", srt, want)
	}
}

func TestWriteSidecarAtomicLeavesNoPart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dst := filepath.Join(dir, "sub", "v.zh.srt")
	if err := writeSidecarAtomic(dst, []byte("x")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(dst); err != nil || string(b) != "x" {
		t.Fatalf("read back %q, %v", b, err)
	}
	if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
		t.Fatalf(".part left behind: %v", err)
	}
	// A directory in the way fails the rename and must not leave a .part.
	blocked := filepath.Join(dir, "blocked")
	if err := os.MkdirAll(filepath.Join(blocked, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeSidecarAtomic(blocked, []byte("y")); err == nil {
		t.Fatal("writing over a non-empty directory should fail")
	}
	if _, err := os.Stat(blocked + ".part"); !os.IsNotExist(err) {
		t.Fatalf("failed rename left .part behind: %v", err)
	}
}

func TestFormatDanmakuASSTimestampsColorsEscapingAndOrientation(t *testing.T) {
	// Timestamp formatting including centisecond rounding and >= 1 hour.
	tsCases := []struct {
		in   time.Duration
		want string
	}{
		{-500 * time.Millisecond, "0:00:00.00"},
		{0, "0:00:00.00"},
		{1550 * time.Millisecond, "0:00:01.55"},
		{1996 * time.Millisecond, "0:00:02.00"},
		{time.Hour + 2*time.Minute + 3*time.Second + 40*time.Millisecond, "1:02:03.04"},
	}
	for _, tc := range tsCases {
		if got := formatASSTimestamp(tc.in); got != tc.want {
			t.Errorf("formatASSTimestamp(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// RGB -> ASS BGR conversion; white omits color override.
	colorCases := []struct {
		rgb  uint32
		want string
	}{
		{0, ""},
		{0xFFFFFF, ""},
		{0xFF6699, "&H9966FF&"},
		{0xFF0000, "&H0000FF&"},
		{0x00FF00, "&H00FF00&"},
		{0x0000FF, "&HFF0000&"},
	}
	for _, tc := range colorCases {
		if got := formatASSColor(tc.rgb); got != tc.want {
			t.Errorf("formatASSColor(0x%06X) = %q, want %q", tc.rgb, got, tc.want)
		}
	}

	entries := []danmakuXMLEntry{
		{At: 2 * time.Second, Mode: 1, Color: 0xFFFFFF, Text: "白色弹幕"},
		{At: 3 * time.Second, Mode: 1, Color: 0xFF6699, Text: "彩色{tag}\\N第一行\r\n第二行\x00\x07"},
		{At: 4 * time.Second, Mode: 1, Color: 0xFFFFFF, Text: "   \x01\t  "}, // empty after sanitize
	}

	// Landscape default: 1920x1080.
	land := string(formatDanmakuASS(entries))
	for _, want := range []string{
		"[Script Info]",
		"ScriptType: v4.00+",
		"PlayResX: 1920",
		"PlayResY: 1080",
		"[V4+ Styles]",
		"&H33FFFFFF",
		"[Events]",
		"Dialogue: 0,0:00:02.00,0:00:11.00,Default,,0,0,0,,{\\move(1920,",
		"}白色弹幕\n",
		"\\c&H9966FF&}彩色｛tag｝＼N第一行\\N第二行\n",
	} {
		if !strings.Contains(land, want) {
			t.Fatalf("landscape ASS missing %q:\n%s", want, land)
		}
	}
	// White entry must stay compact (no \c override).
	for _, line := range strings.Split(land, "\n") {
		if strings.HasSuffix(line, "}白色弹幕") && strings.Contains(line, `\c&H`) {
			t.Fatalf("white danmaku should not emit \\c override: %s", line)
		}
	}
	// Sanitized-empty entry must be dropped (only 2 Dialogue lines).
	if got := strings.Count(land, "\nDialogue:"); got != 2 {
		t.Fatalf("expected 2 Dialogue lines, got %d:\n%s", got, land)
	}

	// Vertical mode: 1080x1920.
	vert := string(formatDanmakuASS(entries, danmakuASSOpts{Vertical: true}))
	if !strings.Contains(vert, "PlayResX: 1080\nPlayResY: 1920\n") {
		t.Fatalf("vertical ASS missing 1080x1920 resolution:\n%s", vert)
	}
	if !strings.Contains(vert, "{\\move(1080,") {
		t.Fatalf("vertical ASS should start scrolling from x=1080:\n%s", vert)
	}
}

func TestFormatDanmakuASSCollisionFreeLanes(t *testing.T) {
	moveRE := regexp.MustCompile(`\\move\((\d+),(\d+),(-?\d+),(\d+)\)`)
	posRE := regexp.MustCompile(`\\an([28])\\pos\((\d+),(\d+)\)`)

	// 1. Concurrent scrolling bullets at t=0 get distinct lanes, stay in upper 80%,
	//    and a later bullet at t=12s reuses lane 0.
	scrollEntries := []danmakuXMLEntry{
		{At: 0, Mode: 1, Text: "第一条同时弹幕"},
		{At: 0, Mode: 1, Text: "第二条同时弹幕"},
		{At: 0, Mode: 1, Text: "第三条同时弹幕"},
		// Short bullet at t=12s reuses lane 0; long bullet at t=13s travels faster
		// and would catch up before the short bullet exits, so it must take another lane.
		{At: 12 * time.Second, Mode: 1, Text: "短"},
		{At: 13 * time.Second, Mode: 1, Text: "这是一条非常非常非常非常非常非常非常长的弹幕用来测试追尾碰撞检测"},
	}
	ass := string(formatDanmakuASS(scrollEntries))
	var scrollYs []int
	for _, line := range strings.Split(ass, "\n") {
		if !strings.HasPrefix(line, "Dialogue:") {
			continue
		}
		m := moveRE.FindStringSubmatch(line)
		if len(m) != 5 {
			t.Fatalf("expected \\move tag on line: %s", line)
		}
		y1, _ := strconv.Atoi(m[2])
		y2, _ := strconv.Atoi(m[4])
		if y1 != y2 {
			t.Fatalf("scrolling bullet y changed (%d -> %d): %s", y1, y2, line)
		}
		if y1 < 0 || y1 > int(1080*0.80) {
			t.Fatalf("scrolling bullet y=%d outside upper 80%% of 1080p", y1)
		}
		scrollYs = append(scrollYs, y1)
	}
	if len(scrollYs) != 5 {
		t.Fatalf("expected 5 scrolling bullets, got %d", len(scrollYs))
	}
	if scrollYs[0] == scrollYs[1] || scrollYs[1] == scrollYs[2] || scrollYs[0] == scrollYs[2] {
		t.Fatalf("concurrent scrolling bullets collided on same lane: ys=%v", scrollYs[:3])
	}
	if scrollYs[3] != scrollYs[0] {
		t.Fatalf("expected bullet after lane 0 cleared to reuse lane 0 (y=%d), got y=%d", scrollYs[0], scrollYs[3])
	}
	if scrollYs[4] == scrollYs[3] {
		t.Fatalf("faster long bullet collided with slower short bullet on lane y=%d", scrollYs[3])
	}

	// 2. Dense overflow wraps cleanly without out-of-bounds y.
	var burst []danmakuXMLEntry
	for i := range 30 {
		burst = append(burst, danmakuXMLEntry{
			At:   time.Duration(i*50) * time.Millisecond,
			Mode: 1,
			Text: "密集弹幕测试",
		})
	}
	burstASS := string(formatDanmakuASS(burst))
	if got := strings.Count(burstASS, "\nDialogue:"); got != 30 {
		t.Fatalf("expected 30 burst Dialogues, got %d", got)
	}
	for _, line := range strings.Split(burstASS, "\n") {
		if !strings.HasPrefix(line, "Dialogue:") {
			continue
		}
		m := moveRE.FindStringSubmatch(line)
		if len(m) != 5 {
			t.Fatalf("burst line missing \\move: %s", line)
		}
		y, _ := strconv.Atoi(m[2])
		if y < 0 || y > int(1080*0.80) {
			t.Fatalf("burst bullet y=%d out of scroll region", y)
		}
	}

	// 3. Top-pinned (mode 5) and bottom-pinned (mode 4) lanes stack cleanly and stay centered.
	pinEntries := []danmakuXMLEntry{
		{At: time.Second, Mode: 5, Text: "顶部第一条"},
		{At: 2 * time.Second, Mode: 5, Text: "顶部第二条"},
		{At: time.Second, Mode: 4, Text: "底部第一条"},
		{At: 2 * time.Second, Mode: 4, Text: "底部第二条"},
	}
	pinASS := string(formatDanmakuASS(pinEntries))
	var topYs, botYs []int
	for _, line := range strings.Split(pinASS, "\n") {
		if !strings.HasPrefix(line, "Dialogue:") {
			continue
		}
		m := posRE.FindStringSubmatch(line)
		if len(m) != 4 {
			t.Fatalf("pinned line missing \\an+\\pos: %s", line)
		}
		x, _ := strconv.Atoi(m[2])
		y, _ := strconv.Atoi(m[3])
		if x != 960 {
			t.Fatalf("pinned bullet x=%d, want centered 960", x)
		}
		if m[1] == "8" {
			topYs = append(topYs, y)
		} else {
			botYs = append(botYs, y)
		}
	}
	if len(topYs) != 2 || topYs[1] <= topYs[0] {
		t.Fatalf("top-pinned bullets did not stack downward: %v", topYs)
	}
	if len(botYs) != 2 || botYs[1] >= botYs[0] {
		t.Fatalf("bottom-pinned bullets did not stack upward: %v", botYs)
	}
}

// #473 in Jvideo: the format picks which sidecars a download writes, the
// picture's shape picks the ASS canvas, and 下载列表's 播放 opens a Bilibili
// download in the Bili player with its .ass danmaku, but a portrait 抖音 one
// on the 本地 stage (#479).
func TestDanmakuSidecarFormatsOrientationAndASSFallbackPlayback(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	sample := []danmakuXMLEntry{
		{At: 2500 * time.Millisecond, Mode: 1, Color: 0xFF6699, Text: "带逗号, 的滚动弹幕"},
		{At: 5 * time.Second, Mode: 5, Color: 0x00CCFF, Text: "顶部置顶"},
		{At: 7 * time.Second, Mode: 4, Color: 0xFFFFFF, Text: "底部第一行\n底部第二行"},
	}

	// Default ("") and "both" write both .xml and .ass.
	bothVideo := filepath.Join(dir, "both.mp4")
	writeDanmakuSidecars(bothVideo, 42, sample, "", false)
	if !onDiskFile(filepath.Join(dir, "both.xml")) || !onDiskFile(filepath.Join(dir, "both.ass")) {
		t.Fatalf("expected both .xml and .ass for default format")
	}

	// "xml" writes only .xml.
	xmlOnlyVideo := filepath.Join(dir, "xml_only.mp4")
	writeDanmakuSidecars(xmlOnlyVideo, 42, sample, danmakuFormatXML, false)
	if !onDiskFile(filepath.Join(dir, "xml_only.xml")) || onDiskFile(filepath.Join(dir, "xml_only.ass")) {
		t.Fatalf("expected only .xml for xml format")
	}

	// "ass" writes only .ass, and loadLocalDanmakuSidecar falls back to parsing .ass accurately.
	assOnlyVideo := filepath.Join(dir, "ass_only.mp4")
	if err := os.WriteFile(assOnlyVideo, []byte("fake-mp4"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeDanmakuSidecars(assOnlyVideo, 42, sample, danmakuFormatASS, false)
	if onDiskFile(filepath.Join(dir, "ass_only.xml")) || !onDiskFile(filepath.Join(dir, "ass_only.ass")) {
		t.Fatalf("expected only .ass for ass format")
	}
	parsed := loadLocalDanmakuSidecar(assOnlyVideo)
	if len(parsed) != 3 {
		t.Fatalf("loadLocalDanmakuSidecar(.ass fallback) len = %d, want 3: %+v", len(parsed), parsed)
	}
	if parsed[0].At != 2500*time.Millisecond || parsed[0].Mode != 1 || parsed[0].Color != 0xFF6699 || parsed[0].Text != "带逗号, 的滚动弹幕" {
		t.Fatalf("parsed[0] mismatch: %+v", parsed[0])
	}
	if parsed[1].At != 5*time.Second || parsed[1].Mode != 5 || parsed[1].Color != 0x00CCFF || parsed[1].Text != "顶部置顶" {
		t.Fatalf("parsed[1] mismatch: %+v", parsed[1])
	}
	if parsed[2].At != 7*time.Second || parsed[2].Mode != 4 || parsed[2].Color != 0xFFFFFF || parsed[2].Text != "底部第一行\n底部第二行" {
		t.Fatalf("parsed[2] mismatch: %+v", parsed[2])
	}

	// A Bilibili download with only .ass opens in the Bili player with it loaded.
	a, tt, _ := newBiliTestApp(t, &stubBiliService{})
	var opened atomic.Pointer[string] // set on the opener's goroutine
	a.openBiliStream = func(_ context.Context, rawURL string, _ media.StreamOptions, _ bool) (players, error) {
		opened.Store(&rawURL)
		return players{}, nil
	}
	a.playDownloadedFile(&dyDownloadJob{
		Platform:  platformBili,
		ID:        "ugc:BV1assOnly1:1",
		Title:     "仅ASS离线测试",
		Dst:       assOnlyVideo,
		Completed: true,
	})
	waitUntil(t, a, tt, "ass-only local video opened", func() bool {
		return opened.Load() != nil && a.bili != nil && a.bili.player != nil
	})
	if len(a.bili.player.danmaku) != 3 || a.bili.player.danmaku[0].Text != "带逗号, 的滚动弹幕" {
		t.Fatalf("offline player failed to load .ass fallback danmaku: %+v", a.bili.player.danmaku)
	}

	// A 抖音 download, sidecars or not, plays on the 本地 stage, not in the 16:9 player.
	b, btt, _ := newBiliTestApp(t, &stubBiliService{})
	btt.SetSize(1280, 820)
	btt.Frame()
	b.dl.open = true
	b.playDownloadedFile(&dyDownloadJob{
		Platform:  platformDouyin,
		ID:        "dy-ass-only-1",
		Title:     "抖音本地播放",
		Dst:       assOnlyVideo,
		Completed: true,
	})
	btt.Frame()
	if b.dl.open || b.mode != modeDouyin || b.bili != nil && b.bili.player != nil {
		t.Fatalf("抖音 download should leave 下载列表 for the 本地 stage: open=%v mode=%v", b.dl.open, b.mode)
	}
	if p := b.cur(); len(p.list) != 1 || !isLocalVideo(p.list[0].v) || localVideoPath(p.list[0].v) != assOnlyVideo || p.title != "抖音本地播放" {
		t.Fatalf("本地 stage page = %+v", p)
	}
	b.playDownloadedFile(&dyDownloadJob{Platform: platformDouyin, Dst: filepath.Join(dir, "gone.mp4"), Completed: true})
	if b.toast != "本地文件不存在，可能已被移动或删除" {
		t.Fatalf("missing file toast = %q", b.toast)
	}

	// Douyin vertical vs landscape orientation + Hongguo vertical orientation.
	dyVertDst := filepath.Join(dir, "dy_vert.mp4")
	dyClientStub := dyClient{
		danmaku: func(_ string, _ time.Duration, _, _ time.Duration) ([]dy.Danmaku, error) {
			return []dy.Danmaku{{At: time.Second, Text: "竖屏抖音弹幕"}}, nil
		},
	}
	saveDySidecars(context.Background(), dyClientStub, dy.Video{ID: "v1", W: 1080, H: 1920, Duration: 10 * time.Second}, dyVertDst, downloadSidecarOpts{
		SaveDanmakuSub: true,
		DanmakuFormat:  danmakuFormatASS,
	})
	if raw, err := os.ReadFile(filepath.Join(dir, "dy_vert.ass")); err != nil || !strings.Contains(string(raw), "PlayResX: 1080\nPlayResY: 1920\n") {
		t.Fatalf("expected vertical 1080x1920 ASS for portrait Douyin video: err=%v raw=%q", err, raw)
	}
	dyLandDst := filepath.Join(dir, "dy_land.mp4")
	saveDySidecars(context.Background(), dyClientStub, dy.Video{ID: "v2", W: 1920, H: 1080, Duration: 10 * time.Second}, dyLandDst, downloadSidecarOpts{
		SaveDanmakuSub: true,
		DanmakuFormat:  danmakuFormatXML,
	})
	if !onDiskFile(filepath.Join(dir, "dy_land.xml")) || onDiskFile(filepath.Join(dir, "dy_land.ass")) {
		t.Fatal("xml format: 抖音 download should save .xml alone")
	}

	hgDst := filepath.Join(dir, "hg_ep1.mp4")
	hgSvc := &playerStubHGService{
		danmakuFn: func(_ context.Context, _, _ string, _ int64, _ string) (hg.DanmakuPage, error) {
			return hg.DanmakuPage{Items: []hg.Danmaku{{ID: "1", At: 1500 * time.Millisecond, Text: "红果短剧弹幕"}}}, nil
		},
	}
	hgSaveEpisodeSidecars(context.Background(), hgSvc, "s1", "e1", hgDst, "", "", downloadSidecarOpts{
		SaveDanmakuSub: true,
		DanmakuFormat:  danmakuFormatASS,
	})
	if raw, err := os.ReadFile(filepath.Join(dir, "hg_ep1.ass")); err != nil || !strings.Contains(string(raw), "PlayResX: 1080\nPlayResY: 1920\n") || !strings.Contains(string(raw), "红果短剧弹幕") {
		t.Fatalf("expected vertical 1080x1920 ASS for Hongguo episode: err=%v raw=%q", err, raw)
	}
}

// 弹幕保存格式 keeps an existing user's .xml-only downloads, gives a first
// launch ASS + XML, persists the choice, and 批量转换 converts the download
// folder's XML danmaku (#473).
func TestSettingsDownloadDanmakuFormatAndBatchConvertXMLToASS(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dlRoot := t.TempDir()

	// Defaults: a settings file from before keeps .xml alone; a first launch saves both.
	cfg := t.TempDir()
	old := filepath.Join(cfg, "old.json")
	if err := os.WriteFile(old, []byte(`{"downloadDanmakuSub":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	legacy := &app{}
	legacy.loadSettings(old)
	if legacy.dl.danmakuFormat != danmakuFormatXML || legacy.downloadSidecarOpts().DanmakuFormat != danmakuFormatXML {
		t.Fatalf("existing settings: danmakuFormat = %q, want xml", legacy.dl.danmakuFormat)
	}
	fresh := &app{}
	fresh.loadSettings(filepath.Join(cfg, "none.json"))
	if fresh.dl.danmakuFormat != danmakuFormatBoth {
		t.Fatalf("first launch: danmakuFormat = %q, want both", fresh.dl.danmakuFormat)
	}
	if raw, _ := json.Marshal(fresh.current()); !strings.Contains(string(raw), `"downloadDanmakuFormat":"both"`) {
		t.Fatalf("first launch must save its format, or the next launch reads it as an old file: %s", raw)
	}

	// Prepare directory fixtures:
	// 1) Nested danmaku XML without ASS -> should convert.
	nestedDir := filepath.Join(dlRoot, "番剧合集")
	if err := os.MkdirAll(nestedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeDanmakuXMLSidecar(filepath.Join(nestedDir, "ep01.mp4"), 101, []danmakuXMLEntry{
		{At: time.Second, Mode: 1, Color: 0xFF0000, Text: "第一集弹幕"},
	})
	// 2) Danmaku XML with empty 0-byte ASS -> should overwrite with valid ASS.
	writeDanmakuXMLSidecar(filepath.Join(dlRoot, "empty_ass.mp4"), 102, []danmakuXMLEntry{
		{At: 2 * time.Second, Mode: 5, Color: 0xFFFFFF, Text: "空文件覆盖"},
	})
	if err := os.WriteFile(filepath.Join(dlRoot, "empty_ass.ass"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// 3) Danmaku XML with existing non-empty ASS -> must skip and preserve existing content.
	writeDanmakuXMLSidecar(filepath.Join(dlRoot, "existing.mp4"), 103, []danmakuXMLEntry{
		{At: 3 * time.Second, Mode: 1, Color: 0xFFFFFF, Text: "不应覆盖"},
	})
	existingASSPath := filepath.Join(dlRoot, "existing.ass")
	const sentinelASS = "[Script Info]\n; custom existing ass\n[Events]\nDialogue: 0,0:00:00.00,0:00:05.00,Default,,0,0,0,,custom\n"
	if err := os.WriteFile(existingASSPath, []byte(sentinelASS), 0o644); err != nil {
		t.Fatal(err)
	}
	// 4) Unrelated metadata XML -> must be completely ignored.
	unrelatedXML := filepath.Join(dlRoot, "movie.xml")
	if err := os.WriteFile(unrelatedXML, []byte(`<?xml version="1.0"?><movie><title>Not Danmaku</title></movie>`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Direct helper check: first run converts 2, skips 1, ignores unrelated XML.
	converted, skipped, err := convertDirDanmakuXMLToASS(dlRoot)
	if err != nil {
		t.Fatalf("convertDirDanmakuXMLToASS error: %v", err)
	}
	if converted != 2 || skipped != 1 {
		t.Fatalf("convertDirDanmakuXMLToASS = (%d, %d), want (2, 1)", converted, skipped)
	}
	if got, err := os.ReadFile(filepath.Join(nestedDir, "ep01.ass")); err != nil || !strings.Contains(string(got), "第一集弹幕") || !strings.Contains(string(got), `\c&H0000FF&`) {
		t.Fatalf("nested ep01.ass invalid: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(filepath.Join(dlRoot, "empty_ass.ass")); err != nil || !strings.Contains(string(got), "空文件覆盖") {
		t.Fatalf("empty_ass.ass was not replaced: err=%v got=%q", err, got)
	}
	if got, err := os.ReadFile(existingASSPath); err != nil || string(got) != sentinelASS {
		t.Fatalf("existing.ass was unexpectedly overwritten: err=%v got=%q", err, got)
	}
	if onDiskFile(filepath.Join(dlRoot, "movie.ass")) {
		t.Fatalf("unrelated movie.xml should not produce movie.ass")
	}

	// Second run is idempotent: converts 0, skips 3.
	converted2, skipped2, err := convertDirDanmakuXMLToASS(dlRoot)
	if err != nil || converted2 != 0 || skipped2 != 3 {
		t.Fatalf("idempotent second run = (%d, %d, %v), want (0, 3, nil)", converted2, skipped2, err)
	}

	// Settings UI test: format persistence + batch convert button click.
	a, tt, _ := newBiliTestApp(t, &stubBiliService{})
	a.downloadDir = dlRoot
	tt.SetSize(1600, 960)
	a.openSettings(settingsChannels)
	tt.Frame()

	for _, want := range []string{"下载时保存字幕与弹幕", "弹幕保存格式", "ASS + XML", "仅 ASS", "仅 XML", "批量转换已有弹幕", "转换 XML 为 ASS"} {
		if !tt.HasText(want) {
			t.Fatalf("settings UI missing %q; texts=%q", want, tt.Texts())
		}
	}

	click := func(label string) {
		t.Helper()
		for range 80 {
			err := tt.Click(label)
			if err == nil {
				return
			}
			if msg := err.Error(); !strings.Contains(msg, "outside the window") && !strings.Contains(msg, "no visible area") {
				t.Fatal(err)
			}
			tt.Scroll(800, 480, 0, 120)
			tt.Advance(100 * time.Millisecond)
			tt.Frame()
		}
		t.Fatalf("could not scroll %q into view", label)
	}
	pick := func(label, want string) {
		t.Helper()
		click(label)
		tt.Frame()
		if err := a.flushSettings(); err != nil {
			t.Fatalf("flushSettings(%s): %v", want, err)
		}
		reloaded := &app{}
		reloaded.loadSettings(a.settingsFile)
		if reloaded.dl.danmakuFormat != want {
			t.Fatalf("persisted danmakuFormat = %q, want %q", reloaded.dl.danmakuFormat, want)
		}
	}
	pick("仅 ASS", danmakuFormatASS)
	pick("仅 XML", danmakuFormatXML)
	pick("ASS + XML", danmakuFormatBoth)

	// Add one fresh unconverted XML file and click the batch convert button in Settings.
	writeDanmakuXMLSidecar(filepath.Join(dlRoot, "ui_batch.mp4"), 104, []danmakuXMLEntry{
		{At: 4 * time.Second, Mode: 1, Color: 0x00FF00, Text: "界面批量转换"},
	})
	click("转换 XML 为 ASS")
	waitUntil(t, a, tt, "batch convert toast shown", func() bool {
		return !a.dl.convertingASS && tt.HasText("已将 1 个 XML 弹幕转换为 ASS（跳过 3 个已存在）")
	})
	if raw, err := os.ReadFile(filepath.Join(dlRoot, "ui_batch.ass")); err != nil || !strings.Contains(string(raw), "界面批量转换") {
		t.Fatalf("ui_batch.ass missing after UI button click: err=%v raw=%q", err, raw)
	}

	// Click again when everything is already converted -> toast reports skipped count.
	click("转换 XML 为 ASS")
	waitUntil(t, a, tt, "second batch convert toast shown", func() bool {
		return !a.dl.convertingASS && tt.HasText("当前下载目录的 4 个 XML 弹幕均已有对应 ASS")
	})

	// Point download dir at an empty folder -> toast reports no pending XML danmaku.
	a.downloadDir = t.TempDir()
	click("转换 XML 为 ASS")
	waitUntil(t, a, tt, "empty dir toast shown", func() bool {
		return !a.dl.convertingASS && tt.HasText("当前下载目录没有待转换的 XML 弹幕")
	})
}

// Non-danmaku XML with another root (e.g. <items> carrying compatible <d p="...">
// attributes) or malformed entries must never be parsed or converted; existing
// non-empty .ass files (including case-insensitive section variants like [events],
// leading semicolon comments, UTF-8 BOM, and arbitrary non-empty files) and
// unreadable/non-regular targets must be preserved untouched, while only missing
// or readable 0-byte .ass files are written (#473).
func TestDanmakuXMLValidationAndExistingASSProtection(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	foreignRoot := `<?xml version="1.0" encoding="UTF-8"?><items><d p="1.5,1,25,16777215,1700000000,0,abc,1">not danmaku</d></items>`
	if looksLikeDanmakuXML([]byte(foreignRoot)) {
		t.Fatal("<items> root must not match looksLikeDanmakuXML")
	}
	if entries := parseDanmakuXML([]byte(foreignRoot)); len(entries) != 0 {
		t.Fatalf("parseDanmakuXML(<items>) returned %d entries, want 0", len(entries))
	}

	namespacedRoot := `<?xml version="1.0" encoding="UTF-8"?><i xmlns="urn:example:other"><d p="1.5,1,25,16777215">ns</d></i>`
	if looksLikeDanmakuXML([]byte(namespacedRoot)) || len(parseDanmakuXML([]byte(namespacedRoot))) != 0 {
		t.Fatal("namespaced <i> root must be rejected")
	}

	badAttr := `<?xml version="1.0" encoding="UTF-8"?><i><d p="1.5,1,25,16777215">ok</d><d p="bad,fields">broken</d></i>`
	if looksLikeDanmakuXML([]byte(badAttr)) {
		t.Fatal("<i> with malformed <d p> must fail looksLikeDanmakuXML")
	}
	missingAttr := `<?xml version="1.0" encoding="UTF-8"?><i><d>no p attr</d></i>`
	if looksLikeDanmakuXML([]byte(missingAttr)) {
		t.Fatal("<i> with missing p attr must fail looksLikeDanmakuXML")
	}

	if err := os.WriteFile(filepath.Join(dir, "foreign.xml"), []byte(foreignRoot), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "namespaced.xml"), []byte(namespacedRoot), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "badattr.xml"), []byte(badAttr), 0o644); err != nil {
		t.Fatal(err)
	}

	// Build libass-accepted header variants that must all be preserved untouched.
	baseASS := string(formatDanmakuASS([]danmakuXMLEntry{
		{At: time.Second, Mode: 1, Color: 0xFFFFFF, Text: "保留原字幕"},
	}))
	lowercaseEventsASS := strings.Replace(baseASS, "[Events]", "[events]", 1)
	leadingCommentASS := "; Script generated by Aegisub\n!: custom comment\n" + strings.Replace(baseASS, "[Script Info]", "[script info]", 1)
	bomASS := "\xef\xbb\xbf" + baseASS
	customNonEmptyASS := "custom non-empty subtitle payload\n"

	for _, sample := range []string{baseASS, lowercaseEventsASS, leadingCommentASS, bomASS} {
		if !validASSSidecar([]byte(sample)) {
			t.Fatalf("validASSSidecar rejected valid ASS variant:\n%s", sample)
		}
	}
	if validASSSidecar([]byte("[Script Info]\nTitle: no events\n")) {
		t.Fatal("validASSSidecar accepted ASS without [Events]")
	}

	protected := map[string]string{
		"lowercase_events": lowercaseEventsASS,
		"leading_comment":  leadingCommentASS,
		"valid_bom":        bomASS,
		"custom_nonempty":  customNonEmptyASS,
	}
	for name, content := range protected {
		writeDanmakuXMLSidecar(filepath.Join(dir, name+".mp4"), 1, []danmakuXMLEntry{
			{At: 2 * time.Second, Mode: 1, Color: 0xFFFFFF, Text: "不应覆盖"},
		})
		if err := os.WriteFile(filepath.Join(dir, name+".ass"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Readable 0-byte .ass beside valid danmaku XML should be converted.
	writeDanmakuXMLSidecar(filepath.Join(dir, "empty_zero.mp4"), 2, []danmakuXMLEntry{
		{At: time.Second, Mode: 1, Color: 0xFFFFFF, Text: "空文件可写入"},
	})
	if err := os.WriteFile(filepath.Join(dir, "empty_zero.ass"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	converted, skipped, err := convertDirDanmakuXMLToASS(dir)
	if err != nil {
		t.Fatalf("convertDirDanmakuXMLToASS: %v", err)
	}
	if converted != 1 || skipped != len(protected) {
		t.Fatalf("got (%d, %d), want (1, %d)", converted, skipped, len(protected))
	}
	for _, untouched := range []string{"foreign.ass", "namespaced.ass", "badattr.ass"} {
		if onDiskFile(filepath.Join(dir, untouched)) {
			t.Fatalf("unexpectedly generated %s", untouched)
		}
	}
	for name, want := range protected {
		if raw, err := os.ReadFile(filepath.Join(dir, name+".ass")); err != nil || string(raw) != want {
			t.Fatalf("%s.ass was modified: err=%v got=%q want=%q", name, err, raw, want)
		}
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "empty_zero.ass")); err != nil || !validASSSidecar(raw) || !strings.Contains(string(raw), "空文件可写入") {
		t.Fatalf("empty_zero.ass not converted: err=%v raw=%q", err, raw)
	}

	// Error paths: directory at target .ass and unreadable .ass must return an
	// error and leave the target untouched (never overwrite).
	errDir := t.TempDir()
	writeDanmakuXMLSidecar(filepath.Join(errDir, "dir_target.mp4"), 3, []danmakuXMLEntry{
		{At: time.Second, Mode: 1, Color: 0xFFFFFF, Text: "目录目标"},
	})
	dirTarget := filepath.Join(errDir, "dir_target.ass")
	if err := os.Mkdir(dirTarget, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirTarget, "keep.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	cDir, sDir, cerr := convertDirDanmakuXMLToASS(errDir)
	if cerr == nil || cDir != 0 || sDir != 0 {
		t.Fatalf("directory target: got (%d, %d, %v), want (0, 0, non-nil)", cDir, sDir, cerr)
	}
	if raw, err := os.ReadFile(filepath.Join(dirTarget, "keep.txt")); err != nil || string(raw) != "keep" {
		t.Fatalf("directory target disturbed: err=%v raw=%q", err, raw)
	}

	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		permDir := t.TempDir()
		writeDanmakuXMLSidecar(filepath.Join(permDir, "unreadable.mp4"), 4, []danmakuXMLEntry{
			{At: time.Second, Mode: 1, Color: 0xFFFFFF, Text: "不可读目标"},
		})
		unreadable := filepath.Join(permDir, "unreadable.ass")
		const origContent = "; unreadable existing ASS\n"
		if err := os.WriteFile(unreadable, []byte(origContent), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(unreadable, 0o000); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(unreadable, 0o644) })

		cPerm, sPerm, perr := convertDirDanmakuXMLToASS(permDir)
		if perr == nil || cPerm != 0 || sPerm != 0 {
			t.Fatalf("unreadable target: got (%d, %d, %v), want (0, 0, non-nil)", cPerm, sPerm, perr)
		}
		if err := os.Chmod(unreadable, 0o644); err != nil {
			t.Fatal(err)
		}
		if raw, err := os.ReadFile(unreadable); err != nil || string(raw) != origContent {
			t.Fatalf("unreadable target was overwritten: err=%v raw=%q", err, raw)
		}
	}
}

// Concurrent download sidecar writes and batch XML->ASS conversion targeting
// the same path must never fail with rename collisions or leave .part files (#473).
func TestSidecarConcurrentWriteAndBatchConvert(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	videoDst := filepath.Join(dir, "race_video.mp4")
	xmlEntries := []danmakuXMLEntry{
		{At: time.Second, Mode: 1, Color: 0xFFFFFF, Text: "初始弹幕"},
		{At: 2 * time.Second, Mode: 5, Color: 0x00FF00, Text: "并发测试"},
	}
	writeDanmakuXMLSidecar(videoDst, 77, xmlEntries)

	assPath := filepath.Join(dir, "race_video.ass")
	downloadASS := formatDanmakuASS([]danmakuXMLEntry{
		{At: time.Second, Mode: 1, Color: 0xFF0000, Text: "下载写入弹幕"},
	})

	const workers = 6
	const iters = 25
	var wg sync.WaitGroup
	errs := make(chan error, workers*iters)

	for range workers / 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range iters {
				if err := writeSidecarAtomic(assPath, downloadASS); err != nil {
					errs <- err
				}
			}
		}()
	}
	for range workers / 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range iters {
				if i%5 == 0 {
					// Periodically remove or corrupt target to force batch convert writes too.
					unlock := lockSidecar(assPath)
					_ = os.Remove(assPath)
					unlock()
				}
				if _, _, err := convertDirDanmakuXMLToASS(dir); err != nil {
					errs <- err
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent sidecar write/convert error: %v", err)
	}

	// Ensure a final convert leaves a valid .ass and zero .part leftovers.
	if _, _, err := convertDirDanmakuXMLToASS(dir); err != nil {
		t.Fatalf("final convert: %v", err)
	}
	raw, err := os.ReadFile(assPath)
	if err != nil || !validASSSidecar(raw) {
		t.Fatalf("final ASS invalid: err=%v raw=%q", err, raw)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".part") {
			t.Fatalf("leftover temp file: %s", e.Name())
		}
	}
}

// A local video plays in Douyin's player with what was saved beside it: the
// .srt over the picture and the .xml's bullet comments, 32 seconds at a time
// as Douyin's own; 弹幕 toggles them, with no field to send one.
func TestLocalVideoSidecarsInDouyinPlayer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := t.TempDir()
	video := filepath.Join(dir, "clip.mp4")
	if err := os.WriteFile(video, []byte("fake-mp4"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeDanmakuSidecars(video, 0, []danmakuXMLEntry{
		{At: time.Second, Mode: 1, Color: 0xFFFFFF, Text: "开头的弹幕"},
		{At: 40 * time.Second, Mode: 1, Color: 0xFFFFFF, Text: "后面的弹幕"},
	}, danmakuFormatXML, true)
	writeSRTSidecar(video, "zh", []subtitleSRTCue{{From: 0, To: 5 * time.Second, Text: "本地字幕第一句"}})

	p := stub("clip", 1)
	s := p.list[0]
	s.v = dy.Video{ID: localIDPrefix + video, Duration: time.Minute}
	ready(t, s)
	a := withRoots(&app{pages: []*page{p}, posted: make(chan func(), 64)})
	tt := newTester(a)
	tt.Frame()
	waitUntil(t, a, tt, "the subtitle over the picture", func() bool { return tt.HasText("本地字幕第一句") })
	if _, ok := tt.Find("弹幕"); !ok {
		t.Fatalf("no 弹幕 toggle: %q", tt.Texts())
	}
	if _, ok := tt.Find("弹幕内容"); ok {
		t.Fatal("a local video offers to send bullet comments")
	}
	a.loadDanmaku(s, 0)
	if len(s.danmaku) != 1 || s.danmaku[0].Text != "开头的弹幕" {
		t.Fatalf("first 32s: %+v", s.danmaku)
	}
	a.loadDanmaku(s, 30*time.Second)
	if n := len(s.danmaku); n == 0 || s.danmaku[n-1].Text != "后面的弹幕" {
		t.Fatalf("next 32s: %+v", s.danmaku)
	}
}
