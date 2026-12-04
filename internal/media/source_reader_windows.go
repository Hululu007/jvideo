//go:build windows

package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"
)

const sourceReaderMaxFile = 512 << 20

func openSourceReaderStream(ctx context.Context, source string, opts StreamOptions) (*Live, error) {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	proxyURL, release, err := localProxy.registerOptions(ctx, source, opts, true)
	if err != nil {
		return nil, err
	}
	defer release()
	file, err := os.CreateTemp("", "mydouyin-source-reader-*.mp4")
	if err != nil {
		return nil, err
	}
	path := file.Name()
	route := localProxy.routeOf(proxyURL)
	switch {
	case route != nil && route.dash != nil:
		err = writeSourceReaderDASH(ctx, file, route.dash)
	case strings.HasSuffix(proxyURL, ".mp4"):
		err = copySourceReaderMP4(ctx, file, proxyURL)
	default:
		err = errors.New("media: Source Reader fallback requires MP4 or DASH")
	}
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	var live *Live
	if err == nil {
		err = ctx.Err()
	}
	if err == nil {
		runInMTA(func() { live, err = openSourceReaderFile(path, opts) })
	}
	if err != nil {
		_ = os.Remove(path)
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		live.Close()
		return nil, err
	}
	VideoDiagf("Source Reader fallback opened")
	return live, nil
}

func copySourceReaderMP4(ctx context.Context, dst io.Writer, proxyURL string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, proxyURL, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("media: Source Reader download returned HTTP %d", resp.StatusCode)
	}
	if resp.ContentLength > sourceReaderMaxFile {
		return errors.New("media: Source Reader file exceeds 512 MiB")
	}
	n, err := io.Copy(dst, io.LimitReader(resp.Body, sourceReaderMaxFile+1))
	if n > sourceReaderMaxFile {
		return errors.New("media: Source Reader file exceeds 512 MiB")
	}
	return err
}

func writeSourceReaderDASH(ctx context.Context, dst io.Writer, p *dashPlan) error {
	v := p.video
	var aInit []byte
	var aMeta *InitTrackMeta
	if p.audio != nil {
		aInit, aMeta = p.audio.initBytes, p.audio.meta
	}
	dur := time.Duration(float64(v.cumDur[len(v.cumDur)-1]) / float64(v.sidx.Timescale) * float64(time.Second))
	init, err := buildDASHMuxedInit(v.initBytes, v.meta, aInit, aMeta, v.track.Width, v.track.Height, dur)
	if err != nil {
		return err
	}
	if _, err := dst.Write(init); err != nil {
		return err
	}
	total := len(init)
	for i := range v.sidx.Refs {
		if err := ctx.Err(); err != nil {
			return err
		}
		videoSamples, audioSamples, err := p.loadSegmentSamples(ctx, i)
		if err != nil {
			return err
		}
		fragment, err := muxDASHSegmentToFMP4(uint32(i+1), v.meta, videoSamples, aMeta, audioSamples)
		if err != nil {
			return err
		}
		total += len(fragment)
		if total > sourceReaderMaxFile {
			return errors.New("media: Source Reader file exceeds 512 MiB")
		}
		if _, err := dst.Write(fragment); err != nil {
			return err
		}
	}
	return nil
}

func openSourceReaderFile(path string, opts StreamOptions) (*Live, error) {
	f, err := Open(path)
	if err != nil {
		return nil, err
	}
	dec, err := f.Video()
	if err != nil {
		return nil, err
	}
	var sound *mp4Sound
	if f.hasAudio {
		a, err := f.Audio()
		if err != nil {
			dec.Close()
			return nil, err
		}
		first := make([]float32, a.Channels())
		n, err := a.Read(first)
		if err != nil || n == 0 {
			a.Close()
			dec.Close()
			return nil, fmt.Errorf("media: Source Reader could not decode the audio track (samples=%d, error=%v)", n, err)
		}
		sound = &mp4Sound{AudioDecoder: a, first: first[:n]}
	}
	vp, err := ui.NewVideoPlayer(dec)
	if err != nil {
		dec.Close()
		if sound != nil {
			sound.Close()
		}
		return nil, err
	}
	vp.Pause()
	vp.SetMuted(true)
	live := newLive(vp, func() {
		dec.Close()
		if sound != nil {
			sound.Close()
		}
		if err := os.Remove(path); err != nil {
			VideoDiagf("remove Source Reader file: %v", err)
		}
	}, true, opts)
	if sound != nil {
		live.split = &splitAudio{mp4: sound, p: audio.NewPlayer(sound)}
		live.split.p.SetPreservesPitch(true)
		live.applyVolumeLocked()
	}
	return live, nil
}
