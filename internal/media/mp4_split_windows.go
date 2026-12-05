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
	l.applyVolumeLocked()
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

func (l *Live) restoreMP4AudioLocked() (*ui.VideoPlayer, *splitAudio) {
	if r := l.restore; r != nil {
		if r.err != nil {
			VideoDiagf("split MP4 native playback: %v", r.err)
			l.restore = nil
			l.restoreFailed = true
			l.restoreErr = r.err
			split := l.split
			l.split = nil
			return nil, split
		}
		if r.vp == nil {
			if time.Since(r.since) > mp4RestoreTimeout {
				VideoDiagf("split MP4 native playback open timed out")
				l.restore = nil
				l.restoreFailed = true
				l.restoreErr = errors.New("media: native playback restore timed out")
				split := l.split
				l.split = nil
				return nil, split
			}
			return nil, nil
		}
		if !r.inited {
			r.inited = true
			r.vp.SetLoop(l.loop)
			r.vp.SetMuted(true)
		}
		if !r.sought {
			if r.target <= 0 {
				r.sought = true
				r.soughtAt = time.Now()
				r.picAtSeek = r.vp.PictureCount()
				if !l.paused {
					r.vp.SetRate(l.speed)
					r.vp.Play()
				}
			} else if r.vp.Ready() || r.vp.Duration() > 0 {
				at := r.target
				if dur := r.vp.Duration(); dur > 0 {
					at = min(at, max(0, dur-time.Millisecond))
				}
				r.target = at
				r.sought = true
				r.soughtAt = time.Now()
				r.picAtSeek = r.vp.PictureCount()
				r.vp.Seek(at)
				if !l.paused {
					r.vp.SetRate(l.speed)
					r.vp.Play()
				}
			}
		}
		err := r.vp.Err()
		timedOut := time.Since(r.since) > mp4RestoreTimeout
		readyAtTarget := false
		if r.sought && r.vp.Ready() {
			if r.target <= 0 {
				readyAtTarget = true
			} else {
				diff := r.vp.Position() - r.target
				if diff < 0 {
					diff = -diff
				}
				newFrame := r.vp.PictureCount() > r.picAtSeek
				readyAtTarget = (newFrame && diff <= mp4RestorePosTolerance) || time.Since(r.soughtAt) > mp4RestoreSeekTimeout
			}
		}
		if err != nil || timedOut || readyAtTarget {
			old := l.vp
			split := l.split
			l.vp = r.vp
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
			l.vp.SetLoop(l.loop)
			l.vp.SetMuted(l.muted)
			l.applyVolumeLocked()
			if l.paused {
				l.vp.Pause()
			} else {
				l.vp.SetRate(l.speed)
				l.vp.Play()
			}
			VideoDiagf("split MP4 restored native playback ready=%v err=%v", readyAtTarget, err)
			return old, split
		}
		return nil, nil
	}

	s := l.split
	if s == nil || s.mp4 == nil || s.mp4.proxy == nil || l.restoreFailed {
		return nil, nil
	}
	if !s.mp4.failed.Load() && !s.mp4.proxy.failed.Load() && audio.Err() == nil && l.vp.Err() == nil {
		return nil, nil
	}
	VideoDiagf("split MP4 restoring native playback")
	s.mp4.proxy.stop()
	target := l.vp.Position()
	if l.hasPending {
		target = l.pendingSeek
	} else if l.seeking {
		target = l.seekTarget
	}
	l.vp.Pause()
	if s.p != nil {
		s.p.Pause()
	}
	r := &mp4Restore{target: target, since: time.Now()}
	l.restore = r
	original := s.mp4.original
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
	return nil, nil
}
