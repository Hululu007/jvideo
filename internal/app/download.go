package app

import (
	"context"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"douyin/internal/dy"
)

type downloadKind int

const (
	downloadVideo downloadKind = iota
	downloadAlbumAll
	downloadAlbumCurrent
	downloadLiveClip
)

type downloadState int

const (
	dlRunning downloadState = iota
	dlDone
	dlFailed
	dlCanceled
)

const (
	downloadDoneDismissAfter = 6 * time.Second
	maxVisibleDownloadCards  = 3
)

type downloadConfirm struct {
	slot         *slot
	kind         downloadKind
	dir          string
	defaultDir   string
	photoIdx     int
	setAsDefault bool
}

type downloadTask struct {
	id           int
	slot         *slot
	kind         downloadKind
	title        string
	dir          string
	dirLabel     string
	destPath     string
	revealFile   bool
	photoIdx     int
	startedAt    time.Time
	lastSampleAt time.Time
	lastSampleB  int64
	downloaded   int64
	total        int64 // -1 when Content-Length is unknown
	itemsDone    int
	itemsTotal   int
	speedBPS     float64
	state        downloadState
	errText      string
	dismissAt    time.Time
	cancel       context.CancelFunc

	atomicDownloaded atomic.Int64
	atomicTotal      atomic.Int64
	progressPending  atomic.Bool
}

func (a *app) downloadNow() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

// resolvedDownloadDir returns the effective Douyin download root directory, a
// short display label ("下载" for the default ~/Downloads folder, or the folder
// basename for a custom directory), and whether a custom directory is active.
func (a *app) resolvedDownloadDir() (dir, label string, custom bool, err error) {
	if raw := strings.TrimSpace(a.downloadDir); raw != "" {
		cleaned := filepath.Clean(raw)
		base := filepath.Base(cleaned)
		if base == "" || base == "." || base == string(filepath.Separator) {
			base = cleaned
		}
		return cleaned, base, true, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", "下载", false, err
	}
	return filepath.Join(home, "Downloads"), "下载", false, nil
}

func (a *app) downloadDirLabel() string {
	_, label, _, _ := a.resolvedDownloadDir()
	if label == "" {
		return "下载"
	}
	return label
}

func (a *app) downloadMenuLabel(isAlbum bool) string {
	label := a.downloadDirLabel()
	if isAlbum {
		return "保存全部图片到「" + label + "」"
	}
	if label == "下载" {
		return "下载到「下载」文件夹"
	}
	return "下载到「" + label + "」"
}

func (a *app) chooseDownloadDir(defaultPath string, onPicked func(string)) {
	if a.pickingDownloadDir {
		return
	}
	a.pickingDownloadDir = true
	win := a.win
	pickFn := a.pickDownloadDirFn
	startPath := defaultPath
	if startPath != "" {
		if info, err := os.Stat(startPath); err != nil || !info.IsDir() {
			if home, herr := os.UserHomeDir(); herr == nil {
				startPath = home
			} else {
				startPath = ""
			}
		}
	}
	go func() {
		var picked string
		var err error
		if pickFn != nil {
			picked, err = pickFn("选择抖音下载目录", startPath)
		} else {
			paths, derr := mygo.Dialog.Open(mygo.OpenDialogOptions{
				Parent:            win,
				Title:             "选择抖音下载目录",
				DefaultPath:       startPath,
				ButtonLabel:       "选择此文件夹",
				Directory:         true,
				CreateDirectories: true,
			})
			err = derr
			if len(paths) > 0 {
				picked = paths[0]
			}
		}
		a.post(func() {
			a.pickingDownloadDir = false
			if err != nil {
				a.toast = "选择目录失败：" + err.Error()
				return
			}
			picked = strings.TrimSpace(picked)
			if picked == "" {
				return
			}
			if onPicked != nil {
				onPicked(filepath.Clean(picked))
			}
		})
	}()
}

func (a *app) openDownloadPath(target string, reveal bool) {
	if target == "" {
		return
	}
	if a.openDownloadPathFn != nil {
		if err := a.openDownloadPathFn(target, reveal); err != nil {
			a.toast = "打不开文件夹：" + err.Error()
		}
		return
	}
	if !reveal {
		_ = os.MkdirAll(target, 0o755)
		if err := mygo.Shell.OpenPath(target); err != nil {
			a.toast = "打不开文件夹：" + err.Error()
		}
		return
	}
	mygo.Shell.ShowItemInFolder(target)
}

