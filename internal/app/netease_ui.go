package app

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/netease"
)

const (
	neteaseMaxContentW = 1440
	neteasePlayerBarH  = 78
	neteaseCardGap     = 18
)

var (
	iconMusicNote = strokeIcon(`<path d="M9 18V5l12-2v13"/><circle cx="6" cy="18" r="3"/><circle cx="18" cy="16" r="3"/>`)
	iconPlaylist  = strokeIcon(`<path d="M4 6h16"/><path d="M4 12h12"/><path d="M4 18h8"/><circle cx="18" cy="17" r="2.5"/><path d="M20.5 17V11"/>`)
	iconPrevTrack = fillIcon(`<rect x="5" y="5" width="2.5" height="14" rx="1"/><path d="M18.5 5.4v13.2c0 .7-.8 1.2-1.4.8L8.4 12.8c-.5-.4-.5-1.2 0-1.6l8.7-6.6c.6-.4 1.4 0 1.4.8z"/>`)
	iconNextTrack = fillIcon(`<rect x="16.5" y="5" width="2.5" height="14" rx="1"/><path d="M5.5 5.4v13.2c0 .7.8 1.2 1.4.8l8.7-6.6c.5-.4.5-1.2 0-1.6L6.9 4.6c-.6-.4-1.4 0-1.4.8z"/>`)
	iconRepeat    = strokeIcon(`<path d="m17 2 4 4-4 4"/><path d="M3 11v-1a4 4 0 0 1 4-4h14"/><path d="m7 22-4-4 4-4"/><path d="M21 13v1a4 4 0 0 1-4 4H3"/>`)
	iconRepeatOne = strokeIcon(`<path d="m17 2 4 4-4 4"/><path d="M3 11v-1a4 4 0 0 1 4-4h14"/><path d="m7 22-4-4 4-4"/><path d="M21 13v1a4 4 0 0 1-4 4H3"/><path d="M12 9v6"/>`)
	iconShuffle   = strokeIcon(`<path d="M16 3h5v5"/><path d="M4 20 21 3"/><path d="M21 16v5h-5"/><path d="M15 15l6 6"/><path d="M4 4l5 5"/>`)
	iconQueue     = strokeIcon(`<path d="M4 6h16"/><path d="M4 12h16"/><path d="M4 18h10"/><path d="m17 16 3 2-3 2z"/>`)
	iconTrash     = strokeIcon(`<path d="M3 6h18"/><path d="M8 6V4h8v2"/><path d="M6 6l1 14h10l1-14"/>`)
)

func neteasePageInset(winW float32) float32 {
	avail := winW - contentLeft
	if avail > neteaseMaxContentW+40 {
		return (avail - neteaseMaxContentW) / 2
	}
	return 18
}

// neteaseView renders the NetEase Cloud Music mode: floating glass left dock,
// top bar with search, browse/playlist/chart/mine pages, persistent bottom
// audio player bar, full synced lyrics overlay, and slide-over play queue.
func (a *app) neteaseView(c *ui.Context) {
	n := a.ensureNetease()
	if n.img != nil {
		defer n.img.sweep()
	}
	a.neteaseEnsureActiveLoaded()

	_, winH := c.Size()
	ui.Box(c.Key("netease-root")).Fill().Background(pal.bg).Children(func() {
		a.neteaseDock(c, n, winH)
		a.topRight(c)
		ui.Column(c.Key("netease-shell")).Fill().Children(func() {
			a.neteaseTopBar(c, n)
			ui.Column(c.Key("netease-main-body")).Grow(1).MinHeight(0).PaddingStart(contentLeft).Children(func() {
				if top := n.top(); top != nil {
					switch top.kind {
					case neteasePageSearch:
						a.neteaseSearchView(c, n, top)
					case neteasePagePlaylist, neteasePageDaily:
						a.neteasePlaylistDetailView(c, n, top)
					}
				} else {
					switch n.root {
					case neteaseRootPlaylists:
						a.neteasePlaylistsView(c, n)
					case neteaseRootToplists:
						a.neteaseToplistsView(c, n)
					case neteaseRootMine:
						a.neteaseMineView(c, n)
					default:
						a.neteaseDiscoverView(c, n)
					}
				}
			})
			a.neteasePlayerBar(c, n)
		})

		if n.lyricsOpen && n.player != nil && n.player.current != nil {
			a.neteaseLyricsOverlay(c, n)
		}
		if n.queueOpen {
			a.neteaseQueueDrawer(c, n)
		}
	})
}

func (a *app) neteaseDock(c *ui.Context, n *neteaseApp, winH float32) {
	type dockItem struct {
		key   string
		icon  *ui.SVG
		label string
		root  neteaseRootKind
	}
	items := []dockItem{
		{key: "discover", icon: iconCompass, label: "发现", root: neteaseRootDiscover},
		{key: "playlists", icon: iconPlaylist, label: "歌单", root: neteaseRootPlaylists},
		{key: "toplists", icon: iconTrend, label: "排行榜", root: neteaseRootToplists},
		{key: "mine", icon: iconUser, label: "我的", root: neteaseRootMine},
	}

	const dockItemH = float32(42)
	estH := float32(16) + float32(len(items))*(dockItemH+5) + dockItemH + 5 + 9
	usableH := max(200, winH-neteasePlayerBarH)
	dock := ui.Column(c.Key("netease-dock")).Absolute().Left(dockLeft).Top(max(66, (usableH-estH)/2)).
		Padding(8, 7).Gap(5).Radius(22).Clip().AlignItems(ui.Stretch).
		Background(pal.dockTint).Border(1, pal.dockBorder).
		InsetShadow(0, 1, 0, 0, pal.dockInset).Shadow(0, 16, 38, -8, pal.dockShadow).ZIndex(35)
	progress := dock.AnimateTo("expand", onOff(dock.Hovered(), float32(1), 0), ui.Snappy)
	progress = min(max(progress, 0), 1)
	labelAlpha := min(max((progress-0.2)/0.8, 0), 1)
	dock.Width(dockCollapsedW + (dockExpandedW-dockCollapsedW)*progress)

	dock.Children(func() {
		if dockRow(c, "netease-dock:hist", iconHistory, "历史", a.hubUI.open, pal.accent, labelAlpha) {
			a.openHubHistory()
		}
		ui.Box(c.Key("netease-div-hist")).Height(1).Margin(2, 10).Background(pal.hairline)
		for _, it := range items {
			on := len(n.stack) == 0 && n.root == it.root && !n.lyricsOpen
			btn := ui.ButtonBase(c.Key("netease-dock:" + it.key)).Row().Height(dockItemH).PaddingX(11).
				Gap(10).Radius(14).AlignItems(ui.Center).Justify(ui.Start).FocusRing(false).Label(it.label)
			bg, color := ui.Transparent, pal.muted
			switch {
			case on:
				bg, color = pal.dockActiveBg, pal.accent
			case btn.Hovered():
				bg, color = pal.dockHoverBg, pal.text
			}
			btn.Background(btn.AnimateColor("bg", bg, ui.Animation{Duration: 140 * time.Millisecond, Oklab: true}))
			iconScale := float32(1)
			switch {
			case btn.Pressed():
				iconScale = 0.9
			case btn.Hovered():
				iconScale = 1.1
			}
			btn.Children(func() {
				ui.Icon(c, it.icon).Size(22, 22).TextColor(color).AnimatePose(ui.Pose{Scale: iconScale}, ui.Snappy)
				if labelAlpha > 0.01 {
					ui.Text(c, it.label).FontSize(13.5).FontWeight(onOff(on, 600, 500)).
						TextColor(color).SingleLine().Opacity(labelAlpha).
						AnimatePose(ui.Pose{X: (1 - labelAlpha) * -6}, ui.Snappy)
				}
			})
			if btn.Clicked() {
				a.neteaseSelectRoot(it.root)
			}
		}
	})
}

