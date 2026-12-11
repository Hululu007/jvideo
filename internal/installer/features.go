package installer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	FeatureDouyin  = "douyin"
	FeatureHongguo = "hongguo"
	FeatureBili    = "bilibili"
	FeatureNetease = "netease"
	FeatureFanqie  = "fanqie"

	ResourceWebView2 = "webview2"
	ResourceHEVC     = "hevc"
)

// ResourceRequirement describes an external OS runtime/codec component needed
// by the user's selected feature set on Windows.
type ResourceRequirement struct {
	ID       string
	Name     string
	Required bool     // true =必需 (feature cannot work properly without it), false = 推荐
	UsedBy   []string // canonical feature IDs among the selected set
	Reason   string
}

// ResourceInstallOutcome reports the installation result for one system component.
type ResourceInstallOutcome struct {
	ID        string
	Name      string
	Required  bool
	Installed bool
	Already   bool
	Err       string
}

// RequiredResources returns the external system components required or
// recommended by selectedModes, in canonical installation order.
func RequiredResources(selectedModes []string) []ResourceRequirement {
	norm := NormalizeFeatureIDs(selectedModes)
	if len(norm) == 0 {
		norm = AllFeatureIDs()
	}
	var out []ResourceRequirement
	if slices.Contains(norm, FeatureDouyin) {
		out = append(out, ResourceRequirement{
			ID:       ResourceWebView2,
			Name:     "WebView2 运行时",
			Required: true,
			UsedBy:   []string{FeatureDouyin},
			Reason:   "抖音登录与互动必需",
		})
	}
	var hevcUsers []string
	hasHongguo := slices.Contains(norm, FeatureHongguo)
	for _, id := range []string{FeatureHongguo, FeatureDouyin, FeatureBili} {
		if slices.Contains(norm, id) {
			hevcUsers = append(hevcUsers, id)
		}
	}
	if len(hevcUsers) > 0 {
		reason := "高清 1080P/4K 硬解推荐"
		if hasHongguo {
			if len(hevcUsers) == 1 {
				reason = "红果短剧播放必需"
			} else {
				reason = "红果短剧播放必需，抖音/B站高清硬解"
			}
		}
		out = append(out, ResourceRequirement{
			ID:       ResourceHEVC,
			Name:     "HEVC 视频扩展",
			Required: hasHongguo,
			UsedBy:   hevcUsers,
			Reason:   reason,
		})
	}
	return out
}

// FeatureInfo describes one user-selectable platform module in Jvideo.
type FeatureInfo struct {
	ID      string
	Name    string
	Summary string
}

// AllFeatures lists the selectable Jvideo platform modules in canonical order.
var AllFeatures = []FeatureInfo{
	{ID: FeatureDouyin, Name: "抖音", Summary: "短视频、直播与弹幕"},
	{ID: FeatureHongguo, Name: "红果短剧", Summary: "免费短剧与漫剧追剧"},
	{ID: FeatureBili, Name: "哔哩哔哩", Summary: "视频、番剧、直播与弹幕"},
	{ID: FeatureNetease, Name: "网易云音乐", Summary: "歌单、排行与双语歌词"},
	{ID: FeatureFanqie, Name: "番茄小说", Summary: "免费小说、书架与听书"},
}

// AllFeatureIDs returns a fresh slice of all feature IDs in canonical order.
func AllFeatureIDs() []string {
	return []string{FeatureDouyin, FeatureHongguo, FeatureBili, FeatureNetease, FeatureFanqie}
}

// CanonicalFeatureID maps known aliases (such as "bili" or "ncm") to their
// canonical feature ID, returning "" for unrecognized strings.
func CanonicalFeatureID(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case FeatureDouyin, "dy":
		return FeatureDouyin
	case FeatureHongguo, "hg":
		return FeatureHongguo
	case FeatureBili, "bili":
		return FeatureBili
	case FeatureNetease, "ncm", "music":
		return FeatureNetease
	case FeatureFanqie, "fq", "novel":
		return FeatureFanqie
	default:
		return ""
	}
}

// FeatureName returns the Chinese display name for a canonical feature ID.
func FeatureName(id string) string {
	canon := CanonicalFeatureID(id)
	for _, f := range AllFeatures {
		if f.ID == canon {
			return f.Name
		}
	}
	return id
}

