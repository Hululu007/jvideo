package app

import (
	"context"
	"fmt"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"douyin/internal/hub"
	"douyin/internal/media"
	"douyin/internal/netease"
)

// neteaseMaxAutoSkip caps consecutive automatic skips when VIP/copyright-gated
// or broken tracks fail to load, preventing infinite loops on bad queues.
const neteaseMaxAutoSkip = 5

// neteaseAudioPlayer abstracts *media.Music so playback tests run headless.
type neteaseAudioPlayer interface {
	Play()
	Pause()
	Playing() bool
	Seek(time.Duration)
	SetLoop(bool)
	OnEnd(func())
	Ended() bool
	SetMuted(bool)
	SetVolume(float64)
	SetLoudnessNorm(bool)
	Position() time.Duration
	Duration() time.Duration
	Err() error
	Close()
}

// neteasePlayMode selects queue advance behavior when a track finishes.
type neteasePlayMode uint8

const (
	neteaseModeListLoop neteasePlayMode = iota
	neteaseModeSingleLoop
	neteaseModeShuffle
)

func (m neteasePlayMode) label() string {
	switch m {
	case neteaseModeSingleLoop:
		return "单曲循环"
	case neteaseModeShuffle:
		return "随机播放"
	default:
		return "列表循环"
	}
}

type neteasePlayer struct {
	queue    []netease.Song
	queueIdx int
	playMode neteasePlayMode
	quality  netease.Quality

	current    *netease.Song
	stream     netease.SongURL
	audio      neteaseAudioPlayer
	paused     bool
	resume     time.Duration // where to pick up once reopened after tray hibernation
	loading    bool
	err        string
	loadGen    int
	loadCancel context.CancelFunc
	skipStreak int // consecutive auto-skips on playback failure in the current run

	// Progress scrubber state
	dragging bool
	dragAt   float32

	// Synced lyrics state
	lyrics        []netease.LyricLine
	lyricsLoading bool
	lyricsSongID  int64
	lyricsGen     int
	showTrans     bool
	lyricList     ui.ListState
	lastLyricIdx  int

	queueList ui.ListState
}

func newNeteasePlayer(q netease.Quality) *neteasePlayer {
	if q == "" {
		q = netease.QualityExHigh
	}
	return &neteasePlayer{
		queueIdx:     -1,
		quality:      q,
		showTrans:    true,
		lastLyricIdx: -1,
	}
}

func (a *app) neteaseHasTrack() bool {
	return a.netease != nil && a.netease.player != nil && a.netease.player.current != nil
}

func (a *app) neteasePlaying() bool {
	if a.netease == nil || a.netease.player == nil {
		return false
	}
	p := a.netease.player
	return p.audio != nil && p.audio.Playing() && !p.paused
}

func (a *app) neteasePosition() time.Duration {
	if a.netease == nil || a.netease.player == nil {
		return 0
	}
	p := a.netease.player
	if p.audio != nil {
		return p.audio.Position()
	}
	return p.resume
}

func (a *app) neteaseDuration() time.Duration {
	if a.netease == nil || a.netease.player == nil {
		return 0
	}
	p := a.netease.player
	if p.audio != nil {
		if d := p.audio.Duration(); d > 0 {
			return d
		}
	}
	if p.stream.Duration > 0 {
		return p.stream.Duration
	}
	if p.current != nil {
		return p.current.Duration
	}
	return 0
}

// neteasePlayQueue replaces the play queue with songs and starts playing at idx.
func (a *app) neteasePlayQueue(songs []netease.Song, idx int) {
	if len(songs) == 0 {
		return
	}
	if idx < 0 || idx >= len(songs) {
		idx = 0
	}
	n := a.ensureNetease()
	p := n.player
	p.queue = append([]netease.Song(nil), songs...)
	p.queueIdx = idx
	p.skipStreak = 0
	a.neteaseLoadCurrent(0, true)
}

// neteasePlayQueueIndex switches playback directly to track idx in the current queue.
func (a *app) neteasePlayQueueIndex(idx int) {
	n := a.netease
	if n == nil || n.player == nil || idx < 0 || idx >= len(n.player.queue) {
		return
	}
	n.player.queueIdx = idx
	n.player.skipStreak = 0
	a.neteaseLoadCurrent(0, true)
}

