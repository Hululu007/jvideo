package app

// ASS danmaku sidecars and the XML-to-ASS batch converter (#473).
func init() {
	enText["同时保存可用的 .srt 字幕与 .ass / .xml 弹幕到视频同目录，获取失败不影响视频下载"] = "Saves available .srt subtitles and .ass / .xml danmaku beside the video (best-effort; never fails video download)"
	enText["弹幕保存格式"] = "Danmaku export format"
	enText["ASS 可被 PotPlayer / MPV / VLC / Jellyfin / Emby 自动加载，XML 供内置离线播放与归档工具使用"] = "ASS auto-loads in PotPlayer / MPV / VLC / Jellyfin / Emby; XML is for built-in offline playback and archival tools"
	enText["弹幕保存格式选择"] = "Danmaku export format selection"
	enText["仅 ASS"] = "ASS only"
	enText["仅 XML"] = "XML only"
	enText["批量转换已有弹幕"] = "Batch convert existing danmaku"
	enText["将当前下载目录中已有的 .xml 弹幕批量转换为 .ass，已存在同名 .ass 时自动跳过"] = "Convert existing .xml danmaku files in the download folder to .ass (skips files that already have .ass)"
	enText["转换 XML 为 ASS"] = "Convert XML to ASS"
	enText["转换中…"] = "Converting…"
	enText["弹幕转换失败：%s"] = "Failed to convert danmaku: %s"
	enText["已将 %d 个 XML 弹幕转换为 ASS（跳过 %d 个已存在）"] = "Converted %d XML danmaku files to ASS (%d already existed, skipped)"
	enText["已将 %d 个 XML 弹幕转换为 ASS"] = "Converted %d XML danmaku files to ASS"
	enText["当前下载目录的 %d 个 XML 弹幕均已有对应 ASS"] = "All %d XML danmaku files in the download folder already have ASS files"
	enText["当前下载目录没有待转换的 XML 弹幕"] = "No XML danmaku files to convert in the download folder"
}