func (a *app) activeDownloadFor(s *slot) *downloadTask {
	if s == nil {
		return nil
	}
	for i := len(a.downloads) - 1; i >= 0; i-- {
		t := a.downloads[i]
		if t.slot == s && t.state == dlRunning {
			return t
		}
	}
	return nil
}

// requestDownload is the UI entry point for every Douyin download button/menu.
// By default it opens a confirmation dialog showing the target filename and
// directory before starting the transfer; if the user disabled confirmation in
// Settings it starts immediately.
func (a *app) requestDownload(s *slot, kind downloadKind) {
	if s == nil || !canSave(s) {
		return
	}
	photoIdx := 0
	switch kind {
	case downloadVideo:
		if s.v.IsAlbum() {
			kind = downloadAlbumAll
		} else if a.c == nil {
			return
		}
	case downloadAlbumAll:
		if !s.v.IsAlbum() {
			return
		}
	case downloadAlbumCurrent:
		if !s.v.IsAlbum() {
			return
		}
		_, photoIdx = s.photoAt()
	case downloadLiveClip:
		ph, idx := s.photoAt()
		if !ph.IsLive() || a.c == nil {
			return
		}
		photoIdx = idx
	}
	dir, _, _, err := a.resolvedDownloadDir()
	if err != nil {
		s.saved = "下载失败：" + err.Error()
		a.toast = s.saved
		return
	}
	if a.downloadConfirmOff {
		a.startDownload(s, kind, dir, photoIdx)
		return
	}
	a.dlConfirm = &downloadConfirm{
		slot:       s,
		kind:       kind,
		dir:        dir,
		defaultDir: dir,
		photoIdx:   photoIdx,
	}
}

func (a *app) dirDisplayLabel(dir string) string {
	home, err := os.UserHomeDir()
	if err == nil && filepath.Clean(dir) == filepath.Clean(filepath.Join(home, "Downloads")) {
		return "下载"
	}
	base := filepath.Base(filepath.Clean(dir))
	if base == "" || base == "." || base == string(filepath.Separator) {
		return dir
	}
	return base
}

