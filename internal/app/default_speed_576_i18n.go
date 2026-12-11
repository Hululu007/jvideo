package app

// English text for 设置's per-mode 全局倍速 pickers (#576).
func init() {
	entries := map[string]string{
		"抖音全局倍速":    "Douyin default speed",
		"B 站全局倍速":   "Bilibili default speed",
		"记住上次":      "Remember last",
		"抖音全局倍速选择":  "Douyin default speed selector",
		"B 站全局倍速选择": "Bilibili default speed selector",
		"每条抖音视频起播时的默认倍速，临时调速仅对当前视频生效，直播保持原速":           "Default speed for every new Douyin video; temporary speed changes apply to the current video only, and live streams stay at 1x",
		"每条 B 站视频、分 P 与剧集起播时的默认倍速，临时调速仅对当前视频生效，直播保持原速": "Default speed for every new Bilibili video, part, and episode; temporary speed changes apply to the current video only, and live streams stay at 1x",
	}
	for zh, en := range entries {
		if _, exists := enText[zh]; !exists {
			enText[zh] = en
		}
	}
}
