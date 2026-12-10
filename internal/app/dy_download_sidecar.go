package app

import (
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// downloadSidecarOpts captures the user's media-library sidecar preferences
// when a download job starts so concurrent toggles cannot mid-flight mix states.
type downloadSidecarOpts struct {
	SaveCover      bool
	SaveDanmakuSub bool
}

// danmakuXMLEntry is one timed bullet comment written to a standard Bilibili /
// DanmakuFactory / Bili23 compatible XML sidecar (<basename>.xml).
type danmakuXMLEntry struct {
	At    time.Duration
	Mode  int
	Color uint32
	CTime int64
	ID    string
	Text  string
}

// subtitleSRTCue is one timed subtitle entry written to a standard SubRip
// sidecar (<basename>.<lang>.srt).
type subtitleSRTCue struct {
	From time.Duration
	To   time.Duration
	Text string
}

// videoSidecarBase strips the video extension from videoDst so sidecars sit
// beside the video with matching basename (e.g. foo.mp4 -> foo).
func videoSidecarBase(videoDst string) string {
	ext := filepath.Ext(videoDst)
	if ext == "" {
		return videoDst
	}
	return strings.TrimSuffix(videoDst, ext)
}

// sanitizeLangCode normalizes a subtitle language tag into a safe filename
// component (e.g. "zh-CN", "ai-zh", "en"; fallback "sub").
func sanitizeLangCode(lang string) string {
	lang = strings.TrimSpace(lang)
	var b strings.Builder
	for _, r := range lang {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		case r == ' ' || r == '.' || r == '/':
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-_")
	if out == "" {
		return "sub"
	}
	return out
}

// writeSidecarAtomic writes data to dst via dst.part and renames atomically,
// never leaving a partial file on error.
func writeSidecarAtomic(dst string, data []byte) (err error) {
	if dst == "" || len(data) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	part := dst + ".part"
	f, err := os.Create(part)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(part)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(part, dst)
}

// saveCoverSidecar fetches coverURL and writes it atomically to dst if dst
// does not already exist. Best-effort: failures are logged and never fail the
// parent video download.
func saveCoverSidecar(ctx context.Context, dst, coverURL string, fetch func(context.Context, string) ([]byte, error)) {
	coverURL = strings.TrimSpace(coverURL)
	if dst == "" || coverURL == "" || fetch == nil {
		return
	}
	if onDiskFile(dst) {
		return
	}
	if ctx.Err() != nil {
		return
	}
	fctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	data, err := fetch(fctx, coverURL)
	if err != nil {
		log.Printf("download: cover fetch %s: %v", coverURL, err)
		return
	}
	if len(data) == 0 {
		return
	}
	if err := writeSidecarAtomic(dst, data); err != nil {
		log.Printf("download: cover write %s: %v", dst, err)
	}
}

// sanitizeXMLText strips characters forbidden in XML 1.0 so players and tools
// like DanmakuFactory / Bili23 / DanDanPlay always parse the XML cleanly.
func sanitizeXMLText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == 0x09 || r == 0x0A || r == 0x0D ||
			(r >= 0x20 && r <= 0xD7FF) ||
			(r >= 0xE000 && r <= 0xFFFD) ||
			(r >= 0x10000 && r <= 0x10FFFF) {
			return r
		}
		return -1
	}, s)
}

// formatDanmakuXML renders entries into standard Bilibili XML danmaku format.
// Returns nil when entries contains no non-empty danmaku text.
func formatDanmakuXML(chatID int64, entries []danmakuXMLEntry) []byte {
	valid := make([]danmakuXMLEntry, 0, len(entries))
	for _, e := range entries {
		text := strings.TrimSpace(sanitizeXMLText(e.Text))
		if text == "" {
			continue
		}
		e.Text = text
		valid = append(valid, e)
	}
	if len(valid) == 0 {
		return nil
	}
	sort.SliceStable(valid, func(i, j int) bool {
		return valid[i].At < valid[j].At
	})
	var buf bytes.Buffer
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	buf.WriteString("\n<i>\n")
	buf.WriteString("<chatserver>chat.bilibili.com</chatserver>\n")
	fmt.Fprintf(&buf, "<chatid>%d</chatid>\n", chatID)
	buf.WriteString("<mission>0</mission>\n")
	fmt.Fprintf(&buf, "<maxlimit>%d</maxlimit>\n", max(1000, len(valid)))
	buf.WriteString("<state>0</state>\n")
	buf.WriteString("<real_name>0</real_name>\n")
	buf.WriteString("<source>k-v</source>\n")
	for i, e := range valid {
		sec := max(0.0, e.At.Seconds())
		mode := e.Mode
		if mode <= 0 {
			mode = 1
		}
		color := e.Color
		if color == 0 {
			color = 0xFFFFFF
		}
		dmid := sanitizeLangCode(e.ID)
		if strings.TrimSpace(e.ID) == "" {
			dmid = strconv.Itoa(i + 1)
		}
		fmt.Fprintf(&buf, `<d p="%.3f,%d,25,%d,%d,0,0,%s">`, sec, mode, color, max(int64(0), e.CTime), dmid)
		_ = xml.EscapeText(&buf, []byte(e.Text))
		buf.WriteString("</d>\n")
	}
	buf.WriteString("</i>\n")
	return buf.Bytes()
}