func (a *app) startDownload(s *slot, kind downloadKind, dir string, photoIdx int) {
	if s == nil || s.saved == "保存中…" {
		return
	}
	dir = strings.TrimSpace(dir)
	if dir == "" {
		var err error
		dir, _, _, err = a.resolvedDownloadDir()
		if err != nil {
			s.saved = "下载失败：" + err.Error()
			a.toast = s.saved
			return
		}
	}
	dir = filepath.Clean(dir)
	dirLabel := a.dirDisplayLabel(dir)

	switch kind {
	case downloadVideo:
		if s.v.IsAlbum() {
			a.startDownload(s, downloadAlbumAll, dir, 0)
			return
		}
		if a.c == nil {
			return
		}
		u := videoQuality(s.v, a.quality).URL
		name := fileName("抖音", s.v)
		dst := filepath.Join(dir, name)
		ctx, cancel := context.WithCancel(context.Background())
		task := a.registerDownload(&downloadTask{
			slot:       s,
			kind:       downloadVideo,
			title:      name,
			dir:        dir,
			dirLabel:   dirLabel,
			destPath:   dst,
			revealFile: true,
			startedAt:  a.downloadNow(),
			total:      -1,
			state:      dlRunning,
			cancel:     cancel,
		})
		s.saved = "保存中…"
		download := a.c.DownloadWithProgress
		go func() {
			err := download(ctx, u, dst, func(p dy.DownloadProgress) {
				task.atomicDownloaded.Store(p.Downloaded)
				task.atomicTotal.Store(p.Total)
				if task.progressPending.CompareAndSwap(false, true) {
					a.post(func() {
						task.progressPending.Store(false)
						if task.state != dlRunning {
							return
						}
						task.updateBytes(a.downloadNow(), task.atomicDownloaded.Load(), task.atomicTotal.Load())
					})
				}
			})
			a.post(func() {
				wasCanceled := errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled
				cancel()
				if wasCanceled {
					task.state = dlCanceled
					s.saved = ""
					a.removeDownloadTask(task)
					a.toast = "已取消下载"
					return
				}
				if err != nil {
					task.state = dlFailed
					task.errText = err.Error()
					s.saved = "下载失败：" + err.Error()
					a.toast = s.saved
					return
				}
				if dl := task.atomicDownloaded.Load(); dl > task.downloaded {
					task.downloaded = dl
				}
				if tot := task.atomicTotal.Load(); tot > 0 {
					task.total = tot
				} else if task.downloaded > 0 {
					task.total = task.downloaded
				}
				task.state = dlDone
				s.saved = "已存到 " + dirLabel + "/" + filepath.Base(dst)
				a.toast = s.saved
			})
		}()

	case downloadAlbumAll, downloadAlbumCurrent:
		if !s.v.IsAlbum() {
			return
		}
		ps := s.photos()
		n, from := len(ps), 0
		if kind == downloadAlbumCurrent {
			if photoIdx < 0 || photoIdx >= n {
				_, photoIdx = s.photoAt()
			}
			from = photoIdx
			ps = ps[from : from+1]
		}
		albumFolder := albumDir("抖音", s.v)
		albumPath := filepath.Join(dir, albumFolder)
		ctx, cancel := context.WithCancel(context.Background())
		task := a.registerDownload(&downloadTask{
			slot:       s,
			kind:       kind,
			title:      albumFolder,
			dir:        dir,
			dirLabel:   dirLabel,
			destPath:   albumPath,
			revealFile: false,
			photoIdx:   from,
			startedAt:  a.downloadNow(),
			itemsTotal: len(ps),
			state:      dlRunning,
			cancel:     cancel,
		})
		savePhoto := a.saveImageToTemp
		s.saved = "保存中…"
		go func() {
			err := os.MkdirAll(albumPath, 0o755)
			saved := 0
			for i, ph := range ps {
				if err != nil {
					break
				}
				if ctx.Err() != nil {
					err = ctx.Err()
					break
				}
				var tmpPath string
				var head []byte
				var used string
				for _, candidate := range []string{photoSource(ph), ph.FallbackURL, ph.URL} {
					if candidate == "" || candidate == used {
						continue
					}
					used = candidate
					if tmpPath, head, err = savePhoto(ctx, candidate, albumPath); err == nil {
						break
					}
					if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, dy.ErrImageTooLarge) || ctx.Err() != nil {
						break
					}
				}
				if err == nil && ctx.Err() != nil {
					_ = os.Remove(tmpPath)
					err = ctx.Err()
				}
				if err == nil {
					dst := filepath.Join(albumPath, photoName(n, from+i, guessImageExt(used, head)))
					if err = os.Rename(tmpPath, dst); err != nil {
						_ = os.Remove(tmpPath)
					}
				}
				if err == nil {
					saved++
					doneCount := saved
					a.post(func() {
						if task.state == dlRunning {
							task.itemsDone = doneCount
						}
					})
				}
			}
			a.post(func() {
				wasCanceled := errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled
				cancel()
				if wasCanceled {
					task.state = dlCanceled
					s.saved = ""
					a.removeDownloadTask(task)
					a.toast = "已取消下载"
					return
				}
				if err != nil {
					log.Printf("douyin: saved %d of %d pictures of %s: %v", saved, len(ps), s.v.ID, err)
					task.state = dlFailed
					task.errText = err.Error()
					s.saved = "下载失败：" + err.Error()
					a.toast = s.saved
					return
				}
				task.itemsDone = saved
				task.state = dlDone
				s.saved = fmt.Sprintf("已存到 %s/%s（%d 张）", dirLabel, filepath.Base(albumPath), saved)
				a.toast = s.saved
			})
		}()

	case downloadLiveClip:
		ps := s.photos()
		if photoIdx < 0 || photoIdx >= len(ps) {
			_, photoIdx = s.photoAt()
		}
		if photoIdx < 0 || photoIdx >= len(ps) {
			return
		}
		ph := ps[photoIdx]
		if !ph.IsLive() || a.c == nil {
			return
		}
		albumFolder := albumDir("抖音", s.v)
		albumPath := filepath.Join(dir, albumFolder)
		clipName := photoName(len(ps), photoIdx, ".mp4")
		dst := filepath.Join(albumPath, clipName)
		ctx, cancel := context.WithCancel(context.Background())
		task := a.registerDownload(&downloadTask{
			slot:       s,
			kind:       downloadLiveClip,
			title:      albumFolder + "/" + clipName,
			dir:        dir,
			dirLabel:   dirLabel,
			destPath:   dst,
			revealFile: true,
			photoIdx:   photoIdx,
			startedAt:  a.downloadNow(),
			total:      -1,
			state:      dlRunning,
			cancel:     cancel,
		})
		download := a.c.DownloadWithProgress
		s.saved = "保存中…"
		go func() {
			err := download(ctx, ph.LiveVideoURL, dst, func(p dy.DownloadProgress) {
				task.atomicDownloaded.Store(p.Downloaded)
				task.atomicTotal.Store(p.Total)
				if task.progressPending.CompareAndSwap(false, true) {
					a.post(func() {
						task.progressPending.Store(false)
						if task.state != dlRunning {
							return
						}
						task.updateBytes(a.downloadNow(), task.atomicDownloaded.Load(), task.atomicTotal.Load())
					})
				}
			})
			a.post(func() {
				wasCanceled := errors.Is(err, context.Canceled) || ctx.Err() == context.Canceled
				cancel()
				if wasCanceled {
					task.state = dlCanceled
					s.saved = ""
					a.removeDownloadTask(task)
					a.toast = "已取消下载"
					return
				}
				if err != nil {
					log.Printf("douyin: 实况 clip %d of %s: %v", photoIdx+1, s.v.ID, err)
					task.state = dlFailed
					task.errText = err.Error()
					s.saved = "下载失败：" + err.Error()
					a.toast = s.saved
					return
				}
				if dl := task.atomicDownloaded.Load(); dl > task.downloaded {
					task.downloaded = dl
				}
				if tot := task.atomicTotal.Load(); tot > 0 {
					task.total = tot
				} else if task.downloaded > 0 {
					task.total = task.downloaded
				}
				task.state = dlDone
				s.saved = "已存到 " + dirLabel + "/" + filepath.Base(albumPath) + "/" + filepath.Base(dst)
				a.toast = s.saved
			})
		}()
	}
}

