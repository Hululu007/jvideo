package app

func init() {
	// Window opacity (#485)
	enText["调节主窗口与小窗透明度，也可按 %s 或右键置顶按钮"] = "Adjust main and mini window opacity; also available via %s or right-clicking the pin button"
	enText["未置顶时也应用透明度"] = "Apply opacity when not pinned"
	enText["未置顶时也应用透明度开关"] = "Apply opacity when not pinned switch"
	enText["关闭时只有置顶窗口和小窗变透明，快捷键调透明度会先置顶；开启后主窗口不置顶也按透明度显示"] = "Off: only a pinned window and the mini window turn see-through, and the opacity keys pin the window first; on: the main window uses the opacity even when not pinned"

	// Bili download quality picker, local playback & portable mode (#479)
	enText["跟随播放"] = "Follow Player"
	enText["1080P高码"] = "1080P High Bitrate"
	enText["选择画质与选项下载…"] = "Download with Quality & Options…"
	enText["下载视频"] = "Download Video"
	enText["立即下载"] = "Download Now"
	enText["本地文件不存在，可能已被移动或删除"] = "Local file not found; it may have been moved or deleted"
	enText["本地字幕"] = "Local Subtitles"
	enText["便携数据模式"] = "Portable Data Mode"
	enText["便携数据模式开关"] = "Portable Data Mode Switch"
	enText["开启后在程序旁的 data 文件夹存放配置与缓存，重启生效；系统钥匙串中的登录凭据不随之移动"] = "Store settings and cache in a data folder next to the app; takes effect after restart. Sign-ins kept in the system keychain stay there"
	enText["当前数据目录：%s（重启生效）"] = "Current data folder: %s (restart to apply changes)"
	enText["已开启，重启后将使用：%s"] = "Enabled; will use after restart: %s"
	enText["程序位于只读目录，请先将 Jvideo 移至可写文件夹后再开启便携模式"] = "App is in a read-only folder; move Jvideo to a writable folder before enabling portable mode"
	enText["无法创建便携数据目录：%s"] = "Failed to create portable data folder: %s"
	enText["无法写入便携模式标记：%s"] = "Failed to write portable mode flag: %s"
	enText["已开启便携数据模式，重启 Jvideo 后生效"] = "Portable data mode enabled; restart Jvideo to take effect"
	enText["无法关闭便携模式：%s"] = "Failed to disable portable mode: %s"
	enText["已关闭便携数据模式，重启 Jvideo 后恢复默认数据目录"] = "Portable data mode disabled; restart Jvideo to restore the default data folder"
}
