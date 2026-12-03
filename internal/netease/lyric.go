package netease

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

var lrcTagRe = regexp.MustCompile(`\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)

// ParseLyrics parses standard LRC text (and optional translated LRC text) into
// chronologically sorted LyricLines.
func ParseLyrics(raw, trans string) []LyricLine {
	lines := parseLRCSingle(raw)
	if len(lines) == 0 {
		return nil
	}
	if strings.TrimSpace(trans) != "" {
		tlines := parseLRCSingle(trans)
		mergeTranslations(lines, tlines)
	}
	return lines
}

func parseLRCSingle(raw string) []LyricLine {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out []LyricLine
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		matches := lrcTagRe.FindAllStringSubmatchIndex(line, -1)
		if len(matches) == 0 {
			continue
		}
		// Text follows the last timestamp tag on the line.
		lastEnd := matches[len(matches)-1][1]
		text := strings.TrimSpace(line[lastEnd:])
		if text == "" {
			continue
		}
		for _, m := range matches {
			minStr := line[m[2]:m[3]]
			secStr := line[m[4]:m[5]]
			fracStr := ""
			if m[6] >= 0 && m[7] >= 0 {
				fracStr = line[m[6]:m[7]]
			}
			mins, err1 := strconv.Atoi(minStr)
			secs, err2 := strconv.Atoi(secStr)
			if err1 != nil || err2 != nil {
				continue
			}
			ms := 0
			switch len(fracStr) {
			case 1:
				v, _ := strconv.Atoi(fracStr)
				ms = v * 100
			case 2:
				v, _ := strconv.Atoi(fracStr)
				ms = v * 10
			case 3:
				v, _ := strconv.Atoi(fracStr)
				ms = v
			}
			t := time.Duration(mins)*time.Minute + time.Duration(secs)*time.Second + time.Duration(ms)*time.Millisecond
			out = append(out, LyricLine{Time: t, Text: text})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return out[i].Time < out[j].Time
	})
	return out
}

func mergeTranslations(base, trans []LyricLine) {
	if len(base) == 0 || len(trans) == 0 {
		return
	}
	const tolerance = 350 * time.Millisecond
	ti := 0
	for i := range base {
		bt := base[i].Time
		for ti < len(trans) && trans[ti].Time < bt-tolerance {
			ti++
		}
		if ti >= len(trans) {
			break
		}
		diff := trans[ti].Time - bt
		if diff < 0 {
			diff = -diff
		}
		if diff <= tolerance {
			base[i].Trans = trans[ti].Text
			ti++
		}
	}
}

// ActiveLyricIndex returns the index of the lyric line active at playback
// position pos, or -1 if pos is before the first lyric line.
func ActiveLyricIndex(lines []LyricLine, pos time.Duration) int {
	if len(lines) == 0 {
		return -1
	}
	// Find the first index with Time > pos; the active line is one before it.
	idx := sort.Search(len(lines), func(i int) bool {
		return lines[i].Time > pos
	})
	return idx - 1
}
