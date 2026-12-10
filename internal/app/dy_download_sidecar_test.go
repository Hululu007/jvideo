package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