// writeDanmakuXMLSidecar writes <basename>.xml next to videoDst. Best-effort.
func writeDanmakuXMLSidecar(videoDst string, chatID int64, entries []danmakuXMLEntry) {
	data := formatDanmakuXML(chatID, entries)
	if len(data) == 0 {
		return
	}
	xmlDst := videoSidecarBase(videoDst) + ".xml"
	if err := writeSidecarAtomic(xmlDst, data); err != nil {
		log.Printf("download: danmaku xml write %s: %v", xmlDst, err)
	}
}

func formatSRTTimestamp(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	ms := d.Milliseconds()
	h := ms / 3_600_000
	ms %= 3_600_000
	m := ms / 60_000
	ms %= 60_000
	s := ms / 1_000
	ms %= 1_000
	return fmt.Sprintf("%02d:%02d:%02d,%03d", h, m, s, ms)
}

// formatSRT formats subtitle cues as standard SubRip (.srt).
// Returns nil if cues contains no non-empty entries.
func formatSRT(cues []subtitleSRTCue) []byte {
	valid := make([]subtitleSRTCue, 0, len(cues))
	for _, c := range cues {
		text := strings.TrimSpace(c.Text)
		if text == "" {
			continue
		}
		if c.To < c.From {
			c.To = c.From
		}
		c.Text = text
		valid = append(valid, c)
	}
	if len(valid) == 0 {
		return nil
	}
	sort.SliceStable(valid, func(i, j int) bool {
		return valid[i].From < valid[j].From
	})
	var buf bytes.Buffer
	for i, c := range valid {
		fmt.Fprintf(&buf, "%d\n%s --> %s\n%s\n\n", i+1, formatSRTTimestamp(c.From), formatSRTTimestamp(c.To), c.Text)
	}
	return buf.Bytes()
}

// writeSRTSidecar writes <basename>.<lang>.srt next to videoDst. Best-effort.
func writeSRTSidecar(videoDst, lang string, cues []subtitleSRTCue) {
	data := formatSRT(cues)
	if len(data) == 0 {
		return
	}
	srtDst := videoSidecarBase(videoDst) + "." + sanitizeLangCode(lang) + ".srt"
	if err := writeSidecarAtomic(srtDst, data); err != nil {
		log.Printf("download: subtitle srt write %s: %v", srtDst, err)
	}
}

// parseWebVTTToSRT parses WebVTT caption payloads (such as TikTok subtitle
// tracks) into SubRip (.srt) cues.
func parseWebVTTToSRT(raw []byte) []subtitleSRTCue {
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = strings.TrimPrefix(text, "\uFEFF")
	lines := strings.Split(text, "\n")
	var cues []subtitleSRTCue
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if !strings.Contains(line, "-->") {
			continue
		}
		left, right, ok := strings.Cut(line, "-->")
		if !ok {
			continue
		}
		from, ok1 := parseVTTTimestamp(strings.TrimSpace(left))
		rightFields := strings.Fields(strings.TrimSpace(right))
		if len(rightFields) == 0 {
			continue
		}
		to, ok2 := parseVTTTimestamp(rightFields[0])
		if !ok1 || !ok2 {
			continue
		}
		var body []string
		for i+1 < len(lines) {
			next := strings.TrimSpace(lines[i+1])
			if next == "" {
				break
			}
			i++
			body = append(body, next)
		}
		if len(body) > 0 {
			cues = append(cues, subtitleSRTCue{
				From: from,
				To:   to,
				Text: strings.Join(body, "\n"),
			})
		}
	}
	return cues
}

func parseVTTTimestamp(s string) (time.Duration, bool) {
	s = strings.ReplaceAll(strings.TrimSpace(s), ",", ".")
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, false
	}
	var h, m int
	var secStr string
	if len(parts) == 3 {
		var err1, err2 error
		h, err1 = strconv.Atoi(parts[0])
		m, err2 = strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil {
			return 0, false
		}
		secStr = parts[2]
	} else {
		var err error
		m, err = strconv.Atoi(parts[0])
		if err != nil {
			return 0, false
		}
		secStr = parts[1]
	}
	secF, err := strconv.ParseFloat(secStr, 64)
	if err != nil || secF < 0 || h < 0 || m < 0 {
		return 0, false
	}
	total := time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(secF*float64(time.Second))
	return total, true
}
