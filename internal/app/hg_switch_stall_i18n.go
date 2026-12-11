package app

// Register English for the Hongguo stuck-episode-switch notice without
// modifying i18n_en.go.
func init() {
	entries := map[string]string{
		"本集加载较慢，画面还没出来":     "This episode is slow to load; no picture yet",
		"第 %d 集加载较慢，画面还没出来": "Episode %d is slow to load; no picture yet",
		"重新加载正在播放的这一集":      "Reload the episode playing",
		"可以重试，或从右侧选集换一集":    "Retry, or pick another episode on the right",
	}
	for zh, en := range entries {
		if _, exists := enText[zh]; !exists {
			enText[zh] = en
		}
	}
}
