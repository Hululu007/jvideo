package app

import (
	"regexp"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
)

type releaseNoteItem struct {
	Lead string
	Text string
}

type changelogRelease struct {
	Version string
	Intro   string
	Items   []releaseNoteItem
}

var (
	changelogMu      sync.RWMutex
	embeddedReleases []changelogRelease

	reMarkdownLink = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
)

// SetChangelog registers the repository CHANGELOG.md text embedded by main so
// the app can display current and historical Jvideo release notes offline.
func SetChangelog(markdown string) {
	parsed := parseChangelog(markdown)
	changelogMu.Lock()
	embeddedReleases = parsed
	changelogMu.Unlock()
}

func getEmbeddedChangelog() []changelogRelease {
	changelogMu.RLock()
	defer changelogMu.RUnlock()
	if len(embeddedReleases) == 0 {
		return nil
	}
	out := make([]changelogRelease, len(embeddedReleases))
	copy(out, embeddedReleases)
	return out
}

// parseChangelog extracts Jvideo's own version sections (`## [X.Y.Z]`) from
// CHANGELOG.md and stops before upstream MyDouyin history sections.
func parseChangelog(markdown string) []changelogRelease {
	var releases []changelogRelease
	var cur *changelogRelease

	for _, rawLine := range strings.Split(strings.ReplaceAll(markdown, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(rawLine)
		if strings.HasPrefix(line, "## ") {
			heading := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			if strings.HasPrefix(heading, "[") && strings.HasSuffix(heading, "]") {
				verRaw := strings.TrimSpace(heading[1 : len(heading)-1])
				if v, ok := parseSemver(verRaw); ok {
					releases = append(releases, changelogRelease{Version: v.String()})
					cur = &releases[len(releases)-1]
					continue
				}
			}
			// Stop at non-version H2 headings such as "## 上游 MyDouyin 历史记录".
			if len(releases) > 0 {
				break
			}
			cur = nil
			continue
		}
		if cur == nil || line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if isBulletLine(line) {
			if item, ok := parseReleaseNoteItem(line); ok {
				cur.Items = append(cur.Items, item)
			}
			continue
		}
		if len(cur.Items) == 0 {
			intro := cleanInlineMarkdown(line)
			if intro != "" {
				if cur.Intro != "" {
					cur.Intro += "\n"
				}
				cur.Intro += intro
			}
		}
	}
	return releases
}

func isBulletLine(s string) bool {
	return strings.HasPrefix(s, "- ") || strings.HasPrefix(s, "* ") || strings.HasPrefix(s, "• ")
}

func cleanInlineMarkdown(s string) string {
	s = reMarkdownLink.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	return strings.TrimSpace(s)
}

func parseReleaseNoteItem(rawLine string) (releaseNoteItem, bool) {
	s := strings.TrimSpace(rawLine)
	if s == "" || strings.HasPrefix(s, "#") {
		return releaseNoteItem{}, false
	}
	switch {
	case strings.HasPrefix(s, "- "):
		s = strings.TrimSpace(s[2:])
	case strings.HasPrefix(s, "* "):
		s = strings.TrimSpace(s[2:])
	case strings.HasPrefix(s, "• "):
		s = strings.TrimSpace(strings.TrimPrefix(s, "• "))
	default:
		s = strings.TrimSpace(strings.TrimLeft(s, "-• "))
	}
	if s == "" {
		return releaseNoteItem{}, false
	}

	if strings.HasPrefix(s, "**") {
		if end := strings.Index(s[2:], "**"); end > 0 {
			lead := cleanInlineMarkdown(s[2 : 2+end])
			rest := strings.TrimSpace(s[2+end+2:])
			rest = strings.TrimLeft(rest, "：:。.—- ")
			rest = cleanInlineMarkdown(rest)
			if lead != "" && rest != "" {
				return releaseNoteItem{Lead: lead, Text: rest}, true
			}
			if lead != "" {
				return releaseNoteItem{Text: lead}, true
			}
		}
	}

	cleaned := cleanInlineMarkdown(s)
	if cleaned == "" {
		return releaseNoteItem{}, false
	}
	return releaseNoteItem{Text: cleaned}, true
}

func parseReleaseNoteItems(raw string) []releaseNoteItem {
	var out []releaseNoteItem
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if item, ok := parseReleaseNoteItem(line); ok {
			out = append(out, item)
		}
	}
	return out
}

func parseReleaseNotes(raw string) []string {
	items := parseReleaseNoteItems(raw)
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, it := range items {
		if it.Lead != "" {
			out = append(out, it.Lead+"："+it.Text)
		} else {
			out = append(out, it.Text)
		}
	}
	return out
}

func renderReleaseNoteItems(c *ui.Context, items []releaseNoteItem) {
	for i, item := range items {
		ui.Row(c.Key(i)).Gap(8).AlignItems(ui.Start).Children(func() {
			ui.Box(c).Size(5, 5).Radius(3).Background(pal.accent).Margin(6, 0, 0, 0)
			if item.Lead != "" {
				ui.Column(c).Gap(2).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, tl(item.Lead)).FontSize(12.5).FontWeight(600).TextColor(pal.strong)
					ui.Text(c, tl(item.Text)).FontSize(12.5).TextColor(pal.text)
				})
			} else {
				ui.Text(c, tl(item.Text)).FontSize(12.5).TextColor(pal.text).Grow(1).Shrink(1).MinWidth(0)
			}
		})
	}
}