// neteasePlaySong plays a single song, reusing it if already in queue or inserting it next.
func (a *app) neteasePlaySong(song netease.Song) {
	n := a.ensureNetease()
	p := n.player
	p.skipStreak = 0
	for i, s := range p.queue {
		if s.ID == song.ID && song.ID > 0 {
			p.queueIdx = i
			a.neteaseLoadCurrent(0, true)
			return
		}
	}
	if len(p.queue) == 0 {
		p.queue = []netease.Song{song}
		p.queueIdx = 0
	} else {
		insertAt := min(len(p.queue), max(0, p.queueIdx+1))
		p.queue = append(p.queue[:insertAt], append([]netease.Song{song}, p.queue[insertAt:]...)...)
		p.queueIdx = insertAt
	}
	a.neteaseLoadCurrent(0, true)
}

func (a *app) neteaseLoadCurrent(seekTo time.Duration, play bool) {
	n := a.netease
	if n == nil || n.svc == nil || n.player == nil {
		return
	}
	p := n.player
	if p.queueIdx < 0 || p.queueIdx >= len(p.queue) {
		return
	}
	song := p.queue[p.queueIdx]
	a.neteaseStopAudioOnly()

	p.resume = seekTo
	p.loadGen++
	gen := p.loadGen
	ctx, cancel := context.WithCancel(context.Background())
	p.loadCancel = cancel
	sCopy := song
	p.current = &sCopy
	p.stream = netease.SongURL{}
	p.loading = true
	p.paused = !play
	p.err = ""
	a.syncNowPlaying()

	if p.lyricsSongID != song.ID {
		p.lyrics = nil
		p.lyricsSongID = song.ID
		p.lyricsLoading = true
		p.lastLyricIdx = -1
		p.lyricList = ui.ListState{}
		a.neteaseFetchLyrics(song.ID)
	}

	a.recordItem(hub.Item{
		Source:   hub.Netease,
		ID:       fmtSongID(song.ID),
		Title:    song.Name,
		Author:   song.ArtistText(),
		Cover:    song.CoverURL,
		Duration: song.Duration,
	})

	svc := n.svc
	quality := p.quality
	openFn := a.openNeteaseTrack
	if openFn == nil {
		openFn = func(ctx context.Context, rawURL string, opts media.StreamOptions) (neteaseAudioPlayer, error) {
			return media.OpenMusic(ctx, rawURL, opts, 0, 0)
		}
	}

	go func() {
		uCtx, uCancel := context.WithTimeout(ctx, neteaseRequestTimeout)
		su, err := svc.SongURL(uCtx, song.ID, quality)
		uCancel()
		if err != nil || strings.TrimSpace(su.URL) == "" {
			errMsg := "该歌曲暂无可用音源（可能需要网易云会员或版权受限）"
			if err != nil {
				errMsg = err.Error()
			}
			a.post(func() {
				if a.netease != n || p.loadGen != gen {
					return
				}
				a.neteaseHandleLoadError(song, play, errMsg, false)
			})
			return
		}
		opts := svc.MediaOptions()
		opts.LoudnessNorm = loudnessNormNow.Load()
		oCtx, oCancel := context.WithTimeout(ctx, 20*time.Second)
		ap, oerr := openFn(oCtx, su.URL, opts)
		oCancel()
		if oerr != nil {
			a.post(func() {
				if a.netease != n || p.loadGen != gen {
					return
				}
				a.neteaseHandleLoadError(song, play, oerr.Error(), true)
			})
			return
		}
		a.post(func() {
			if a.netease != n || p.loadGen != gen {
				ap.Close()
				return
			}
			p.loading = false
			p.skipStreak = 0
			p.stream = su
			p.audio = ap
			ap.SetLoop(p.playMode == neteaseModeSingleLoop)
			ap.SetLoudnessNorm(loudnessNormNow.Load())
			ap.SetMuted(a.muted)
			ap.SetVolume(a.loudness())
			ap.OnEnd(func() {
				a.post(func() {
					if a.netease != n || p.loadGen != gen {
						return
					}
					a.neteaseOnTrackEnded()
				})
			})
			if seekTo > 0 {
				ap.Seek(seekTo)
			}
			if !p.paused {
				ap.Play()
			}
			a.syncNowPlaying()
			if su.FreeTrial {
				a.toast = "当前为 VIP 歌曲试听片段"
			}
		})
	}()
}

