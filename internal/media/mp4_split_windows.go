//go:build windows

package media

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"
)

// mp4Sound tracks this decoder's errors. The audio mixer's Err is for the
// output device, and a streaming voice treats decoder errors like EOF.
type mp4Sound struct {
	*AudioDecoder
	first    []float32
	frame    int64
	failed   atomic.Bool
	ended    atomic.Bool
	original string
	proxy    *mp4Split // nil for a file decoded entirely by Source Reader
}

func (d *mp4Sound) Read(samples []float32) (int, error) {
	if len(d.first) > 0 {
		n := copy(samples, d.first)
		d.first = d.first[n:]
		d.frame += int64(n / d.Channels())
		return n, nil
	}
	n, err := d.AudioDecoder.Read(samples)
	d.frame += int64(n / d.Channels())
	if err != nil {
		if !errors.Is(err, io.EOF) || d.frame < d.Len()-sampleRate/4 {
			d.failed.Store(true)
		} else {
			d.ended.Store(true)
		}
	}
	return n, err
}

func (d *mp4Sound) SetPosition(frame int64) error {
	d.first = nil
	d.frame = frame
	d.ended.Store(false)
	err := d.AudioDecoder.SetPosition(frame)
	if err != nil {
		d.failed.Store(true)
	}
	return err
}

func openProxiedVideo(ctx context.Context, original string, release func(), vod bool, opts StreamOptions) (*Live, error) {
	route := localProxy.routeOf(original)
	base := original[:strings.LastIndexByte(original, '/')+1]
	if route != nil && route.mp4 != nil {
		stop := context.AfterFunc(ctx, release)
		l := openMP4Split(original, base, release, opts, route.mp4)
		stop()
		if err := ctx.Err(); err != nil {
			if l != nil {
				l.Close()
			}
			release()
			return nil, err
		}
		if l != nil {
			l.diagRoute = route
			l.subtitleInput.url = original
			return l, nil
		}
	}
	vp, err := openVideoURL(original)
	if err != nil {
		if route != nil {
			route.logMFPlaybackFailure(strings.ReplaceAll(err.Error(), original, "<proxy>"))
		}
		release()
		return nil, err
	}
	l := newLive(vp, release, vod, opts)
	l.diagRoute = route
	l.subtitleInput.url = original
	if route != nil && route.split != nil {
		l.split = &splitAudio{split: route.split, base: base + "audio.ts"}
	}
	return l, nil
}

func openMP4Split(original, base string, release func(), opts StreamOptions, s *mp4Split) *Live {
	s.active.Store(true)
	// Let D3D and the sound decoder open together. Both readers share the
	// proxy cache and we publish the player only after audio has decoded.
	sound := make(chan *mp4Sound, 1)
	go func() { sound <- openMP4Sound(original, base+mp4SplitAudio, s) }()
	vp, err := openVideoURL(base + mp4SplitVideo)
	if err != nil {
		s.stop()
		VideoDiagf("split MP4 video open: %v", err)
	}
	d := <-sound
	if err != nil || d == nil {
		s.stop()
		if d != nil {
			d.Close()
		}
		if vp != nil {
			vp.Close()
		}
		return nil
	}
	l := newLive(vp, release, true, opts)
	l.split = &splitAudio{mp4: d, p: audio.NewPlayer(d)}
	l.split.p.SetPreservesPitch(true)
	vp.SetVolume(l.volumeLocked()) // l is not shared yet
	return l
}

func openMP4Sound(original, source string, s *mp4Split) *mp4Sound {
	ensureMTAAnchor()
	dec, err := openAudioDecoder(source)
	if err != nil {
		VideoDiagf("split MP4 audio open: %v", err)
		return nil
	}
	first := make([]float32, dec.Channels())
	n, err := dec.Read(first)
	if err != nil || n == 0 || dec.Len() <= 0 {
		dec.Close()
		VideoDiagf("split MP4 first audio frame: %v", err)
		return nil
	}
	return &mp4Sound{AudioDecoder: dec, first: first[:n], original: original, proxy: s}
}

const (
	mp4RestoreTimeout      = 15 * time.Second
	mp4RestoreSeekTimeout  = 5 * time.Second
	mp4RestorePosTolerance = 3 * time.Second
)

// mp4Restore stages a native single-stream VideoPlayer while the old split
// player stays frozen on its last decoded frame, avoiding a multi-second black
// screen during fallback. Only openVideoURL runs off the UI thread; every method
// on vp runs on the UI thread inside Live.Sync / Live.Close / control methods.
type mp4Restore struct {
	vp        *ui.VideoPlayer
	err       error
	target    time.Duration
	since     time.Time
	inited    bool
	sought    bool
	soughtAt  time.Time
	picAtSeek uint64
}

// openRestoreVideoURL is overridden in tests to drive the standby restore
// state machine without a real Media Foundation engine.
var openRestoreVideoURL = openVideoURL

