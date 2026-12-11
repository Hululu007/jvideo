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
		"例如 Sarasa Gothic SC":    "e.g. Sarasa Gothic SC",
		"自定义字体名称":                "Custom font family",
		"界面字体已恢复默认":              "Interface font reset to default",
		"界面字体已切换：%s":             "Interface font changed: %s",
		"系统未安装「%s」，已回退到系统默认字体":   "\"%s\" is not installed; fell back to the system font",
		"系统未找到字体「%s」，已回退到系统默认字体": "Font \"%s\" was not found on this system; fell back to the system font",
		"当前系统未安装所选字体，已回退到系统默认字体；安装字体并重启后即可生效":                                          "The selected font is not installed on this system (using system fallback); install it and restart to apply",
		"默认自动优先已安装的优选字体（当前：%s）；如需使用系统字体请选「跟随系统」":                                       "Default prefers installed curated fonts (active: %s); choose \"Follow system\" to use the OS font",
		"优化文字显示清晰度，当前已匹配系统字体：%s":                                                       "Improve text clarity (matched system font: %s)",
		"LXGW WenKai, 霞鹜文楷, LXGW WenKai Screen, LXGW WenKai GB, LXGW WenKai GB Screen": "LXGW WenKai, LXGW WenKai Screen, LXGW WenKai GB, LXGW WenKai GB Screen",
		"Noto Sans SC, Noto Sans CJK SC, Source Han Sans SC, Source Han Sans CN, 思源黑体": "Noto Sans SC, Noto Sans CJK SC, Source Han Sans SC, Source Han Sans CN",
		"PingFang SC, PingFang, PingFangSC, 苹方-简, Hiragino Sans GB":                    "PingFang SC, PingFang, PingFangSC, Hiragino Sans GB",
	}
	for zh, en := range entries {
		if _, exists := enText[zh]; !exists {
			enText[zh] = en
		}
	}
}