func (a *app) neteaseTopBar(c *ui.Context, n *neteaseApp) {
	ui.Row(c.Key("netease-topbar")).Height(topBarHeight).Padding(0, 8, 0, brandBarLeft()).Gap(4).AlignItems(ui.Center).DragWindow().Children(func() {
		a.topLeft(c, "netease-top-left", func() {
			if top := n.top(); top != nil {
				if iconButton(c.Key("netease-back"), iconBack, 18, pal.muted, "返回").Clicked() {
					a.neteasePop()
				}
				ui.Text(c, top.title).FontSize(15).FontWeight(600).TextColor(pal.text).SingleLine().Shrink(1).MinWidth(0).MaxWidth(240)
			} else {
				a.brandSwitcher(c)
			}
		})

		left, fieldW := a.searchField(c)
		focused := c.Focused(n.searchBox)
		field := ui.Row(c.Key("netease-search-field")).Absolute().Top(10).Left(left).Width(fieldW).Height(36).
			Radius(10).Padding(0, 4, 0, 14).Gap(6).AlignItems(ui.Center).
			Background(onOff(focused, pal.searchFocus, pal.searchTint)).
			Border(1, onOff(focused, pal.focusBorder, pal.searchBorder)).
			Shadow(0, 6, 18, -8, pal.searchShadow)
		n.searchFieldEl = field
		field.Children(func() {
			in := ui.TextInputBase(c.Key("netease-search"), &a.query).Bind(&n.searchBox).Grow(1).MinWidth(0).
				Placeholder("搜索歌曲、歌手、专辑或歌单").FontSize(13.5).Label("搜索")
			if in.Submitted() {
				a.neteaseSearch(a.query)
			} else if in.Changed() {
				a.neteaseSuggest()
			}
			if a.query != "" {
				if iconButton(c.Key("netease-search-clear"), iconClose, 12, pal.muted, "清空搜索").Clicked() {
					a.query = ""
					n.sugs, n.sugFor = nil, ""
				}
			}
			ui.Box(c).Width(1).Height(16).Background(pal.hairline)
			goBtn := ui.ButtonBase(c.Key("netease-go")).Height(30).PaddingX(12).Gap(5).Radius(7).
				AlignItems(ui.Center).FocusRing(false).Label("搜索按钮")
			if goBtn.Hovered() {
				goBtn.Background(pal.hover)
			}
			goBtn.Children(func() {
				ui.Icon(c, iconSearch).Size(14, 14).TextColor(onOff(goBtn.Hovered(), pal.accent, pal.text))
				if fieldW >= searchIconW {
					ui.Text(c, "搜索").FontSize(13).FontWeight(600).TextColor(onOff(goBtn.Hovered(), pal.accent, pal.text)).SingleLine()
				}
			})
			if goBtn.Clicked() {
				a.neteaseSearch(a.query)
			}
		})
	})
}

func (a *app) neteaseSearchList(c *ui.Context) {
	n := a.netease
	if n == nil {
		return
	}
	q := strings.TrimSpace(a.query)
	left, width := a.searchField(c)
	top := float32(topBarHeight - 4)
	if n.searchFieldEl.Valid() {
		if r := n.searchFieldEl.Bounds(); r.W > 100 {
			left, width, top = r.X, r.W, r.Y+r.H+4
		}
	}

	if q != "" {
		var words []string
		if q == n.sugFor {
			words = n.sugs[:min(10, len(n.sugs))]
		}
		if len(words) == 0 && a.hub == nil {
			return
		}
		ui.Column(c.Key("netease-sug-list")).Absolute().Top(top).Left(left).Width(width).Padding(8, 6).Radius(10).
			Background(pal.popover).Border(1, pal.popoverBd).Shadow(0, 10, 30, -6, pal.cardShadow).ZIndex(60).Children(func() {
			a.hubSearchRows(c, q, func(w string) {
				a.query = w
				a.neteaseSearch(w)
			})
			for _, w := range words {
				word := w
				row := ui.Row(c.Key("nsug:" + word)).Height(34).PaddingX(10).Gap(10).Radius(6).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(word)
				row.HandleInput(func(ev ui.InputEvent) bool {
					if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
						a.query = word
						a.neteaseSearch(word)
						return true
					}
					return false
				})
				if row.Hovered() {
					row.Background(pal.hover)
				}
				row.Children(func() {
					ui.Icon(c, iconSearch).Size(13, 13).TextColor(pal.faint)
					ui.Text(c, word).FontSize(13.5).TextColor(pal.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
				})
			}
		})
		return
	}

	hasRecent := a.hub != nil && len(a.hub.Searches(1)) > 0
	if len(n.hot) == 0 && !hasRecent {
		return
	}
	ui.Column(c.Key("netease-hot-list")).Absolute().Top(top).Left(left).Width(width).Padding(10, 8).Gap(4).Radius(10).
		Background(pal.popover).Border(1, pal.popoverBd).Shadow(0, 10, 30, -6, pal.cardShadow).ZIndex(60).Children(func() {
		a.hubSearchRows(c, "", func(w string) {
			a.query = w
			a.neteaseSearch(w)
		})
		if len(n.hot) > 0 {
			ui.Text(c, "网易云热搜榜").FontSize(12).FontWeight(600).TextColor(pal.faint).Margin(0, 8, 4, 8)
		}
		for i, hw := range n.hot[:min(10, len(n.hot))] {
			kw := hw.Keyword
			row := ui.Row(c.Key(fmt.Sprintf("nhot:%d:%s", i, kw))).Height(32).PaddingX(8).Gap(10).Radius(6).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(kw)
			if row.Hovered() {
				row.Background(pal.hover)
			}
			row.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 {
					a.query = kw
					a.neteaseSearch(kw)
					return true
				}
				return false
			})
			row.Children(func() {
				col := pal.faint
				if i < 3 {
					col = pal.accent
				}
				ui.Text(c, fmt.Sprintf("%d", i+1)).FontSize(12.5).FontWeight(700).TextColor(col).Width(18)
				ui.Text(c, kw).FontSize(13.5).TextColor(pal.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
			})
		}
	})
}

func (a *app) neteaseCover(c *ui.Context, n *neteaseApp, rawURL string, w, h, radius float32) {
	box := ui.Box(c).Size(w, h).Radius(radius).Clip().Background(pal.well).Center()
	edge := thumbEdge
	switch dim := max(w, h); {
	case dim <= 64:
		edge = avatarEdge
	case dim > 160:
		edge = coverEdge
	}
	box.Children(func() {
		if rawURL != "" && n != nil && n.img != nil {
			if bmp := n.img.getSized(rawURL, edge); bmp != nil {
				ui.Image(c, bmp).Size(w, h).Fit(ui.Cover)
				return
			}
		}
		ui.Icon(c, iconMusicNote).Size(min(w, h)*0.42, min(w, h)*0.42).TextColor(pal.faint)
	})
}

func (a *app) neteaseErrorBanner(c *ui.Context, key, msg string, onRetry func()) {
	if msg == "" {
		return
	}
	ui.Row(c.Key("netease-err:"+key)).Padding(14, 16).Gap(12).Radius(10).AlignItems(ui.Center).
		Background(pal.raised).Border(1, pal.accent.Alpha(0.32)).Children(func() {
		ui.Text(c, msg).FontSize(13).TextColor(pal.text).MaxLines(2).Grow(1).Shrink(1).MinWidth(0)
		if ui.Button(c.Key("netease-retry:"+key), "重试").Clicked() && onRetry != nil {
			onRetry()
		}
	})
}

func (a *app) neteasePlaylistCard(c *ui.Context, n *neteaseApp, key string, pl netease.Playlist, cardW float32) {
	card := ui.ButtonBase(c.Key(key)).Column().Width(cardW).Gap(8).Radius(12).AlignItems(ui.Stretch).FocusRing(false).Label(pl.Name)
	card.Children(func() {
		ui.Box(c).Size(cardW, cardW).Radius(12).Clip().Background(pal.well).
			Border(1, onOff(card.Hovered(), pal.cardHoverBd, pal.cardBorder)).Children(func() {
			if pl.CoverURL != "" && n.img != nil {
				if bmp := n.img.getSized(pl.CoverURL, coverEdge); bmp != nil {
					ui.Image(c, bmp).Size(cardW, cardW).Fit(ui.Cover)
				} else {
					ui.Box(c).Fill().Center().Children(func() {
						ui.Icon(c, iconMusicNote).Size(34, 34).TextColor(pal.faint)
					})
				}
			} else {
				ui.Box(c).Fill().Center().Children(func() {
					ui.Icon(c, iconMusicNote).Size(34, 34).TextColor(pal.faint)
				})
			}
			if cnt := neteaseFormatCount(pl.PlayCount); cnt != "" {
				ui.Row(c).Absolute().Top(8).Right(8).Height(20).PaddingX(7).Gap(3).Radius(10).
					AlignItems(ui.Center).Background(ui.RGBA(0, 0, 0, 0.52)).Children(func() {
					ui.Icon(c, iconPlay).Size(9, 9).TextColor(white)
					ui.Text(c, cnt).FontSize(10.5).FontWeight(600).TextColor(white).SingleLine()
				})
			}
			if card.Hovered() {
				ui.Box(c).Absolute().Right(10).Bottom(10).Size(36, 36).Radius(18).
					Background(pal.accent).Center().Shadow(0, 6, 16, -2, ui.RGBA(0, 0, 0, 0.45)).Children(func() {
					ui.Icon(c, iconPlay).Size(15, 15).TextColor(white)
				})
			}
		})
		ui.Text(c, pl.Name).FontSize(13).FontWeight(500).TextColor(onOff(card.Hovered(), pal.strong, pal.text)).MaxLines(2)
	})
	if card.Clicked() {
		a.neteaseOpenPlaylist(pl)
	}
}