// restoreMP4Audio, from Sync, stages or completes Media Foundation native
// playback once the split stream fails, and reports whether restore is active
// or just handed off (so the caller skips regular sync on old).
func (l *Live) restoreMP4Audio(old *ui.VideoPlayer, oldErr error) bool {
	l.mu.Lock()
	if r := l.restore; r != nil {
		if r.err != nil {
			VideoDiagf("split MP4 native playback: %v", r.err)
			l.restore = nil
			l.restoreFailed = true
			l.restoreErr = r.err
			split := l.split
			l.split = nil
			l.mu.Unlock()
			if split != nil {
				split.close()
			}
			return true
		}
		if r.vp == nil {
			if time.Since(r.since) > mp4RestoreTimeout {
				VideoDiagf("split MP4 native playback open timed out")
				l.restore = nil
				l.restoreFailed = true
				l.restoreErr = errors.New("media: native playback restore timed out")
				split := l.split
				l.split = nil
				l.mu.Unlock()
				if split != nil {
					split.close()
				}
				return true
			}
			l.mu.Unlock()
			return true
		}
		rvp := r.vp
		inited, sought, target := r.inited, r.sought, r.target
		since, soughtAt, picAtSeek := r.since, r.soughtAt, r.picAtSeek
		loop, paused, speed := l.loop, l.paused, l.speed
		l.mu.Unlock()

		if !inited {
			rvp.SetLoop(loop)
			rvp.SetMuted(true)
			l.mu.Lock()
			if l.closed || l.restore != r {
				l.mu.Unlock()
				return true
			}
			r.inited = true
			l.mu.Unlock()
		}
		if !sought {
			if target <= 0 {
				pic := rvp.PictureCount()
				now := time.Now()
				l.mu.Lock()
				if l.closed || l.restore != r {
					l.mu.Unlock()
					return true
				}
				r.sought = true
				r.soughtAt = now
				r.picAtSeek = pic
				paused, speed = l.paused, l.speed
				l.mu.Unlock()
				if !paused {
					rvp.SetRate(speed)
					rvp.Play()
				}
				sought, soughtAt, picAtSeek = true, now, pic
			} else if rvp.Ready() || rvp.Duration() > 0 {
				at := target
				if dur := rvp.Duration(); dur > 0 {
					at = min(at, max(0, dur-time.Millisecond))
				}
				pic := rvp.PictureCount()
				now := time.Now()
				l.mu.Lock()
				if l.closed || l.restore != r {
					l.mu.Unlock()
					return true
				}
				r.target = at
				r.sought = true
				r.soughtAt = now
				r.picAtSeek = pic
				paused, speed = l.paused, l.speed
				l.mu.Unlock()
				rvp.Seek(at)
				if !paused {
					rvp.SetRate(speed)
					rvp.Play()
				}
				target, sought, soughtAt, picAtSeek = at, true, now, pic
			}
		}
		err := rvp.Err()
		timedOut := time.Since(since) > mp4RestoreTimeout
		readyAtTarget := false
		if sought && rvp.Ready() {
			if target <= 0 {
				readyAtTarget = true
			} else {
				diff := rvp.Position() - target
				if diff < 0 {
					diff = -diff
				}
				newFrame := rvp.PictureCount() > picAtSeek
				readyAtTarget = (newFrame && diff <= mp4RestorePosTolerance) || time.Since(soughtAt) > mp4RestoreSeekTimeout
			}
		}
		if err != nil || timedOut || readyAtTarget {
			l.mu.Lock()
			if l.closed || l.restore != r {
				l.mu.Unlock()
				return true
			}
			oldVP := l.vp
			split := l.split
			l.vp = rvp
			l.split = nil
			l.restore = nil
			if !r.sought && r.target > 0 {
				l.pendingSeek = r.target
				l.hasPending = true
				l.seeking = true
				l.seekTarget = r.target
				l.seekSince = time.Now()
			} else {
				l.hasPending = false
				l.seeking = false
			}
			l.afterPins = append(l.afterPins, func() {
				if split != nil {
					split.close()
				}
				if oldVP != nil {
					oldVP.Close()
				}
			})
			loop, muted, paused, speed := l.loop, l.muted, l.paused, l.speed
			vol := l.volumeLocked()
			l.mu.Unlock()

			rvp.SetLoop(loop)
			rvp.SetMuted(muted)
			rvp.SetVolume(vol)
			if paused {
				rvp.Pause()
			} else {
				rvp.SetRate(speed)
				rvp.Play()
			}
			VideoDiagf("split MP4 restored native playback ready=%v err=%v", readyAtTarget, err)
		}
		return true
	}

	s := l.split
	if l.vp != old || s == nil || s.mp4 == nil || s.mp4.proxy == nil || l.restoreFailed ||
		!s.mp4.failed.Load() && !s.mp4.proxy.failed.Load() && audio.Err() == nil && oldErr == nil {
		l.mu.Unlock()
		return false
	}
	hasPending, pendingSeek, seeking, seekTarget := l.hasPending, l.pendingSeek, l.seeking, l.seekTarget
	l.mu.Unlock()

	VideoDiagf("split MP4 restoring native playback")
	target := old.Position()
	if hasPending {
		target = pendingSeek
	} else if seeking {
		target = seekTarget
	}
	old.Pause()

	l.mu.Lock()
	if l.closed || l.vp != old || l.split != s || l.restore != nil {
		l.mu.Unlock()
		return true
	}
	s.mp4.proxy.stop()
	if s.p != nil {
		s.p.Pause()
	}
	r := &mp4Restore{target: target, since: time.Now()}
	l.restore = r
	original := s.mp4.original
	l.mu.Unlock()
	go func() {
		vp, err := openRestoreVideoURL(original)
		l.mu.Lock()
		if l.closed || l.restore != r {
			l.mu.Unlock()
			if vp != nil {
				vp.Close()
			}
			return
		}
		if err != nil {
			r.err = err
			l.mu.Unlock()
			return
		}
		r.vp = vp
		l.mu.Unlock()
	}()
	return true
}