func (a *app) registerDownload(t *downloadTask) *downloadTask {
	a.nextDownloadID++
	t.id = a.nextDownloadID
	// Drop any old finished/failed card for the same slot so re-downloading stays tidy.
	a.downloads = slices.DeleteFunc(a.downloads, func(existing *downloadTask) bool {
		return existing.slot == t.slot && existing.state != dlRunning
	})
	a.downloads = append(a.downloads, t)
	return t
}

func (a *app) removeDownloadTask(target *downloadTask) {
	a.downloads = slices.DeleteFunc(a.downloads, func(t *downloadTask) bool { return t == target })
}

func (t *downloadTask) updateBytes(now time.Time, downloaded, total int64) {
	t.downloaded = downloaded
	if total >= 0 {
		t.total = total
	}
	if t.lastSampleAt.IsZero() {
		t.lastSampleAt = now
		t.lastSampleB = downloaded
		if downloaded > 0 {
			if elapsed := now.Sub(t.startedAt); elapsed >= 100*time.Millisecond {
				t.speedBPS = float64(downloaded) / elapsed.Seconds()
			}
		}
		return
	}
	dt := now.Sub(t.lastSampleAt)
	dB := downloaded - t.lastSampleB
	if dt >= 150*time.Millisecond && dB > 0 {
		inst := float64(dB) / dt.Seconds()
		if t.speedBPS <= 0 {
			t.speedBPS = inst
		} else {
			t.speedBPS = 0.35*inst + 0.65*t.speedBPS
		}
		t.lastSampleAt = now
		t.lastSampleB = downloaded
		return
	}
	if t.speedBPS <= 0 && downloaded > 0 {
		if elapsed := now.Sub(t.startedAt); elapsed >= 150*time.Millisecond {
			t.speedBPS = float64(downloaded) / elapsed.Seconds()
		}
	}
}

func (t *downloadTask) progress() (fraction float64, known bool) {
	if t.state == dlDone {
		return 1, true
	}
	if t.itemsTotal > 0 {
		return max(0, min(1, float64(t.itemsDone)/float64(t.itemsTotal))), true
	}
	if t.total > 0 {
		return max(0, min(1, float64(t.downloaded)/float64(t.total))), true
	}
	return 0, false
}

