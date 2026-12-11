package app

func init() {
	entries := map[string]string{
		"默认":   "Default",
		"界面字体": "Interface font",
		"优化文字显示清晰度，支持选择常用字体或输入系统已安装的自定义字体": "Improve text clarity with curated presets or any installed system font",
		"界面字体选择":              "Interface font selector",
		"霞鹜文楷":                "LXGW WenKai",
		"思源黑体 / Noto Sans SC": "Noto Sans SC",
		"苹方 / PingFang SC":    "PingFang SC",
		"微软雅黑":                "Microsoft YaHei",
		"自定义字体":               "Custom font",
		"输入系统已安装的字体族名称，支持逗号分隔多个回退字体，留空恢复默认": "Enter an installed font family (comma-separated fallbacks supported); leave blank for default",
		"例如 Sarasa Gothic SC":                    "e.g. Sarasa Gothic SC",
		"自定义字体名称":                                "Custom font family",
		"界面字体已恢复默认":                              "Interface font reset to default",
		"界面字体已切换：%s":                             "Interface font changed: %s",
		"LXGW WenKai, 霞鹜文楷, LXGW WenKai Screen":  "LXGW WenKai, LXGW WenKai Screen",
		"Noto Sans SC, Source Han Sans SC, 思源黑体": "Noto Sans SC, Source Han Sans SC",
		"PingFang SC, 苹方-简, Hiragino Sans GB":    "PingFang SC, Hiragino Sans GB",
	}
	for zh, en := range entries {
		if _, exists := enText[zh]; !exists {
			enText[zh] = en
		}
	}
}