func neteaseGridCols(winW, inset float32) (cols int, cardW float32) {
	avail := winW - contentLeft - inset*2 - barGutter
	if avail < 300 {
		avail = 300
	}
	cols = int((avail + neteaseCardGap) / (172 + neteaseCardGap))
	cols = max(3, min(6, cols))
	cardW = (avail - float32(cols-1)*neteaseCardGap) / float32(cols)
	return cols, cardW
}

// neteaseDiscoverView renders 发现: optional daily recommend banner, recommended
// playlists grid, and new songs list.
func (a *app) neteaseDiscoverView(c *ui.Context, n *neteaseApp) {
	winW, _ := c.Size()
	inset := neteasePageInset(winW)
	cols, cardW := neteaseGridCols(winW, inset)

	plRows := (len(n.discoverPlaylists) + cols - 1) / cols
	songRows := (len(n.discoverNewSongs) + 1) / 2
	// Row 0: header + daily banner; 1..plRows: playlist rows; plRows+1: new songs header; rest: new songs rows.
	totalRows := 1 + plRows
	if len(n.discoverNewSongs) > 0 {
		totalRows += 1 + songRows
	}
	if n.discoverLoading && !n.discoverLoaded {
		ui.Box(c.Key("netease-discover-loading")).Grow(1).Center().Children(func() {
			ui.Text(c, "正在加载网易云发现页…").FontSize(14).TextColor(pal.muted)
		})
		return
	}
	if n.discoverErr != "" && !n.discoverLoaded {
		ui.Column(c.Key("netease-discover-err")).Grow(1).Padding(24, inset+barGutter, 24, inset).Children(func() {
			a.neteaseErrorBanner(c, "discover", n.discoverErr, func() { a.neteaseFetchDiscover(true) })
		})
		return
	}

	ui.List(c.Key("netease-discover-list"), &n.discoverList, totalRows, func(row int) {
		switch {
		case row == 0:
			ui.Column(c.Key("nd-head")).Padding(10, inset+barGutter, 14, inset).Gap(14).Children(func() {
				// Hero daily recommend card
				hero := ui.ButtonBase(c.Key("nd-daily-hero")).Row().Height(84).Padding(14, 20).Gap(16).Radius(14).
					AlignItems(ui.Center).Background(pal.raised).
					Border(1, onOff(false, pal.cardHoverBd, pal.cardBorder)).FocusRing(false).Label("每日歌曲推荐")
				if hero.Hovered() {
					hero.Background(pal.hover).Border(1, pal.accent.Alpha(0.45))
				}
				hero.Children(func() {
					ui.Box(c).Size(52, 52).Radius(12).Background(pal.accent).Center().Children(func() {
						ui.Text(c, fmt.Sprintf("%d", time.Now().Day())).FontSize(22).FontWeight(800).TextColor(white)
					})
					ui.Column(c).Gap(4).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Text(c, "每日歌曲推荐").FontSize(16).FontWeight(700).TextColor(pal.strong).SingleLine()
						sub := "根据你的音乐口味生成，每天 6:00 更新"
						if !n.signedIn {
							sub = "登录网易云音乐账号，获取你的专属每日推荐歌单"
						}
						ui.Text(c, sub).FontSize(12.5).TextColor(pal.muted).SingleLine()
					})
					ui.Row(c).Height(32).PaddingX(14).Radius(16).AlignItems(ui.Center).Background(pal.accent.Alpha(0.14)).Children(func() {
						ui.Text(c, onOff(n.signedIn, "立即收听", "扫码登录")).FontSize(12.5).FontWeight(600).TextColor(pal.accent)
					})
				})
				if hero.Clicked() {
					a.neteaseOpenDailyRecommend()
				}

				ui.Row(c).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "推荐歌单").FontSize(17).FontWeight(700).TextColor(pal.strong).Grow(1)
					ref := ui.ButtonBase(c.Key("nd-refresh")).Row().Height(28).PaddingX(10).Gap(5).Radius(8).
						AlignItems(ui.Center).FocusRing(false).Label("换一批")
					if ref.Hovered() {
						ref.Background(pal.hover)
					}
					ref.Children(func() {
						ui.Icon(c, iconRefresh).Size(13, 13).TextColor(pal.muted)
						ui.Text(c, "刷新").FontSize(12.5).TextColor(pal.muted)
					})
					if ref.Clicked() {
						a.neteaseFetchDiscover(true)
					}
				})
			})
		case row <= plRows:
			start := (row - 1) * cols
			end := min(start+cols, len(n.discoverPlaylists))
			ui.Row(c.Key(fmt.Sprintf("nd-pl-row:%d", row))).Padding(0, inset+barGutter, 18, inset).Gap(neteaseCardGap).Children(func() {
				for i := start; i < end; i++ {
					pl := n.discoverPlaylists[i]
					a.neteasePlaylistCard(c, n, fmt.Sprintf("nd-pl:%d", pl.ID), pl, cardW)
				}
			})
		case row == plRows+1:
			ui.Row(c.Key("nd-songs-head")).Padding(8, inset+barGutter, 12, inset).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "推荐新音乐").FontSize(17).FontWeight(700).TextColor(pal.strong).Grow(1)
				playAll := ui.ButtonBase(c.Key("nd-play-all")).Row().Height(30).PaddingX(12).Gap(6).Radius(15).
					AlignItems(ui.Center).Background(pal.accent.Alpha(0.14)).FocusRing(false).Label("播放全部")
				if playAll.Hovered() {
					playAll.Background(pal.accent.Alpha(0.22))
				}
				playAll.Children(func() {
					ui.Icon(c, iconPlay).Size(12, 12).TextColor(pal.accent)
					ui.Text(c, "播放全部").FontSize(12.5).FontWeight(600).TextColor(pal.accent)
				})
				if playAll.Clicked() {
					a.neteasePlayQueue(n.discoverNewSongs, 0)
				}
			})
		default:
			si := (row - plRows - 2) * 2
			ui.Row(c.Key(fmt.Sprintf("nd-song-row:%d", row))).Padding(0, inset+barGutter, 10, inset).Gap(14).Children(func() {
				for j := 0; j < 2; j++ {
					idx := si + j
					if idx >= len(n.discoverNewSongs) {
						ui.Box(c).Grow(1).Basis(0)
						continue
					}
					song := n.discoverNewSongs[idx]
					a.neteaseCompactSongTile(c, n, fmt.Sprintf("nd-song:%d", song.ID), song, n.discoverNewSongs, idx)
				}
			})
		}
	}).Grow(1).MinHeight(0)
}

func (a *app) neteaseCompactSongTile(c *ui.Context, n *neteaseApp, key string, song netease.Song, list []netease.Song, idx int) {
	isCurrent := n.player != nil && n.player.current != nil && n.player.current.ID == song.ID
	tile := ui.ButtonBase(c.Key(key)).Row().Grow(1).Basis(0).MinWidth(0).Height(64).Padding(8, 12).Gap(12).Radius(10).
		AlignItems(ui.Center).FocusRing(false).Label(song.Name)
	switch {
	case isCurrent:
		tile.Background(pal.accent.Alpha(0.12)).Border(1, pal.accent.Alpha(0.32))
	case tile.Hovered():
		tile.Background(pal.hover)
	default:
		tile.Background(pal.raised).Border(1, pal.hairline)
	}
	tile.Children(func() {
		a.neteaseCover(c, n, song.CoverURL, 48, 48, 8)
		ui.Column(c).Gap(3).Grow(1).Shrink(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, song.Name).FontSize(13.5).FontWeight(onOff(isCurrent, 700, 500)).
					TextColor(onOff(isCurrent, pal.accent, pal.strong)).SingleLine().Shrink(1).MinWidth(0)
				if song.IsVIP() {
					ui.Row(c).Height(16).PaddingX(5).Radius(4).AlignItems(ui.Center).Background(pal.accent.Alpha(0.15)).Children(func() {
						ui.Text(c, "VIP").FontSize(9.5).FontWeight(700).TextColor(pal.accent)
					})
				}
			})
			ui.Text(c, song.ArtistText()).FontSize(12).TextColor(pal.muted).SingleLine()
		})
		ui.Text(c, neteaseFormatDuration(song.Duration)).FontSize(12).TextColor(pal.faint).SingleLine()
	})
	if tile.Clicked() {
		a.neteasePlayQueue(list, idx)
	}
}