// neteaseHandleLoadError records a playback load failure and, when actively
// playing a multi-track queue outside single-loop mode, automatically skips to
// the next track up to neteaseMaxAutoSkip consecutive failures.
func (a *app) neteaseHandleLoadError(song netease.Song, play bool, errMsg string, openFailed bool) {
	n := a.netease
	if n == nil || n.player == nil {
		return
	}
	p := n.player
	p.loading = false
	p.err = errMsg
	wantPlay := play && !p.paused
	p.paused = true

	if wantPlay && p.playMode != neteaseModeSingleLoop && len(p.queue) > 1 {
		maxSkips := min(neteaseMaxAutoSkip, len(p.queue)-1)
		if p.skipStreak < maxSkips {
			p.skipStreak++
			if name := strings.TrimSpace(song.Name); name != "" {
				a.toast = fmt.Sprintf("「%s」无法播放，已自动跳至下一首：%s", name, errMsg)
			} else {
				a.toast = "当前歌曲无法播放，已自动跳至下一首：" + errMsg
			}
			p.queueIdx = (p.queueIdx + 1) % len(p.queue)
			a.neteaseLoadCurrent(0, true)
			return
		}
	}
	if p.skipStreak > 0 {
		tried := p.skipStreak + 1
		p.skipStreak = 0
		a.toast = fmt.Sprintf("连续 %d 首歌曲无法播放，已停止：%s", tried, errMsg)
		a.syncNowPlaying()
		return
	}
	if openFailed {
		a.toast = "音频打开失败：" + errMsg
	} else {
		a.toast = "播放失败：" + errMsg
	}
	a.syncNowPlaying()
}

func (a *app) neteaseFetchLyrics(songID int64) {
	n := a.netease
	if n == nil || n.svc == nil || n.player == nil || songID <= 0 {
		return
	}
	p := n.player
	p.lyricsGen++
	gen := p.lyricsGen
	svc := n.svc
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), neteaseRequestTimeout)
		lines, err := svc.SongLyric(ctx, songID)
		cancel()
		a.post(func() {
			if a.netease != n || p.lyricsGen != gen {
				return
			}
			p.lyricsLoading = false
			if err == nil {
				p.lyrics = lines
			}
		})
	}()
}

func (a *app) neteaseOnTrackEnded() {
	n := a.netease
	if n == nil || n.player == nil {
		return
	}
	p := n.player
	if len(p.queue) == 0 {
		p.paused = true
		a.syncNowPlaying()
		return
	}
	if p.playMode == neteaseModeSingleLoop {
		if p.audio != nil {
			p.audio.Seek(0)
			p.audio.Play()
		}
		a.syncNowPlaying()
		return
	}
	a.neteaseStepTrack(1)
}

func (a *app) neteaseTogglePlay() {
	n := a.netease
	if n == nil || n.player == nil || n.player.current == nil {
		return
	}
	p := n.player
	if p.audio == nil {
		if p.loading {
			p.paused = !p.paused
			a.syncNowPlaying()
		} else {
			p.skipStreak = 0
			a.neteaseLoadCurrent(p.resume, true)
		}
		return
	}
	if p.paused || !p.audio.Playing() {
		if p.audio.Ended() {
			p.audio.Seek(0)
		}
		p.paused = false
		p.audio.Play()
	} else {
		p.paused = true
		p.audio.Pause()
	}
	a.syncNowPlaying()
}

func (a *app) neteaseStepTrack(delta int) {
	n := a.netease
	if n == nil || n.player == nil || len(n.player.queue) == 0 {
		return
	}
	p := n.player
	p.skipStreak = 0
	count := len(p.queue)
	if count == 1 {
		if p.audio != nil {
			p.audio.Seek(0)
			p.paused = false
			p.audio.Play()
			a.syncNowPlaying()
		} else {
			a.neteaseLoadCurrent(0, true)
		}
		return
	}
	if p.playMode == neteaseModeShuffle && delta > 0 {
		next := rand.IntN(count - 1)
		if next >= p.queueIdx {
			next++
		}
		p.queueIdx = next
	} else {
		p.queueIdx = (p.queueIdx + delta%count + count) % count
	}
	a.neteaseLoadCurrent(0, true)
}

func (a *app) neteaseSeek(at time.Duration) {
	n := a.netease
	if n == nil || n.player == nil || n.player.audio == nil {
		return
	}
	dur := a.neteaseDuration()
	if at < 0 {
		at = 0
	}
	if dur > 0 && at > dur {
		at = dur
	}
	n.player.audio.Seek(at)
	a.syncNowPlaying()
}

func (a *app) neteaseSeekRelative(d time.Duration) {
	a.neteaseSeek(a.neteasePosition() + d)
}

func (a *app) neteaseCyclePlayMode() {
	n := a.ensureNetease()
	p := n.player
	a.neteaseSetPlayMode((p.playMode + 1) % 3)
	a.toast = "播放模式：" + p.playMode.label()
}

