# Jvideo

基于 [margbug01/MyDouyin](https://github.com/margbug01/MyDouyin) 精简与定制的个人原生三合一视频桌面客户端（macOS / Windows）。

使用 Go + [MyGo](https://github.com/egoist/mygo) 构建，无 Electron、无安卓模拟器，原生硬件解码。

## 内置模式

点击左上角品牌切换按钮或使用快捷键切换，**启动时自动恢复上次退出前的模式**（首次启动默认进入抖音）：

| 快捷键 | 模式 | 能力概览 |
| --- | --- | --- |
| `⌘1` / `Ctrl+1` | **抖音** (`Jvideo · 抖音`) | 引力场首页、精选/推荐/关注/朋友/直播/短剧、原生硬解、弹幕、评论与带图回复、私信通知 |
| `⌘2` / `Ctrl+2` | **红果短剧** (`Jvideo · 红果`) | 免登录看免费短剧与漫剧、双星引力场、流式 CENC 解密、弹幕评论与本地追剧续播 |
| `⌘3` / `Ctrl+3` | **哔哩哔哩** (`Jvideo · B站`) | 首页/动态/热门/排行榜/番剧/直播、DASH→HLS 硬解、分段弹幕、AI 字幕、扫码登录 |

## 相对上游的主要定制

- **彻底精简模式**：移除 TikTok、YouTube、人人视频、MyTV（TVBox）及仅由海外/影视模式使用的代理、SABR、MKV、广告过滤代码与资源。
- **独立品牌与配置隔离**：应用名改为 `Jvideo`（Bundle ID：`dev.deepfry.jvideo`），独立配置文件与缓存目录（macOS 位于 `~/Library/Application Support/Jvideo` 与 `~/Library/Caches/Jvideo`，Windows 位于 `%APPDATA%\Jvideo`）。
- **断开上游热更新**：移除 `mygo.json` 中的上游 Cloudflare R2 更新源，不再请求上游更新服务，避免误覆盖个人定制版本。
- **启动模式记忆**：自动记住上次退出/切换时的模式，首次启动默认进入抖音。

## 开发与构建

环境要求：**Go 1.27.3+**

```sh
# 开发运行
go run .

# 运行内部包单元测试
go test ./internal/...
```

### 打包发布（macOS + Windows）

```sh
# 在 macOS 上打包 Apple Silicon + Intel + Windows 便携包
./scripts/build-release.sh --platform darwin/arm64,darwin/amd64,windows/amd64 -skip-installer

# 如本机已安装 makensis（brew install makensis），可不加 -skip-installer 同时生成 Windows NSIS 安装程序
./scripts/build-release.sh

# 在 Windows (PowerShell 7) 上本地构建
./scripts/build-windows.ps1
```

构建产物输出在 `build.noindex/release-*`（默认保留最新 1 份，可用 `./scripts/build-release.sh --prune-only --keep 0` 清理）。

## 致谢与开源许可

本项目衍生自开源项目 [margbug01/MyDouyin](https://github.com/margbug01/MyDouyin)，沿用 [Apache License 2.0](LICENSE)。