// neteasePlaylistsView renders 歌单广场 with category pills and infinite-scroll grid.
func (a *app) neteasePlaylistsView(c *ui.Context, n *neteaseApp) {
	winW, _ := c.Size()
	inset := neteasePageInset(winW)
	cols, cardW := neteaseGridCols(winW, inset)
	l := n.catList(n.playlistCat)

	ui.ScrollHorizontal(c.Key("netease-cats")).Height(44+barGutter).Padding(6, inset+barGutter, barGutter, inset).Gap(8).AlignItems(ui.Center).Children(func() {
		for _, cat := range netease.PlaylistCategories {
			if a.biliPill(c, "ncat:"+cat, cat, n.playlistCat == cat) {
				a.neteaseSelectPlaylistCat(cat)
			}
		}
	})

	if l.loading && !l.loaded {
		ui.Box(c.Key("netease-pl-loading")).Grow(1).Center().Children(func() {
			ui.Text(c, "正在加载「"+n.playlistCat+"」歌单…").FontSize(14).TextColor(pal.muted)
		})
		return
	}
	if l.err != "" && len(l.items) == 0 {
		ui.Column(c.Key("netease-pl-err")).Grow(1).Padding(16, inset+barGutter, 16, inset).Children(func() {
			a.neteaseErrorBanner(c, "pl:"+n.playlistCat, l.err, func() { a.neteaseFetchTopPlaylists(n.playlistCat, true) })
		})
		return
	}

	nRows := (len(l.items) + cols - 1) / cols
	l.list.EndReached = func(int) {
		if l.hasMore && !l.loading {
			a.neteaseFetchTopPlaylists(n.playlistCat, false)
		}
	}
	l.list.NearEnd = 1

	ui.List(c.Key("netease-pl-grid:"+n.playlistCat), &l.list, nRows+1, func(row int) {
		if row == nRows {
			ui.Row(c.Key("npl-foot")).Height(48).Justify(ui.Center).AlignItems(ui.Center).Children(func() {
				switch {
				case l.loading:
					ui.Text(c, "正在加载更多歌单…").FontSize(12.5).TextColor(pal.muted)
				case l.hasMore:
					if ui.Button(c.Key("npl-more"), "加载更多").Clicked() {
						a.neteaseFetchTopPlaylists(n.playlistCat, false)
					}
				case len(l.items) > 0:
					ui.Text(c, "已经到底啦").FontSize(12).TextColor(pal.faint)
				}
			})
			return
		}
		start := row * cols
		end := min(start+cols, len(l.items))
		ui.Row(c.Key(fmt.Sprintf("npl-row:%s:%d", n.playlistCat, row))).Padding(4, inset+barGutter, 18, inset).Gap(neteaseCardGap).Children(func() {
			for i := start; i < end; i++ {
				pl := l.items[i]
				a.neteasePlaylistCard(c, n, fmt.Sprintf("npl-card:%d", pl.ID), pl, cardW)
			}
		})
	}).Grow(1).MinHeight(0)
}

// neteaseToplistsView renders 排行榜: official charts with top-3 previews + global charts grid.
func (a *app) neteaseToplistsView(c *ui.Context, n *neteaseApp) {
	winW, _ := c.Size()
	inset := neteasePageInset(winW)
	cols, cardW := neteaseGridCols(winW, inset)

	if n.toplistsLoading && !n.toplistsLoaded {
		ui.Box(c.Key("netease-top-loading")).Grow(1).Center().Children(func() {
			ui.Text(c, "正在加载排行榜…").FontSize(14).TextColor(pal.muted)
		})
		return
	}
	if n.toplistsErr != "" && len(n.toplists) == 0 {
		ui.Column(c.Key("netease-top-err")).Grow(1).Padding(16, inset+barGutter, 16, inset).Children(func() {
			a.neteaseErrorBanner(c, "toplists", n.toplistsErr, func() { a.neteaseFetchToplists(true) })
		})
		return
	}

	var official, global []netease.Playlist
	for _, pl := range n.toplists {
		if len(pl.TrackPreview) > 0 && len(official) < 4 {
			official = append(official, pl)
		} else {
			global = append(global, pl)
		}
	}
	globalRows := (len(global) + cols - 1) / cols
	totalRows := 1 + len(official) + 1 + globalRows

	ui.List(c.Key("netease-toplists-list"), &n.toplistsList, totalRows, func(row int) {
		switch {
		case row == 0:
			ui.Row(c.Key("ntop-h1")).Padding(10, inset+barGutter, 12, inset).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "官方榜").FontSize(17).FontWeight(700).TextColor(pal.strong)
			})
		case row <= len(official):
			pl := official[row-1]
			ui.Box(c.Key(fmt.Sprintf("ntop-off:%d", pl.ID))).Padding(0, inset+barGutter, 12, inset).Children(func() {
				card := ui.ButtonBase(c.Key(fmt.Sprintf("ntop-off-btn:%d", pl.ID))).Row().FillWidth().Padding(14).Gap(18).Radius(14).
					AlignItems(ui.Center).Background(pal.raised).Border(1, pal.cardBorder).FocusRing(false).Label(pl.Name)
				if card.Hovered() {
					card.Background(pal.hover).Border(1, pal.cardHoverBd)
				}
				card.Children(func() {
					a.neteaseCover(c, n, pl.CoverURL, 108, 108, 12)
					ui.Column(c).Gap(7).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
							ui.Text(c, pl.Name).FontSize(15.5).FontWeight(700).TextColor(pal.strong).SingleLine()
							if pl.UpdateFreq != "" {
								ui.Text(c, pl.UpdateFreq).FontSize(11.5).TextColor(pal.faint).SingleLine()
							}
						})
						for ti, line := range pl.TrackPreview {
							ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Text(c, fmt.Sprintf("%d", ti+1)).FontSize(12.5).FontWeight(700).TextColor(pal.accent).Width(14)
								ui.Text(c, line).FontSize(13).TextColor(pal.text).SingleLine().Grow(1).Shrink(1).MinWidth(0)
							})
						}
					})
				})
				if card.Clicked() {
					a.neteaseOpenPlaylist(pl)
				}
			})
		case row == len(official)+1:
			ui.Row(c.Key("ntop-h2")).Padding(10, inset+barGutter, 12, inset).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "全球榜").FontSize(17).FontWeight(700).TextColor(pal.strong)
			})
		default:
			gr := row - len(official) - 2
			start := gr * cols
			end := min(start+cols, len(global))
			ui.Row(c.Key(fmt.Sprintf("ntop-g-row:%d", gr))).Padding(0, inset+barGutter, 18, inset).Gap(neteaseCardGap).Children(func() {
				for i := start; i < end; i++ {
					pl := global[i]
					a.neteasePlaylistCard(c, n, fmt.Sprintf("ntop-g:%d", pl.ID), pl, cardW)
				}
			})
		}
	}).Grow(1).MinHeight(0)
}

// neteaseMineView renders 我的: login prompt when signed out, or personal playlists when signed in.
func (a *app) neteaseMineView(c *ui.Context, n *neteaseApp) {
	winW, _ := c.Size()
	inset := neteasePageInset(winW)
	if !n.signedIn {
		ui.Column(c.Key("netease-mine-guest")).Grow(1).Center().Gap(14).Padding(24).Children(func() {
			if neteaseLogo != nil {
				ui.Image(c, neteaseLogo).Size(64, 64).Radius(16).Fit(ui.Cover)
			}
			ui.Text(c, "登录网易云音乐，同步你的音乐库").FontSize(17).FontWeight(700).TextColor(pal.strong)
			ui.Text(c, "查看我喜欢的音乐、每日歌曲推荐、自建与收藏歌单，支持会员高清与无损音质").
				FontSize(13).TextColor(pal.muted).TextAlign(ui.Center).MaxWidth(420)
			loginBtn := ui.ButtonBase(c.Key("netease-mine-login")).Height(38).PaddingX(24).Radius(19).Center().
				Background(pal.accent).FocusRing(false).Label("扫码登录")
			if loginBtn.Hovered() {
				loginBtn.Opacity(0.92)
			}
			loginBtn.Children(func() {
				ui.Text(c, "扫码登录").FontSize(14).FontWeight(600).TextColor(white)
			})
			if loginBtn.Clicked() {
				a.neteaseOpenLogin()
			}
		})
		return
	}
	if n.mineLoading && !n.mineLoaded {
		ui.Box(c.Key("netease-mine-loading")).Grow(1).Center().Children(func() {
			ui.Text(c, "正在加载我的歌单…").FontSize(14).TextColor(pal.muted)
		})
		return
	}
	if n.mineErr != "" && len(n.minePlaylists) == 0 {
		ui.Column(c.Key("netease-mine-err")).Grow(1).Padding(16, inset+barGutter, 16, inset).Children(func() {
			a.neteaseErrorBanner(c, "mine", n.mineErr, func() { a.neteaseFetchMine(true) })
		})
		return
	}

	cols, cardW := neteaseGridCols(winW, inset)
	nRows := (len(n.minePlaylists) + cols - 1) / cols
	ui.List(c.Key("netease-mine-list"), &n.mineList, 1+nRows, func(row int) {
		if row == 0 {
			ui.Row(c.Key("nmine-head")).Padding(12, inset+barGutter, 14, inset).Gap(12).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "我的歌单").FontSize(17).FontWeight(700).TextColor(pal.strong).Grow(1)
				if ui.Button(c.Key("nmine-daily"), "每日推荐").Clicked() {
					a.neteaseOpenDailyRecommend()
				}
				if ui.Button(c.Key("nmine-refresh"), "刷新").Clicked() {
					a.neteaseFetchMine(true)
				}
			})
			return
		}
		start := (row - 1) * cols
		end := min(start+cols, len(n.minePlaylists))
		ui.Row(c.Key(fmt.Sprintf("nmine-row:%d", row))).Padding(0, inset+barGutter, 18, inset).Gap(neteaseCardGap).Children(func() {
			for i := start; i < end; i++ {
				pl := n.minePlaylists[i]
				a.neteasePlaylistCard(c, n, fmt.Sprintf("nmine-pl:%d", pl.ID), pl, cardW)
			}
		})
	}).Grow(1).MinHeight(0)
}