// NormalizeFeatureIDs deduplicates and orders feature IDs canonically.
// Unrecognized entries are ignored. Returns nil if no valid IDs remain.
func NormalizeFeatureIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(ids))
	for _, raw := range ids {
		if id := CanonicalFeatureID(raw); id != "" {
			seen[id] = true
		}
	}
	if len(seen) == 0 {
		return nil
	}
	out := make([]string, 0, len(seen))
	for _, f := range AllFeatures {
		if seen[f.ID] {
			out = append(out, f.ID)
		}
	}
	return out
}

// ParseFeatureList parses a comma/semicolon-separated list of feature IDs
// (for example from CLI flags such as --modes=bilibili,netease).
func ParseFeatureList(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' '
	})
	return NormalizeFeatureIDs(fields)
}

// FormatFeatureNames formats canonical feature IDs as a natural Chinese list
// (e.g. "抖音与哔哩哔哩" or "抖音、红果短剧与哔哩哔哩").
func FormatFeatureNames(ids []string) string {
	norm := NormalizeFeatureIDs(ids)
	if len(norm) == 0 {
		norm = AllFeatureIDs()
	}
	names := make([]string, len(norm))
	for i, id := range norm {
		names[i] = FeatureName(id)
	}
	switch len(names) {
	case 1:
		return names[0]
	case 2:
		return names[0] + "与" + names[1]
	default:
		return strings.Join(names[:len(names)-1], "、") + "与" + names[len(names)-1]
	}
}

// UserSettingsPath returns the per-user Jvideo settings.json path shared with
// the main application.
func UserSettingsPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return ""
	}
	return filepath.Join(dir, AppName, "settings.json")
}

// ReadEnabledModes reads the saved enabledModes field from settingsPath.
// It returns (modes, true) when settingsPath contains a non-empty valid list,
// or (nil, false) if the file does not exist or has no explicit selection yet.
func ReadEnabledModes(settingsPath string) ([]string, bool) {
	if strings.TrimSpace(settingsPath) == "" {
		return nil, false
	}
	raw, err := os.ReadFile(settingsPath)
	if err != nil {
		return nil, false
	}
	var doc struct {
		EnabledModes []string `json:"enabledModes"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, false
	}
	norm := NormalizeFeatureIDs(doc.EnabledModes)
	if len(norm) == 0 {
		return nil, false
	}
	return norm, true
}

// NewInstallDanmakuFormat is the 弹幕保存格式 of a new install: ASS + XML.
const NewInstallDanmakuFormat = "both"

// WriteEnabledModes merges enabledModes into settingsPath atomically while
// preserving all other existing user preferences. If the saved startup mode is
// empty or no longer enabled, it is updated to the first enabled mode so Jvideo
// opens directly into a selected feature.
func WriteEnabledModes(settingsPath string, modes []string) error {
	if strings.TrimSpace(settingsPath) == "" {
		return nil
	}
	norm := NormalizeFeatureIDs(modes)
	if len(norm) == 0 {
		return fmt.Errorf("至少需要选择一个功能模块")
	}

	doc := map[string]any{}
	fresh := true
	if raw, err := os.ReadFile(settingsPath); err == nil && len(bytesTrimSpace(raw)) > 0 {
		fresh = false
		// Preserve existing fields when valid JSON; fall back cleanly if corrupt.
		_ = json.Unmarshal(raw, &doc)
	}
	doc["enabledModes"] = norm
	if fresh {
		// A settings file Jvideo finds on its first start is read as an
		// upgrade, whose missing 弹幕保存格式 keeps the old XML-only
		// downloads. The installer writes the first file of a new install,
		// so it states the new-install default, ASS + XML, itself.
		doc["downloadDanmakuFormat"] = NewInstallDanmakuFormat
	}

	curMode, _ := doc["mode"].(string)
	curCanon := CanonicalFeatureID(curMode)
	if curCanon == "" || !slices.Contains(norm, curCanon) {
		doc["mode"] = norm[0]
	}

	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(settingsPath), 0o755); err != nil {
		return err
	}
	tmp := settingsPath + ".tmp"
	if err := os.WriteFile(tmp, encoded, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, settingsPath); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func bytesTrimSpace(b []byte) []byte {
	return []byte(strings.TrimSpace(string(b)))
}
