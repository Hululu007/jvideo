package app

// English text for the single-mode top bar's actions (#523).
func init() {
	entries := map[string]string{
		"确定退出 Jvideo？": "Quit Jvideo?",
	}
	for zh, en := range entries {
		if _, exists := enText[zh]; !exists {
			enText[zh] = en
		}
	}
}