// neteaseSearchView renders 单曲 / 歌单 search results with infinite load more.
func (a *app) neteaseSearchView(c *ui.Context, n *neteaseApp, p *neteasePage) {
	winW, _ := c.Size()
	inset := neteasePageInset(winW)

	ui.Row(c.Key("netease-search-tabs")).Padding(4, inset+barGutter, 8, inset).Gap(22).AlignItems(ui.Center).Children(func() {
		if a.biliUnderlineTab(c, "ns-tab-songs", "单曲", p.searchTab == 0) {
			p.searchTab = 0
			if !p.songResults.loaded && !p.songResults.loading {
				a.neteaseFetchSearch(p)
			}
		}
		if a.biliUnderlineTab(c, "ns-tab-playlists", "歌单", p.searchTab == 1) {
			p.searchTab = 1
			if !p.playlistResults.loaded && !p.playlistResults.loading {
				a.neteaseFetchSearch(p)
			}
		}
		ui.Spacer(c)
		if p.searchTab == 0 && len(p.songResults.items) > 0 {
			playAll := ui.ButtonBase(c.Key("ns-play-all")).Row().Height(30).PaddingX(12).Gap(6).Radius(15).
				AlignItems(ui.Center).Background(pal.accent.Alpha(0.14)).FocusRing(false).Label("播放全部")
			if playAll.Hovered() {
				playAll.Background(pal.accent.Alpha(0.22))
			}
			playAll.Children(func() {
				ui.Icon(c, iconPlay).Size(12, 12).TextColor(pal.accent)
				ui.Text(c, "播放全部").FontSize(12.5).FontWeight(600).TextColor(pal.accent)
			})
			if playAll.Clicked() {
				a.neteasePlayQueue(p.songResults.items, 0)
			}
		}
	})

	if p.searchTab == 1 {
		l := p.playlistResults
		if l.loading && !l.loaded {
			ui.Box(c.Key("ns-pl-loading")).Grow(1).Center().Children(func() {
				ui.Text(c, "正在搜索歌单…").FontSize(14).TextColor(pal.muted)
			})
			return
		}
		if l.err != "" && len(l.items) == 0 {
			ui.Column(c.Key("ns-pl-err")).Grow(1).Padding(16, inset+barGutter, 16, inset).Children(func() {
				a.neteaseErrorBanner(c, "search-pl", l.err, func() { a.neteaseFetchSearch(p) })
			})
			return
		}
		cols, cardW := neteaseGridCols(winW, inset)
		nRows := (len(l.items) + cols - 1) / cols
		l.list.EndReached = func(int) {
			if l.hasMore && !l.loading {
				a.neteaseFetchSearch(p)
			}
		}
		l.list.NearEnd = 1
		ui.List(c.Key("ns-pl-list:"+p.query), &l.list, nRows+1, func(row int) {
			if row == nRows {
				ui.Row(c.Key("ns-pl-foot")).Height(44).Center().Children(func() {
					if l.loading {
						ui.Text(c, "加载更多…").FontSize(12.5).TextColor(pal.muted)
					} else if len(l.items) == 0 && l.loaded {
						ui.Text(c, "没有找到相关歌单").FontSize(13.5).TextColor(pal.muted)
					}
				})
				return
			}
			start := row * cols
			end := min(start+cols, len(l.items))
			ui.Row(c.Key(fmt.Sprintf("ns-pl-row:%d", row))).Padding(4, inset+barGutter, 18, inset).Gap(neteaseCardGap).Children(func() {
				for i := start; i < end; i++ {
					pl := l.items[i]
					a.neteasePlaylistCard(c, n, fmt.Sprintf("ns-pl:%d", pl.ID), pl, cardW)
				}
			})
		}).Grow(1).MinHeight(0)
		return
	}

	l := p.songResults
	if l.loading && !l.loaded {
		ui.Box(c.Key("ns-song-loading")).Grow(1).Center().Children(func() {
			ui.Text(c, "正在搜索歌曲…").FontSize(14).TextColor(pal.muted)
		})
		return
	}
	if l.err != "" && len(l.items) == 0 {
		ui.Column(c.Key("ns-song-err")).Grow(1).Padding(16, inset+barGutter, 16, inset).Children(func() {
			a.neteaseErrorBanner(c, "search-song", l.err, func() { a.neteaseFetchSearch(p) })
		})
		return
	}
	if len(l.items) == 0 && l.loaded {
		ui.Box(c.Key("ns-song-empty")).Grow(1).Center().Children(func() {
			ui.Text(c, "没有找到相关单曲").FontSize(14).TextColor(pal.muted)
		})
		return
	}

	l.list.EndReached = func(int) {
		if l.hasMore && !l.loading {
			a.neteaseFetchSearch(p)
		}
	}
	l.list.NearEnd = 3
	ui.List(c.Key("ns-song-list:"+p.query), &l.list, len(l.items)+1, func(row int) {
		if row == len(l.items) {
			ui.Row(c.Key("ns-song-foot")).Height(44).Center().Children(func() {
				switch {
				case l.loading:
					ui.Text(c, "正在加载更多歌曲…").FontSize(12.5).TextColor(pal.muted)
				case l.hasMore:
					if ui.Button(c.Key("ns-song-more"), "加载更多").Clicked() {
						a.neteaseFetchSearch(p)
					}
				default:
					ui.Text(c, fmt.Sprintf("共 %d 首单曲", len(l.items))).FontSize(12).TextColor(pal.faint)
				}
			})
			return
		}
		a.neteaseTrackRow(c, n, fmt.Sprintf("ns-tr:%d:%d", row, l.items[row].ID), row, l.items[row], l.items, inset)
	}).Grow(1).MinHeight(0)
}

// neteasePlaylistDetailView renders a playlist or daily-recommend detail header + track table.
func (a *app) neteasePlaylistDetailView(c *ui.Context, n *neteaseApp, p *neteasePage) {
	winW, _ := c.Size()
	inset := neteasePageInset(winW)
	pl := p.playlist

	if p.loading && !p.loaded && len(pl.Tracks) == 0 {
		ui.Box(c.Key("npl-detail-loading")).Grow(1).Center().Children(func() {
			ui.Text(c, "正在加载歌单曲目…").FontSize(14).TextColor(pal.muted)
		})
		return
	}
	if p.err != "" && len(pl.Tracks) == 0 {
		ui.Column(c.Key("npl-detail-err")).Grow(1).Padding(16, inset+barGutter, 16, inset).Children(func() {
			a.neteaseErrorBanner(c, fmt.Sprintf("pld:%d", pl.ID), p.err, func() {
				if p.kind == neteasePageDaily {
					a.neteaseLoadDailyPage(p)
				} else {
					a.neteaseLoadPlaylistPage(p)
				}
			})
		})
		return
	}

	totalRows := 1 + len(pl.Tracks)
	ui.List(c.Key(fmt.Sprintf("npl-tracks:%d:%d", p.kind, pl.ID)), &p.trackList, totalRows, func(row int) {
		if row == 0 {
			ui.Column(c.Key("npl-detail-head")).Padding(12, inset+barGutter, 16, inset).Gap(14).Children(func() {
				ui.Row(c).Gap(20).AlignItems(ui.Center).Children(func() {
					a.neteaseCover(c, n, pl.CoverURL, 156, 156, 14)
					ui.Column(c).Gap(10).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Text(c, pl.Name).FontSize(22).FontWeight(700).TextColor(pal.strong).MaxLines(2)
						metaParts := []string{}
						if pl.Creator != "" {
							metaParts = append(metaParts, pl.Creator)
						}
						if len(pl.Tracks) > 0 {
							metaParts = append(metaParts, fmt.Sprintf("%d 首歌曲", len(pl.Tracks)))
						}
						if cnt := neteaseFormatCount(pl.PlayCount); cnt != "" {
							metaParts = append(metaParts, cnt+" 次播放")
						}
						if len(metaParts) > 0 {
							ui.Text(c, strings.Join(metaParts, " · ")).FontSize(12.5).TextColor(pal.muted).SingleLine()
						}
						if pl.Description != "" {
							ui.Text(c, strings.ReplaceAll(pl.Description, "\n", " ")).FontSize(12.5).TextColor(pal.muted).MaxLines(2)
						}
						ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
							playBtn := ui.ButtonBase(c.Key("npl-play-all")).Row().Height(36).PaddingX(18).Gap(7).Radius(18).
								AlignItems(ui.Center).Background(pal.accent).FocusRing(false).Label("播放全部")
							if playBtn.Hovered() {
								playBtn.Opacity(0.92)
							}
							playBtn.Children(func() {
								ui.Icon(c, iconPlay).Size(14, 14).TextColor(white)
								ui.Text(c, "播放全部").FontSize(13.5).FontWeight(600).TextColor(white)
							})
							if playBtn.Clicked() && len(pl.Tracks) > 0 {
								a.neteasePlayQueue(pl.Tracks, 0)
							}
						})
					})
				})
				// Column headers
				ui.Row(c).Height(30).PaddingX(12).Gap(12).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "#").FontSize(11.5).TextColor(pal.faint).Width(32)
					ui.Text(c, "标题").FontSize(11.5).TextColor(pal.faint).Grow(3).Basis(0)
					ui.Text(c, "歌手").FontSize(11.5).TextColor(pal.faint).Grow(2).Basis(0)
					ui.Text(c, "专辑").FontSize(11.5).TextColor(pal.faint).Grow(2).Basis(0)
					ui.Box(c).Width(28)
					ui.Text(c, "时长").FontSize(11.5).TextColor(pal.faint).Width(46)
				})
				ui.Box(c).Height(1).Background(pal.hairline)
			})
			return
		}
		idx := row - 1
		a.neteaseTrackRow(c, n, fmt.Sprintf("npl-tr:%d:%d", idx, pl.Tracks[idx].ID), idx, pl.Tracks[idx], pl.Tracks, inset)
	}).Grow(1).MinHeight(0)
}