func (t *downloadTask) eta(now time.Time) time.Duration {
	if t.state != dlRunning {
		return 0
	}
	if t.itemsTotal > 1 {
		if t.itemsDone <= 0 || t.itemsDone >= t.itemsTotal {
			return 0
		}
		elapsed := now.Sub(t.startedAt)
		if elapsed < 200*time.Millisecond {
			return 0
		}
		return time.Duration(float64(elapsed) / float64(t.itemsDone) * float64(t.itemsTotal-t.itemsDone))
	}
	if t.total > 0 && t.downloaded > 0 && t.downloaded < t.total {
		speed := t.speedBPS
		if speed <= 0 {
			if elapsed := now.Sub(t.startedAt).Seconds(); elapsed >= 0.2 {
				speed = float64(t.downloaded) / elapsed
			}
		}
		if speed > 1 {
			remSec := float64(t.total-t.downloaded) / speed
			return time.Duration(remSec * float64(time.Second))
		}
	}
	return 0
}

func (t *downloadTask) summaryLine(now time.Time) (left, right string) {
	if t.itemsTotal > 0 {
		left = fmt.Sprintf("已完成 %d / %d 张", t.itemsDone, t.itemsTotal)
		if eta := t.eta(now); eta > 0 {
			right = formatETA(eta)
		} else if t.itemsDone == 0 {
			right = "准备中…"
		}
		return left, right
	}
	switch {
	case t.total > 0:
		left = formatBytes(t.downloaded) + " / " + formatBytes(t.total)
	case t.downloaded > 0:
		left = "已下载 " + formatBytes(t.downloaded)
	default:
		left = "连接中…"
	}
	if t.speedBPS > 0 {
		left += " · " + formatSpeed(t.speedBPS)
	}
	if eta := t.eta(now); eta > 0 {
		right = formatETA(eta)
	} else if t.total > 0 && t.downloaded > 0 && t.downloaded < t.total {
		right = "估算剩余时间…"
	}
	return left, right
}

func (t *downloadTask) tooltipSummary(now time.Time) string {
	frac, known := t.progress()
	var parts []string
	if known {
		parts = append(parts, fmt.Sprintf("下载中 %d%%", int(math.Round(frac*100))))
	} else {
		parts = append(parts, "保存中…")
	}
	if t.speedBPS > 0 {
		parts = append(parts, formatSpeed(t.speedBPS))
	}
	if eta := t.eta(now); eta > 0 {
		parts = append(parts, formatETA(eta))
	}
	return strings.Join(parts, " · ")
}