func (a *app) neteaseSetPlayMode(m neteasePlayMode) {
	a.neteasePlayMode = m
	if a.netease == nil || a.netease.player == nil {
		return
	}
	p := a.netease.player
	p.playMode = m
	if p.audio != nil {
		p.audio.SetLoop(p.playMode == neteaseModeSingleLoop)
	}
}

func (a *app) neteaseSetShowTrans(on bool) {
	a.neteaseShowTransOff = !on
	if a.netease != nil && a.netease.player != nil {
		a.netease.player.showTrans = on
	}
}

func (a *app) neteaseSetQuality(q netease.Quality) {
	a.neteaseQuality = q
	if a.netease == nil {
		return
	}
	n := a.netease
	n.qualityOpen = false
	if n.player.quality == q {
		return
	}
	n.player.quality = q
	a.toast = "音质已切换为 " + q.Detail()
	if n.player.current != nil {
		if a.mode != modeNetease {
			a.neteaseHibernate()
			return
		}
		pos := a.neteasePosition()
		a.neteaseLoadCurrent(pos, !n.player.paused)
	}
}

func (a *app) neteaseRemoveFromQueue(idx int) {
	n := a.netease
	if n == nil || n.player == nil || idx < 0 || idx >= len(n.player.queue) {
		return
	}
	p := n.player
	wasPaused := p.paused
	p.queue = append(p.queue[:idx], p.queue[idx+1:]...)
	switch {
	case len(p.queue) == 0:
		a.neteaseClearQueue()
	case idx < p.queueIdx:
		p.queueIdx--
		a.syncNowPlaying()
	case idx == p.queueIdx:
		if p.queueIdx >= len(p.queue) {
			p.queueIdx = 0
		}
		p.skipStreak = 0
		a.neteaseLoadCurrent(0, !wasPaused)
	}
}

func (a *app) neteaseClearQueue() {
	n := a.netease
	if n == nil || n.player == nil {
		return
	}
	a.neteaseReleaseAudio()
	n.player.queue = nil
	n.player.queueIdx = -1
	n.player.skipStreak = 0
	n.player.current = nil
	n.player.lyrics = nil
	n.player.lyricsGen++
	n.player.lyricsSongID = 0
	n.player.lyricsLoading = false
	n.player.stream = netease.SongURL{}
	n.player.err = ""
	n.lyricsOpen = false
	a.syncNowPlaying()
}

func (a *app) neteaseApplyVolume(v float64, muted bool) {
	if a.netease == nil || a.netease.player == nil || a.netease.player.audio == nil {
		return
	}
	ap := a.netease.player.audio
	ap.SetLoudnessNorm(loudnessNormNow.Load())
	ap.SetMuted(muted)
	ap.SetVolume(v)
}

func (a *app) neteasePauseForSuspend() {
	if a.netease == nil || a.netease.player == nil {
		return
	}
	p := a.netease.player
	if p.loading {
		p.loadGen++
	}
	if p.loadCancel != nil {
		p.loadCancel()
		p.loadCancel = nil
	}
	p.loading = false
	p.paused = true
	if p.audio != nil && p.audio.Playing() {
		p.audio.Pause()
	}
	a.syncNowPlaying()
}

// neteaseHibernate releases the audio decoder for the tray, keeping the queue
// and position so the next play picks the track up where it was.
func (a *app) neteaseHibernate() {
	if a.netease == nil {
		return
	}
	a.neteaseSuspend()
	if a.netease.player == nil {
		return
	}
	pos := a.neteasePosition()
	a.neteaseReleaseAudio()
	a.netease.player.resume = pos
}

func (a *app) neteaseStopAudioOnly() {
	if a.netease == nil || a.netease.player == nil {
		return
	}
	p := a.netease.player
	if p.loadCancel != nil {
		p.loadCancel()
		p.loadCancel = nil
	}
	if p.audio != nil {
		p.audio.Close()
		p.audio = nil
	}
}

func (a *app) neteaseReleaseAudio() {
	if a.netease == nil || a.netease.player == nil {
		return
	}
	a.netease.player.loadGen++
	a.neteaseStopAudioOnly()
	a.netease.player.loading = false
	a.netease.player.paused = true
	a.netease.player.resume = 0
	a.syncNowPlaying()
}

func fmtSongID(id int64) string {
	if id <= 0 {
		return ""
	}
	const digits = "0123456789"
	var buf [20]byte
	i := len(buf)
	for id > 0 {
		i--
		buf[i] = digits[id%10]
		id /= 10
	}
	return string(buf[i:])
}