func (a *app) neteaseTrackRow(c *ui.Context, n *neteaseApp, key string, idx int, song netease.Song, list []netease.Song, inset float32) {
	isCurrent := n.player != nil && n.player.current != nil && n.player.current.ID == song.ID
	liked := n.likedIDs[song.ID]

	ui.Box(c.Key(key+":wrap")).Padding(1, inset+barGutter, 1, inset).Children(func() {
		row := ui.Row(c.Key(key)).Height(48).PaddingX(12).Gap(12).Radius(8).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(song.Name)
		switch {
		case isCurrent:
			row.Background(pal.accent.Alpha(0.11))
		case row.Hovered():
			row.Background(pal.hover)
		}
		likeClicked := false
		row.Children(func() {
			if isCurrent {
				ui.Box(c).Width(32).Center().Children(func() {
					ui.Icon(c, iconMusicNote).Size(14, 14).TextColor(pal.accent)
				})
			} else {
				ui.Text(c, fmt.Sprintf("%02d", idx+1)).FontSize(12.5).TextColor(pal.faint).Width(32)
			}
			// Title + cover + VIP badge
			ui.Row(c).Grow(3).Basis(0).MinWidth(0).Gap(10).AlignItems(ui.Center).Children(func() {
				a.neteaseCover(c, n, song.CoverURL, 34, 34, 6)
				ui.Column(c).Gap(1).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, song.Name).FontSize(13.5).FontWeight(onOff(isCurrent, 700, 500)).
							TextColor(onOff(isCurrent, pal.accent, pal.text)).SingleLine().Shrink(1).MinWidth(0)
						if song.IsVIP() {
							ui.Row(c).Height(15).PaddingX(4).Radius(3).AlignItems(ui.Center).Background(pal.accent.Alpha(0.15)).Children(func() {
								ui.Text(c, "VIP").FontSize(9.5).FontWeight(700).TextColor(pal.accent)
							})
						}
					})
					if song.Alias != "" {
						ui.Text(c, song.Alias).FontSize(11).TextColor(pal.faint).SingleLine()
					}
				})
			})
			ui.Text(c, song.ArtistText()).FontSize(12.5).TextColor(pal.muted).SingleLine().Grow(2).Basis(0).MinWidth(0)
			ui.Text(c, song.Album).FontSize(12.5).TextColor(pal.faint).SingleLine().Grow(2).Basis(0).MinWidth(0)

			hb := iconButton(c.Key(key+":like"), onOff(liked, iconHeartFill, iconHeart), 15, onOff(liked, pal.accent, pal.faint), onOff(liked, "取消喜欢", "喜欢"))
			if hb.Clicked() {
				likeClicked = true
				a.neteaseToggleLike(song)
			}
			ui.Text(c, neteaseFormatDuration(song.Duration)).FontSize(12).TextColor(pal.faint).Width(46)
		})
		row.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown && ev.Button == 0 && !likeClicked {
				a.neteasePlayQueue(list, idx)
				return true
			}
			return false
		})
	})
}

