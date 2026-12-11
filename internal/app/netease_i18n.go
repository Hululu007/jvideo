package app

// English translations for NetEase Cloud Music strings added in netease_polish.
func init() {
	for zh, en := range map[string]string{
		"该歌曲暂无可用音源（可能需要网易云会员或版权受限）": "No playable audio source (may require NetEase VIP or be region-restricted)",
		"「%s」无法播放，已自动跳至下一首：%s":        "Couldn't play \"%s\", skipped to next: %s",
		"当前歌曲无法播放，已自动跳至下一首：%s":        "Couldn't play current track, skipped to next: %s",
		"连续 %d 首歌曲无法播放，已停止：%s":        "Stopped after %d consecutive unplayable tracks: %s",
		"加载更多失败：%s":                   "Failed to load more: %s",
		"已加载 %d / %d 首":               "Loaded %d / %d tracks",
		"共 %d 首歌曲":                    "%d tracks total",
	} {
		if _, exists := enText[zh]; !exists {
			enText[zh] = en
		}
	}
}