func formatBytes(n int64) string {
	if n < 0 {
		n = 0
	}
	const (
		kb = 1024.0
		mb = 1024.0 * kb
		gb = 1024.0 * mb
	)
	f := float64(n)
	switch {
	case f >= gb:
		return fmt.Sprintf("%.2f GB", f/gb)
	case f >= mb:
		return fmt.Sprintf("%.1f MB", f/mb)
	case f >= kb:
		return fmt.Sprintf("%.0f KB", f/kb)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func formatSpeed(bps float64) string {
	if bps <= 0 {
		return ""
	}
	const (
		kb = 1024.0
		mb = 1024.0 * kb
	)
	switch {
	case bps >= mb:
		return fmt.Sprintf("%.1f MB/s", bps/mb)
	case bps >= kb:
		return fmt.Sprintf("%.0f KB/s", bps/kb)
	default:
		return fmt.Sprintf("%.0f B/s", bps)
	}
}

func formatETA(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d < time.Second {
		return "即将完成"
	}
	totalSecs := int(math.Ceil(d.Seconds()))
	if totalSecs < 60 {
		return fmt.Sprintf("约剩 %d 秒", totalSecs)
	}
	mins := totalSecs / 60
	secs := totalSecs % 60
	if mins < 60 {
		if secs == 0 {
			return fmt.Sprintf("约剩 %d 分钟", mins)
		}
		return fmt.Sprintf("约剩 %d 分 %d 秒", mins, secs)
	}
	hours := mins / 60
	remMins := mins % 60
	if remMins == 0 {
		return fmt.Sprintf("约剩 %d 小时", hours)
	}
	return fmt.Sprintf("约剩 %d 小时 %d 分", hours, remMins)
}

func downloadConfirmMeta(dc *downloadConfirm, quality string) (title, targetLabel, targetValue, detail string) {
	s := dc.slot
	switch dc.kind {
	case downloadAlbumAll:
		n := len(s.photos())
		return "确认保存全部图片", "保存文件夹", albumDir("抖音", s.v), fmt.Sprintf("共 %d 张图片", n)
	case downloadAlbumCurrent:
		n := len(s.photos())
		return "确认保存当前图片", "保存文件夹", albumDir("抖音", s.v), fmt.Sprintf("第 %d / %d 张图片", dc.photoIdx+1, n)
	case downloadLiveClip:
		n := len(s.photos())
		clip := albumDir("抖音", s.v) + "/" + photoName(n, dc.photoIdx, ".mp4")
		return "确认保存实况视频", "保存文件", clip, fmt.Sprintf("第 %d 张实况视频", dc.photoIdx+1)
	default:
		q := videoQuality(s.v, quality).Name
		if q == "" {
			q = "智能"
		}
		return "确认下载视频", "文件名", fileName("抖音", s.v), "清晰度：" + q
	}
}

// downloadConfirmDialog asks the user to confirm the target filename and
// folder before starting a Douyin download.
func (a *app) downloadConfirmDialog(c *ui.Context) {
	dc := a.dlConfirm
	if dc == nil || dc.slot == nil {
		return
	}
	open := true
	winW, _ := c.Size()
	panelW := float32(440)
	if winW > 0 {
		panelW = min(panelW, max(260, winW-24))
	}
	title, targetLabel, targetValue, detail := downloadConfirmMeta(dc, a.quality)
	ui.DialogBase(c.Key("download-confirm"), &open, func(back, panel ui.Element) {
		back.Background(ui.RGBA(0, 0, 0, 0.45))
		panel.Width(panelW).Padding(20, 22, 20, 22).Gap(14).Radius(14).Background(pal.popover).
			Border(1, pal.popoverBd).Shadow(0, 10, 30, -6, pal.cardShadow).Label(title)
		dlgTheme := *c.Theme()
		dlgTheme.Background = pal.popover
		ui.Themed(c, &dlgTheme).Background(ui.Transparent).Gap(14).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, iconDownload).Size(17, 17).TextColor(pal.accent)
				ui.Text(c, title).FontSize(16).FontWeight(700).TextColor(pal.strong).Grow(1)
				if iconButton(c.Key("dl-confirm-x"), iconClose, 16, pal.muted, "取消下载").Clicked() {
					open = false
				}
			})

			ui.Column(c).Gap(10).Padding(12, 14).Radius(10).Background(pal.hover).Children(func() {
				author := strings.TrimSpace(dc.slot.v.Author)
				desc := strings.TrimSpace(dc.slot.v.Desc)
				if author != "" || desc != "" {
					ui.Column(c).Gap(3).Children(func() {
						if author != "" {
							ui.Text(c, "@"+author+" · "+detail).FontSize(13).FontWeight(600).TextColor(pal.strong).SingleLine()
						} else {
							ui.Text(c, detail).FontSize(13).FontWeight(600).TextColor(pal.strong).SingleLine()
						}
						if desc != "" {
							ui.Text(c, desc).FontSize(12).TextColor(pal.muted).MaxLines(2)
						}
					})
				} else {
					ui.Text(c, detail).FontSize(13).FontWeight(600).TextColor(pal.strong).SingleLine()
				}

				ui.Box(c).Height(1).Background(pal.hairline)

				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, targetLabel).FontSize(11.5).TextColor(pal.faint)
					ui.Text(c, targetValue).FontSize(12.5).FontWeight(500).TextColor(pal.text).MaxLines(2)
				})

				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Column(c).Gap(2).Grow(1).Shrink(1).MinWidth(0).Children(func() {
						ui.Text(c, "保存位置").FontSize(11.5).TextColor(pal.faint)
						ui.Text(c, dc.dir).FontSize(12.5).TextColor(pal.text).MaxLines(2)
					})
					changeBtn := ui.ButtonBase(c.Key("dl-confirm-dir")).Height(28).PaddingX(10).Radius(7).
						Center().FocusRing(false).Label("更改保存目录").Disabled(a.pickingDownloadDir)
					changeBtn.Background(onOff(changeBtn.Hovered(), pal.press, pal.raised)).Border(1, pal.hairline).Children(func() {
						ui.Text(c, onOff(a.pickingDownloadDir, "选择中…", "更改目录")).FontSize(12).TextColor(pal.text).SingleLine()
					})
					if changeBtn.Clicked() {
						a.chooseDownloadDir(dc.dir, func(picked string) {
							if a.dlConfirm == dc {
								dc.dir = picked
							}
						})
					}
				})
			})

			if filepath.Clean(dc.dir) != filepath.Clean(dc.defaultDir) {
				ui.Checkbox(c.Key("dl-confirm-default"), &dc.setAsDefault, "同时设为默认下载目录").
					Label("同时设为默认下载目录")
			}

			ui.Row(c).Gap(8).Justify(ui.End).AlignItems(ui.Center).Margin(2, 0, 0, 0).Children(func() {
				cancelBtn := ui.ButtonBase(c.Key("dl-confirm-cancel")).Height(32).PaddingX(14).Radius(8).
					Center().FocusRing(false).Label("取消")
				cancelBtn.Background(onOff(cancelBtn.Hovered(), pal.press, pal.hover)).Children(func() {
					ui.Text(c, "取消").FontSize(13).TextColor(pal.text).SingleLine()
				})
				if cancelBtn.Clicked() {
					open = false
				}

				startBtn := ui.ButtonBase(c.Key("dl-confirm-ok")).Height(32).PaddingX(16).Radius(8).
					Center().FocusRing(false).Label("开始下载")
				startBtn.Background(onOff(startBtn.Hovered(), pal.accent.Alpha(0.9), pal.accent)).Children(func() {
					ui.Text(c, "开始下载").FontSize(13).FontWeight(600).TextColor(white).SingleLine()
				})
				if startBtn.Clicked() {
					chosenDir := dc.dir
					saveDefault := dc.setAsDefault
					slot := dc.slot
					kind := dc.kind
					photoIdx := dc.photoIdx
					open = false
					a.dlConfirm = nil
					if saveDefault && chosenDir != "" {
						a.downloadDir = chosenDir
						a.saveSettings()
					}
					a.startDownload(slot, kind, chosenDir, photoIdx)
				}
			})
		})
	})
	if !open {
		a.dlConfirm = nil
	}
}