// neteasePlayerBar renders the persistent bottom glass audio player bar.
func (a *app) neteasePlayerBar(c *ui.Context, n *neteaseApp) {
	p := n.player
	if p == nil {
		return
	}
	cur := p.current
	pos := a.neteasePosition()
	dur := a.neteaseDuration()
	playing := p.audio != nil && p.audio.Playing() && !p.paused
	if playing {
		// Refresh elapsed clock text and synced lyrics scrolling even without pointer events.
		c.After(250 * time.Millisecond)
	}

	ui.Row(c.Key("netease-player-bar")).Height(neteasePlayerBarH).Padding(0, 18).Gap(16).AlignItems(ui.Center).
		Background(pal.dockTint).Border(1, pal.hairline).ZIndex(45).Children(func() {
		// Left: cover + title + artist + like
		ui.Row(c.Key("np-left")).Width(280).Gap(12).AlignItems(ui.Center).Children(func() {
			if cur == nil {
				a.neteaseCover(c, n, "", 48, 48, 8)
				ui.Column(c).Gap(3).Grow(1).MinWidth(0).Children(func() {
					ui.Text(c, "网易云音乐").FontSize(13.5).FontWeight(600).TextColor(pal.text).SingleLine()
					ui.Text(c, "点击任意歌曲开始播放").FontSize(11.5).TextColor(pal.faint).SingleLine()
				})
				return
			}
			covBtn := ui.ButtonBase(c.Key("np-open-lyrics")).Size(48, 48).Radius(8).Clip().FocusRing(false).Label("展开歌词")
			covBtn.Children(func() {
				a.neteaseCover(c, n, cur.CoverURL, 48, 48, 8)
				if covBtn.Hovered() {
					ui.Box(c).Absolute().Top(0).Left(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.45)).Center().Children(func() {
						ui.Icon(c, onOff(n.lyricsOpen, iconShrink, iconExpand)).Size(16, 16).TextColor(white)
					})
				}
			})
			if covBtn.Clicked() {
				n.lyricsOpen = !n.lyricsOpen
			}

			ui.Column(c).Gap(3).Grow(1).Shrink(1).MinWidth(0).Children(func() {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, cur.Name).FontSize(13.5).FontWeight(600).TextColor(pal.strong).SingleLine().Shrink(1).MinWidth(0)
					if p.stream.FreeTrial {
						ui.Row(c).Height(15).PaddingX(4).Radius(3).AlignItems(ui.Center).Background(pal.accent.Alpha(0.15)).Children(func() {
							ui.Text(c, "试听").FontSize(9.5).FontWeight(700).TextColor(pal.accent)
						})
					}
				})
				sub := cur.ArtistText()
				if p.loading {
					sub = "正在加载音源…"
				} else if p.err != "" {
					sub = p.err
				} else if len(p.lyrics) > 0 {
					if li := netease.ActiveLyricIndex(p.lyrics, pos); li >= 0 && li < len(p.lyrics) {
						sub = p.lyrics[li].Text
					}
				}
				ui.Text(c, sub).FontSize(11.5).TextColor(onOff(p.err != "", pal.accent, pal.muted)).SingleLine()
			})

			liked := n.likedIDs[cur.ID]
			if iconButton(c.Key("np-like"), onOff(liked, iconHeartFill, iconHeart), 16, onOff(liked, pal.accent, pal.muted), onOff(liked, "取消喜欢", "喜欢")).Clicked() {
				a.neteaseToggleLike(*cur)
			}
		})

		// Center: transport buttons + interactive progress scrubber
		ui.Column(c.Key("np-center")).Grow(1).MinWidth(0).Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Gap(14).AlignItems(ui.Center).Children(func() {
				modeIcon := iconRepeat
				switch p.playMode {
				case neteaseModeSingleLoop:
					modeIcon = iconRepeatOne
				case neteaseModeShuffle:
					modeIcon = iconShuffle
				}
				if iconButton(c.Key("np-mode"), modeIcon, 16, pal.muted, p.playMode.label()).Clicked() {
					a.neteaseCyclePlayMode()
				}
				if iconButton(c.Key("np-prev"), iconPrevTrack, 16, pal.text, "上一首").Clicked() {
					a.neteaseStepTrack(-1)
				}
				playBtn := ui.ButtonBase(c.Key("np-play")).Size(36, 36).Radius(18).Center().
					Background(pal.accent).FocusRing(false).Label(onOff(playing, "暂停", "播放"))
				if playBtn.Hovered() {
					playBtn.Opacity(0.92)
				}
				playBtn.Children(func() {
					ui.Icon(c, onOff(playing, iconPause, iconPlay)).Size(15, 15).TextColor(white)
				})
				if playBtn.Clicked() {
					a.neteaseTogglePlay()
				}
				if iconButton(c.Key("np-next"), iconNextTrack, 16, pal.text, "下一首").Clicked() {
					a.neteaseStepTrack(1)
				}
				lyricBtn := ui.ButtonBase(c.Key("np-lyric-btn")).Height(26).PaddingX(7).Radius(6).Center().FocusRing(false).Label("歌词")
				if n.lyricsOpen {
					lyricBtn.Background(pal.accent.Alpha(0.16))
				} else if lyricBtn.Hovered() {
					lyricBtn.Background(pal.hover)
				}
				lyricBtn.Children(func() {
					ui.Text(c, "词").FontSize(12.5).FontWeight(700).TextColor(onOff(n.lyricsOpen, pal.accent, pal.muted))
				})
				if lyricBtn.Clicked() && cur != nil {
					n.lyricsOpen = !n.lyricsOpen
				}
			})

			// Scrubber row
			ui.Row(c).FillWidth().MaxWidth(540).Gap(10).AlignItems(ui.Center).Children(func() {
				showPos := pos
				if p.dragging && dur > 0 {
					showPos = time.Duration(float64(dur) * float64(p.dragAt))
				}
				ui.Text(c, neteaseFormatDuration(showPos)).FontSize(11).TextColor(pal.faint).Width(38)
				a.neteaseProgressBar(c, p, pos, dur, playing)
				ui.Text(c, neteaseFormatDuration(dur)).FontSize(11).TextColor(pal.faint).Width(38)
			})
		})

		// Right: quality picker + volume + queue
		ui.Row(c.Key("np-right")).Width(220).Gap(8).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			// Quality button + popover
			qBtn := ui.ButtonBase(c.Key("np-quality")).Height(26).PaddingX(9).Radius(6).Center().
				Border(1, onOff(n.qualityOpen, pal.accent, pal.hairline)).FocusRing(false).Label("音质")
			if qBtn.Hovered() || n.qualityOpen {
				qBtn.Background(pal.hover)
			}
			qBtn.Children(func() {
				ui.Text(c, p.quality.Label()).FontSize(11.5).FontWeight(600).TextColor(onOff(n.qualityOpen, pal.accent, pal.text))
			})
			if qBtn.Clicked() {
				n.qualityOpen = !n.qualityOpen
				if n.qualityOpen {
					n.volumeOpen = false
				}
			}
			barMenu(c, "netease-quality-menu", qBtn, &n.qualityOpen, 148, func() {
				for _, q := range netease.AllQualities {
					qual := q
					active := p.quality == qual
					item := ui.ButtonBase(c.Key("nq:" + string(qual))).Row().Height(32).PaddingX(10).Radius(6).
						AlignItems(ui.Center).FocusRing(false).Label(qual.Detail())
					if item.Hovered() {
						item.Background(vid.hover)
					}
					item.Children(func() {
						ui.Text(c, qual.Detail()).FontSize(12).FontWeight(onOff(active, 700, 400)).
							TextColor(onOff(active, pal.accent, vid.text)).Grow(1)
						if active {
							ui.Icon(c, iconCheck).Size(12, 12).TextColor(pal.accent)
						}
					})
					if item.Clicked() {
						a.neteaseSetQuality(qual)
					}
				}
			})

			// Volume button + popover
			vIcon := iconVolume
			if a.muted || a.volume == 0 {
				vIcon = iconMuted
			}
			vBtn := iconButton(c.Key("np-volume"), vIcon, 17, pal.text, "音量")
			if vBtn.Clicked() {
				n.volumeOpen = !n.volumeOpen
				if n.volumeOpen {
					n.qualityOpen = false
				}
			}
			barMenu(c, "netease-volume-menu", vBtn, &n.volumeOpen, 48, func() {
				ui.Text(c, fmt.Sprint(int(math.Round(a.loudness()*100)))).FontSize(12).TextColor(vid.text).AlignSelf(ui.Center).Margin(4, 0)
				const knob, track = 14, 4
				v := a.volume
				if a.muted {
					v = 0
				}
				sl := ui.SliderBase(c.Key("np-volume-slider"), &v, 0, 1).Vertical().Size(knob+12, 110).PaddingY(knob / 2).Step(0.01).
					AlignSelf(ui.Center).FocusRing(false).Label("音量大小")
				if sl.Changed() {
					a.setVolume(v, false)
				}
				accent := pal.accent
				sl.Draw(func(painter *ui.Painter, r ui.Rect) {
					top, foot := r.Y+knob/2, r.Y+r.H-knob/2
					x := r.X + (r.W-track)/2
					y := foot - (foot-top)*float32(v)
					painter.Fill(ui.Rect{X: x, Y: top - track/2, W: track, H: foot - top + track}, ui.RGBA(255, 255, 255, 0.2), track/2)
					painter.Fill(ui.Rect{X: x, Y: y, W: track, H: foot - y + track/2}, accent, track/2)
					painter.Fill(ui.Rect{X: r.X + (r.W-knob)/2, Y: y - knob/2, W: knob, H: knob}, white, knob/2)
				})
				m := iconButton(c.Key("np-mute"), onOff(a.muted, iconMuted, iconVolume), 15, vid.text, onOff(a.muted, "取消静音", "静音")).AlignSelf(ui.Center)
				if m.Clicked() {
					if a.volume == 0 {
						a.volume = 0.5
					}
					a.setVolume(a.volume, !a.muted)
				}
			})

			// Queue drawer toggle
			qToggle := ui.ButtonBase(c.Key("np-queue")).Row().Height(28).PaddingX(8).Gap(4).Radius(6).
				AlignItems(ui.Center).FocusRing(false).Label("播放列表")
			if n.queueOpen {
				qToggle.Background(pal.accent.Alpha(0.16))
			} else if qToggle.Hovered() {
				qToggle.Background(pal.hover)
			}
			qToggle.Children(func() {
				ui.Icon(c, iconQueue).Size(16, 16).TextColor(onOff(n.queueOpen, pal.accent, pal.text))
				if len(p.queue) > 0 {
					ui.Text(c, fmt.Sprintf("%d", len(p.queue))).FontSize(11).TextColor(onOff(n.queueOpen, pal.accent, pal.muted))
				}
			})
			if qToggle.Clicked() {
				n.queueOpen = !n.queueOpen
			}
		})
	})
}

func (a *app) neteaseProgressBar(c *ui.Context, p *neteasePlayer, pos, dur time.Duration, playing bool) {
	bar := ui.Box(c.Key("netease-progress")).Grow(1).Height(16).Cursor(ui.CursorPointer).Label("播放进度")
	w := bar.Bounds().W
	frac := func(x float32) float32 {
		if w <= 0 {
			return 0
		}
		return max(0, min(1, x/w))
	}
	bar.HandleInput(func(ev ui.InputEvent) bool {
		switch {
		case ev.Kind == ui.InputPointerDown && ev.Button == 0 && dur > 0 && p.audio != nil:
			p.dragging, p.dragAt = true, frac(ev.X)
			return true
		case ev.Kind == ui.InputPointerMove && p.dragging:
			p.dragAt = frac(ev.X)
			return true
		case ev.Kind == ui.InputPointerUp && p.dragging:
			p.dragging = false
			if !ev.Canceled {
				a.neteaseSeek(time.Duration(float64(dur) * float64(frac(ev.X))))
			}
			return true
		}
		return false
	})

	f := float32(0)
	if dur > 0 {
		f = min(1, float32(pos)/float32(dur))
	}
	if p.dragging {
		f = p.dragAt
	}
	_, _, over := bar.PointerPosition()
	hot := over || p.dragging
	accent, hairline := pal.accent, pal.hairline
	bar.Draw(func(painter *ui.Painter, r ui.Rect) {
		curF := f
		if p.audio != nil && !p.dragging && dur > 0 {
			curF = min(1, float32(a.neteasePosition())/float32(dur))
			if playing {
				painter.AnimationFrameRate(progressFPS)
			}
		}
		h := float32(3.5)
		if hot {
			h = 5.5
		}
		y := r.Y + (r.H-h)/2
		painter.Fill(ui.Rect{X: r.X, Y: y, W: r.W, H: h}, hairline, h/2)
		fillW := r.W * curF
		if fillW > 0 {
			painter.Fill(ui.Rect{X: r.X, Y: y, W: fillW, H: h}, accent, h/2)
		}
		if hot && dur > 0 {
			knob := float32(11)
			painter.Fill(ui.Rect{X: r.X + fillW - knob/2, Y: r.Y + (r.H-knob)/2, W: knob, H: knob}, accent, knob/2)
		}
	})
}

