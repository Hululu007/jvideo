//go:build windows

package media

import (
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"
)

func TestSplitBlockedReadAfterResume(t *testing.T) {
	for _, tc := range []struct {
		name   string
		step   time.Duration
		mp4    bool
		parked bool
	}{
		{name: "smooth", step: time.Second / 30},
		{name: "segment", step: 300 * time.Millisecond},
		{name: "mp4", step: 300 * time.Millisecond, mp4: true},
		{name: "background", parked: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, _ := reenteringLive(t)
			dec := &delayedPCM{silentPCMDecoder{frames: 518 * sampleRate}, make(chan struct{})}
			defer close(dec.ready)
			ap := audio.NewPlayer(dec)
			ap.SetVolume(0)
			ap.SetPreservesPitch(true)
			const at = 3*time.Minute + 31*time.Second
			ap.Seek(at)
			s := &splitAudio{native: "fallback", p: ap}
			if tc.mp4 {
				s.mp4 = &mp4Sound{}
			} else {
				s.split = fakeSplitSource{dur: 518 * time.Second}
			}
			l.split = s
			l.SetSpeed(2)
			l.Pause()
			l.Play()
			start := time.Now().Add(3 * time.Minute)
			v := at
			for dt := time.Duration(0); dt <= 14560*time.Millisecond; dt += 10 * time.Millisecond {
				if tc.parked {
					s.enterParkedLocked(l, start.Add(dt))
				} else {
					// MF can stand past splitStall and then advance past splitResync.
					if !s.waitingAudio {
						v = at + 2*(dt/tc.step)*tc.step
					}
					s.syncVideoLocked(l, v, 518*time.Second, false, false, start.Add(dt))
				}
				if s.failed() {
					if dt < 8*time.Second || dt > 8100*time.Millisecond {
						t.Fatalf("native fallback after %v of playback", dt)
					}
					if ap.Position() != at {
						t.Fatalf("sound advanced to %v without PCM", ap.Position())
					}
					return
				}
			}
			t.Fatalf("no native fallback after 14.56s without PCM, video %v, sound %v", v, ap.Position())
		})
	}
}

type loadingVideo struct {
	windowsPlayer
	ready bool
	seeks []time.Duration
}

func (p *loadingVideo) Ready() bool             { return p.ready }
func (p *loadingVideo) Duration() time.Duration { return 518 * time.Second }
func (p *loadingVideo) Seek(at time.Duration)   { p.seeks = append(p.seeks, at) }

// A native audio-only stream never presents a picture (#437).
func TestNativeAudioSeekWithDuration(t *testing.T) {
	l, _ := reenteringLive(t)
	vp := &loadingVideo{windowsPlayer: l.vp}
	l.vp = vp
	l.Seek(time.Minute)
	if len(vp.seeks) != 1 || vp.seeks[0] != time.Minute {
		t.Fatalf("audio-only seeks %v, want [1m0s]", vp.seeks)
	}
}

func TestSplitResumeWaitsForFirstPicture(t *testing.T) {
	l, _ := reenteringLive(t)
	vp := &loadingVideo{windowsPlayer: l.vp}
	l.vp = vp
	ap := audio.NewPlayer(&silentPCMDecoder{frames: 518 * sampleRate})
	l.split = &splitAudio{split: fakeSplitSource{dur: vp.Duration()}, p: ap, native: "fallback"}
	const at = 3*time.Minute + 31*time.Second + 606862800*time.Nanosecond
	l.Seek(at)
	l.Play()
	l.Sync()
	if len(vp.seeks) != 0 || l.Position() != at {
		t.Fatalf("before first picture: seeks %v, position %v", vp.seeks, l.Position())
	}
	vp.ready = true
	l.Sync()
	if len(vp.seeks) != 1 || vp.seeks[0] != at {
		t.Fatalf("first picture: seeks %v, want [%v]", vp.seeks, at)
	}
}

func TestNativeRestoreSeekWaitsForFirstPicture(t *testing.T) {
	// A staged restore player must not seek on Duration() > 0 before Ready()/Unseen() (#849).
	lv := &loadingVideo{}
	if restorePlayerReady(lv) {
		t.Fatal("restorePlayerReady returned true before Ready() with only Duration() > 0")
	}
	lv.ready = true
	if !restorePlayerReady(lv) {
		t.Fatal("restorePlayerReady returned false after Ready()")
	}

	// After native handoff (l.restored = true, l.split = nil), Live.Sync still defers pending seek until Ready().
	l, _ := reenteringLive(t)
	vp := &loadingVideo{windowsPlayer: l.vp}
	l.vp = vp
	l.restored = true
	const at = 2*time.Minute + 15*time.Second
	l.Seek(at)
	l.Play()
	l.Sync()
	if len(vp.seeks) != 0 || l.Position() != at {
		t.Fatalf("restored before first picture: seeks %v, position %v", vp.seeks, l.Position())
	}
	vp.ready = true
	l.Sync()
	if len(vp.seeks) != 1 || vp.seeks[0] != at {
		t.Fatalf("restored first picture: seeks %v, want [%v]", vp.seeks, at)
	}

	// While nativeRestore is staged with an unready player that already reports
	// Duration() > 0, both Live.Seek and restoreNative must wait for Ready() before seeking.
	l2, _ := reenteringLive(t)
	standbyVP, err := ui.NewVideoPlayer(&reenteringDecoder{})
	if err != nil {
		t.Fatal(err)
	}
	rvp := &loadingVideo{windowsPlayer: standbyVP}
	l2.restore = &nativeRestore{vp: rvp, target: time.Minute, since: time.Now()}
	l2.Seek(at)
	l2.Sync()
	if l2.restore.target != at || l2.restore.sought || len(rvp.seeks) != 0 {
		t.Fatalf("restoring before first picture: target=%v sought=%v seeks=%v", l2.restore.target, l2.restore.sought, rvp.seeks)
	}
	rvp.ready = true
	l2.Sync()
	if !l2.restore.sought || len(rvp.seeks) != 1 || rvp.seeks[0] != at {
		t.Fatalf("restoring first picture: sought=%v seeks=%v, want true [%v]", l2.restore.sought, rvp.seeks, at)
	}
}