// downloadProgressOverlay shows active and recently finished Douyin downloads
// in the top-right corner with progress bar, speed, and estimated remaining
// time so slow transfers always give clear feedback.
func (a *app) downloadProgressOverlay(c *ui.Context) {
	if len(a.downloads) == 0 {
		return
	}
	uiNow := c.Now()
	nextWake := time.Duration(0)
	hasIndeterminate := false

	kept := a.downloads[:0]
	for _, t := range a.downloads {
		if t.state == dlDone {
			if t.dismissAt.IsZero() {
				t.dismissAt = uiNow.Add(downloadDoneDismissAfter)
			}
			rem := t.dismissAt.Sub(uiNow)
			if rem <= 0 {
				continue
			}
			if nextWake == 0 || rem < nextWake {
				nextWake = rem
			}
		} else if t.state == dlRunning {
			if _, known := t.progress(); !known {
				hasIndeterminate = true
			}
		}
		kept = append(kept, t)
	}
	a.downloads = kept
	if len(a.downloads) == 0 {
		return
	}
	if hasIndeterminate {
		c.After(80 * time.Millisecond)
	} else if nextWake > 0 {
		c.After(nextWake)
	}

	winW, _ := c.Size()
	cardW := float32(316)
	if winW > 0 {
		cardW = min(cardW, max(230, winW-32))
	}
	trackW := cardW - 24
	top := float32(60)
	if a.theater || a.portrait {
		top = 14
	}
	startIdx := 0
	if len(a.downloads) > maxVisibleDownloadCards {
		startIdx = len(a.downloads) - maxVisibleDownloadCards
	}
	now := a.downloadNow()
	ui.Column(c.Key("download-progress-overlay")).Absolute().Top(top).Right(16).Width(cardW).Gap(8).Children(func() {
		for _, t := range a.downloads[startIdx:] {
			t := t
			ui.Column(c.Key(fmt.Sprintf("dl-card-%d", t.id))).Width(cardW).Padding(10, 12).Gap(7).
				Radius(12).Background(pal.popover).Border(1, pal.popoverBd).
				Shadow(0, 8, 24, -4, pal.cardShadow).Children(func() {
				switch t.state {
				case dlRunning:
					frac, known := t.progress()
					heading := "正在下载"
					if t.itemsTotal > 0 {
						heading = "正在保存图片"
					}
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, iconDownload).Size(14, 14).TextColor(pal.accent)
						ui.Text(c, heading).FontSize(12.5).FontWeight(600).TextColor(pal.strong).Grow(1)
						if known {
							ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(frac*100)))).
								FontSize(12.5).FontWeight(700).TextColor(pal.strong).SingleLine()
						}
						cancelBtn := ui.ButtonBase(c.Key(fmt.Sprintf("dl-cancel-%d", t.id))).Height(22).PaddingX(7).
							Radius(6).Center().FocusRing(false).Label("取消下载")
						if cancelBtn.Hovered() {
							cancelBtn.Background(pal.hover)
						}
						cancelBtn.Children(func() {
							ui.Text(c, "取消").FontSize(11.5).TextColor(pal.muted).SingleLine()
						})
						if cancelBtn.Clicked() && t.cancel != nil {
							t.cancel()
						}
					})
					ui.Text(c, t.title).FontSize(12).TextColor(pal.muted).SingleLine()
					ui.Box(c).Width(trackW).Height(6).Radius(3).Clip().Background(pal.hover).Children(func() {
						if known {
							fillW := max(float32(0), min(trackW, trackW*float32(frac)))
							if fillW > 0 {
								ui.Box(c).Width(fillW).Height(6).Radius(3).Background(pal.accent)
							}
						} else {
							segW := trackW * 0.32
							phase := math.Mod(float64(uiNow.UnixMilli()%1200)/1200.0, 1.0)
							offsetX := float32(phase)*(trackW+segW) - segW
							ui.Box(c).Absolute().Left(offsetX).Top(0).Width(segW).Height(6).Radius(3).Background(pal.accent)
						}
					})
					left, right := t.summaryLine(now)
					ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, left).FontSize(11.5).TextColor(pal.faint).SingleLine().Grow(1).Shrink(1).MinWidth(0)
						if right != "" {
							ui.Text(c, right).FontSize(11.5).FontWeight(600).TextColor(pal.accent).SingleLine()
						}
					})

				case dlDone:
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, iconCheck).Size(14, 14).TextColor(pal.accent)
						ui.Text(c, "下载完成").FontSize(12.5).FontWeight(600).TextColor(pal.strong).Grow(1)
						openBtn := ui.ButtonBase(c.Key(fmt.Sprintf("dl-open-%d", t.id))).Height(22).PaddingX(8).
							Radius(6).Center().FocusRing(false).Label("打开文件夹")
						openBtn.Background(onOff(openBtn.Hovered(), pal.press, pal.hover)).Children(func() {
							ui.Text(c, "打开文件夹").FontSize(11.5).TextColor(pal.text).SingleLine()
						})
						if openBtn.Clicked() {
							a.openDownloadPath(t.destPath, t.revealFile)
						}
						if iconButton(c.Key(fmt.Sprintf("dl-close-%d", t.id)), iconClose, 13, pal.muted, "关闭下载提示").Clicked() {
							a.removeDownloadTask(t)
						}
					})
					ui.Text(c, t.title+" · "+t.dirLabel).FontSize(11.5).TextColor(pal.muted).SingleLine()

				case dlFailed:
					ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, iconWarning).Size(14, 14).TextColor(pal.accent)
						ui.Text(c, "下载失败").FontSize(12.5).FontWeight(600).TextColor(pal.strong).Grow(1)
						if t.slot != nil {
							retryBtn := ui.ButtonBase(c.Key(fmt.Sprintf("dl-retry-%d", t.id))).Height(22).PaddingX(8).
								Radius(6).Center().FocusRing(false).Label("重试下载")
							retryBtn.Background(onOff(retryBtn.Hovered(), pal.press, pal.hover)).Children(func() {
								ui.Text(c, "重试").FontSize(11.5).TextColor(pal.text).SingleLine()
							})
							if retryBtn.Clicked() {
								slot, kind, dir, idx := t.slot, t.kind, t.dir, t.photoIdx
								a.removeDownloadTask(t)
								slot.saved = ""
								a.startDownload(slot, kind, dir, idx)
							}
						}
						if iconButton(c.Key(fmt.Sprintf("dl-close-%d", t.id)), iconClose, 13, pal.muted, "关闭下载提示").Clicked() {
							a.removeDownloadTask(t)
						}
					})
					ui.Text(c, t.errText).FontSize(11.5).TextColor(pal.muted).MaxLines(2)
				}
			})
		}
	})
}