// neteaseLyricsOverlay renders the immersive Now Playing + Synced Lyrics screen.
func (a *app) neteaseLyricsOverlay(c *ui.Context, n *neteaseApp) {
	p := n.player
	cur := p.current
	pos := a.neteasePosition()
	activeIdx := netease.ActiveLyricIndex(p.lyrics, pos)
	if activeIdx >= 0 && activeIdx != p.lastLyricIdx {
		p.lastLyricIdx = activeIdx
		p.lyricList.ScrollTo(activeIdx, ui.Center)
	}

	ui.Column(c.Key("netease-lyrics-overlay")).Absolute().Top(0).Left(0).Right(0).Bottom(neteasePlayerBarH).
		Background(pal.bg).ZIndex(42).Children(func() {
		// Header bar
		ui.Row(c.Key("nl-head")).Height(topBarHeight).Padding(0, 20, 0, brandBarLeft()).AlignItems(ui.Center).DragWindow().Children(func() {
			if iconButton(c.Key("nl-close"), iconChevronDown, 20, pal.text, "收起歌词").Clicked() {
				n.lyricsOpen = false
			}
			ui.Spacer(c)
			if len(p.lyrics) > 0 {
				hasTrans := false
				for _, l := range p.lyrics {
					if l.Trans != "" {
						hasTrans = true
						break
					}
				}
				if hasTrans {
					tb := ui.ButtonBase(c.Key("nl-trans-toggle")).Height(28).PaddingX(10).Radius(8).Center().FocusRing(false).Label("翻译")
					tb.Background(onOff(p.showTrans, pal.accent.Alpha(0.16), pal.pillBg))
					tb.Children(func() {
						ui.Text(c, "译").FontSize(12.5).FontWeight(700).TextColor(onOff(p.showTrans, pal.accent, pal.muted))
					})
					if tb.Clicked() {
						a.neteaseSetShowTrans(!p.showTrans)
					}
				}
			}
		})

		// Body: Cover art on left, synced scrollable lyrics on right
		ui.Row(c.Key("nl-body")).Grow(1).MinHeight(0).Padding(16, 48, 28, 48).Gap(48).AlignItems(ui.Center).Children(func() {
			// Left column: large album art & metadata
			ui.Column(c.Key("nl-art-col")).Width(320).Gap(18).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(290, 290).Radius(20).Clip().Shadow(0, 20, 48, -10, pal.cardShadow).Border(1, pal.cardBorder).Children(func() {
					a.neteaseCover(c, n, cur.CoverURL, 290, 290, 20)
				})
				ui.Column(c).Gap(6).FillWidth().AlignItems(ui.Center).Children(func() {
					ui.Text(c, cur.Name).FontSize(20).FontWeight(700).TextColor(pal.strong).TextAlign(ui.Center).MaxLines(2)
					ui.Text(c, cur.ArtistText()).FontSize(13.5).TextColor(pal.muted).TextAlign(ui.Center).SingleLine()
					if cur.Album != "" {
						ui.Text(c, "专辑："+cur.Album).FontSize(12).TextColor(pal.faint).TextAlign(ui.Center).SingleLine()
					}
				})
			})

			// Right column: synced lyrics list
			ui.Column(c.Key("nl-lyric-col")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				switch {
				case p.lyricsLoading:
					ui.Box(c).Grow(1).Center().Children(func() {
						ui.Text(c, "正在加载歌词…").FontSize(14).TextColor(pal.muted)
					})
				case len(p.lyrics) == 0:
					ui.Box(c).Grow(1).Center().Children(func() {
						ui.Text(c, "纯音乐，请欣赏").FontSize(16).TextColor(pal.muted)
					})
				default:
					ui.List(c.Key(fmt.Sprintf("nl-list:%d", cur.ID)), &p.lyricList, len(p.lyrics), func(i int) {
						line := p.lyrics[i]
						active := i == activeIdx
						row := ui.ButtonBase(c.Key(fmt.Sprintf("nl-line:%d", i))).Column().FillWidth().Padding(10, 14).Gap(4).Radius(10).
							AlignItems(ui.Start).FocusRing(false).Label(line.Text)
						if row.Hovered() {
							row.Background(pal.hover)
						}
						row.Children(func() {
							ui.Text(c, line.Text).FontSize(onOff(active, float32(20), float32(15.5))).
								FontWeight(onOff(active, 700, 400)).
								TextColor(onOff(active, pal.strong, pal.muted)).MaxLines(3)
							if p.showTrans && line.Trans != "" {
								ui.Text(c, line.Trans).FontSize(onOff(active, float32(14), float32(12.5))).
									TextColor(onOff(active, pal.text, pal.faint)).MaxLines(2)
							}
						})
						if row.Clicked() {
							a.neteaseSeek(line.Time)
						}
					}).Grow(1).MinHeight(0)
				}
			})
		})
	})
}

// neteaseQueueDrawer renders the slide-over play queue panel on the right.
func (a *app) neteaseQueueDrawer(c *ui.Context, n *neteaseApp) {
	p := n.player
	if p == nil {
		return
	}
	// Backdrop to dismiss on outside click
	ui.Box(c.Key("netease-queue-backdrop")).Absolute().Top(0).Left(0).Right(0).Bottom(neteasePlayerBarH).ZIndex(48).
		HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputPointerDown {
				n.queueOpen = false
				return true
			}
			return false
		})

	ui.Column(c.Key("netease-queue-drawer")).Absolute().Top(topBarHeight + 6).Right(14).Bottom(neteasePlayerBarH + 10).Width(360).
		Radius(16).Clip().Background(pal.popover).Border(1, pal.popoverBd).
		Shadow(0, 18, 44, -10, pal.cardShadow).ZIndex(50).Children(func() {
		ui.Row(c).Padding(14, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "播放列表").FontSize(15.5).FontWeight(700).TextColor(pal.strong)
			ui.Text(c, fmt.Sprintf("(%d)", len(p.queue))).FontSize(12.5).TextColor(pal.faint).Grow(1)
			if len(p.queue) > 0 {
				clr := ui.ButtonBase(c.Key("nq-clear")).Row().Height(26).PaddingX(8).Gap(4).Radius(6).
					AlignItems(ui.Center).FocusRing(false).Label("清空队列")
				if clr.Hovered() {
					clr.Background(pal.hover)
				}
				clr.Children(func() {
					ui.Icon(c, iconTrash).Size(13, 13).TextColor(pal.muted)
					ui.Text(c, "清空").FontSize(12).TextColor(pal.muted)
				})
				if clr.Clicked() {
					a.neteaseClearQueue()
				}
			}
			if iconButton(c.Key("nq-close"), iconClose, 15, pal.muted, "关闭").Clicked() {
				n.queueOpen = false
			}
		})
		ui.Box(c).Height(1).Background(pal.hairline)

		if len(p.queue) == 0 {
			ui.Box(c).Grow(1).Center().Children(func() {
				ui.Text(c, "播放列表为空").FontSize(13.5).TextColor(pal.muted)
			})
			return
		}

		ui.List(c.Key("netease-queue-list"), &p.queueList, len(p.queue), func(i int) {
			song := p.queue[i]
			active := i == p.queueIdx
			row := ui.Row(c.Key(fmt.Sprintf("nqi:%d:%d", i, song.ID))).Height(46).Padding(0, 10, 0, 14).Gap(8).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(song.Name)
			switch {
			case active:
				row.Background(pal.accent.Alpha(0.12))
			case row.Hovered():
				row.Background(pal.hover)
			}
			removed := false
			row.Children(func() {
				ui.Column(c).Gap(2).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					ui.Text(c, song.Name).FontSize(13).FontWeight(onOff(active, 700, 500)).
						TextColor(onOff(active, pal.accent, pal.text)).SingleLine()
					ui.Text(c, song.ArtistText()).FontSize(11).TextColor(pal.muted).SingleLine()
				})
				ui.Text(c, neteaseFormatDuration(song.Duration)).FontSize(11.5).TextColor(pal.faint).SingleLine()
				if row.Hovered() {
					if iconButton(c.Key(fmt.Sprintf("nqi-rm:%d", i)), iconClose, 12, pal.muted, "移出列表").Clicked() {
						removed = true
						a.neteaseRemoveFromQueue(i)
					}
				}
			})
			row.HandleInput(func(ev ui.InputEvent) bool {
				if ev.Kind == ui.InputPointerDown && ev.Button == 0 && !removed {
					p.queueIdx = i
					a.neteaseLoadCurrent(0, true)
					return true
				}
				return false
			})
		}).Grow(1).MinHeight(0)
	})
}
