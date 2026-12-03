package media

import (
	"bytes"
	"context"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestDASHMuxedSegmentCacheAndSingleflight(t *testing.T) {
	vFile, aFile, vInitR, vIdxR, aInitR, aIdxR := buildSynthDASHFiles()

	var (
		initDone     atomic.Bool
		videoFetches atomic.Int32
		audioFetches atomic.Int32
		gateOnce     sync.Once
		inVideoFetch = make(chan struct{})
		releaseFetch = make(chan struct{})
	)

	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/video.m4s":
			if initDone.Load() {
				videoFetches.Add(1)
				gateOnce.Do(func() {
					close(inVideoFetch)
					<-releaseFetch
				})
			}
			http.ServeContent(w, r, "video.m4s", time.Time{}, bytes.NewReader(vFile))
		case "/audio.m4s":
			if initDone.Load() {
				audioFetches.Add(1)
			}
			http.ServeContent(w, r, "audio.m4s", time.Time{}, bytes.NewReader(aFile))
		default:
			http.NotFound(w, r)
		}
	}))
	defer cdn.Close()

	proxy := &streamProxy{routes: map[string]*proxyRoute{}, client: cdn.Client()}
	masterURL, release, err := proxy.registerOptions(context.Background(), "", StreamOptions{
		Client: cdn.Client(),
		DASH: &DASHSource{
			Video: DASHTrack{
				URLs:       []string{cdn.URL + "/video.m4s"},
				InitRange:  vInitR,
				IndexRange: vIdxR,
				Bandwidth:  2_500_000,
				Codecs:     "avc1.64001f",
				Width:      1920,
				Height:     1080,
			},
			Audio: &DASHTrack{
				URLs:       []string{cdn.URL + "/audio.m4s"},
				InitRange:  aInitR,
				IndexRange: aIdxR,
				Bandwidth:  128_000,
				Codecs:     "mp4a.40.2",
			},
			Duration:       2 * time.Second,
			ForceMuxedFMP4: true,
		},
	}, true)
	if err != nil {
		t.Fatalf("registerOptions: %v", err)
	}
	defer release()

	initDone.Store(true)
	base := strings.TrimSuffix(masterURL, "stream.m3u8")
	segURL := base + "seg_00000.m4s"

	// Fire 4 concurrent requests (2 full GET + 1 Range GET + 1 HEAD) for the same segment.
	const callers = 4
	results := make([][]byte, callers)
	errs := make([]error, callers)
	var wg sync.WaitGroup
	wg.Add(callers)
	for i := range callers {
		go func(idx int) {
			defer wg.Done()
			method := http.MethodGet
			if idx == 3 {
				method = http.MethodHead
			}
			req, err := http.NewRequest(method, segURL, nil)
			if err != nil {
				errs[idx] = err
				return
			}
			if idx == 2 {
				req.Header.Set("Range", "bytes=0-31")
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				errs[idx] = err
				return
			}
			defer resp.Body.Close()
			if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
				errs[idx] = io.ErrUnexpectedEOF
				return
			}
			b, err := io.ReadAll(resp.Body)
			if err != nil {
				errs[idx] = err
				return
			}
			results[idx] = b
		}(i)
	}

	// Wait until the single leader hits upstream, give followers a moment to coalesce, then release.
	<-inVideoFetch
	time.Sleep(40 * time.Millisecond)
	close(releaseFetch)
	wg.Wait()

	for i, err := range errs {
		if err != nil {
			t.Fatalf("caller %d failed: %v", i, err)
		}
	}
	if len(results[0]) == 0 || !bytes.Equal(results[0], results[1]) {
		t.Fatalf("full segment responses mismatch: len0=%d len1=%d", len(results[0]), len(results[1]))
	}
	if len(results[2]) != 32 || !bytes.Equal(results[2], results[0][:32]) {
		t.Fatalf("range response mismatch: got %d bytes", len(results[2]))
	}
	if len(results[3]) != 0 {
		t.Fatalf("HEAD response should have empty body, got %d bytes", len(results[3]))
	}
	if got := videoFetches.Load(); got != 1 {
		t.Fatalf("upstream video fetches = %d, want 1 (singleflight)", got)
	}
	if got := audioFetches.Load(); got != 1 {
		t.Fatalf("upstream audio fetches = %d, want 1 (singleflight)", got)
	}

	// Subsequent HEAD and Range GET requests on the same segment must hit RAM cache (0 new upstream fetches).
	for _, tc := range []struct {
		method string
		rng    string
		want   int
	}{
		{http.MethodHead, "", 0},
		{http.MethodGet, "bytes=0-63", 64},
		{http.MethodGet, "", len(results[0])},
	} {
		req, _ := http.NewRequest(tc.method, segURL, nil)
		if tc.rng != "" {
			req.Header.Set("Range", tc.rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s: %v", tc.method, tc.rng, err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if len(b) != tc.want {
			t.Fatalf("%s %s: got %d bytes, want %d", tc.method, tc.rng, len(b), tc.want)
		}
	}
	if got := videoFetches.Load(); got != 1 {
		t.Fatalf("cached segment triggered upstream video fetch: got %d, want 1", got)
	}
	if got := audioFetches.Load(); got != 1 {
		t.Fatalf("cached segment triggered upstream audio fetch: got %d, want 1", got)
	}
}

func TestDASHOverlappingSIDXRefsMatchesLinearScan(t *testing.T) {
	const (
		nRefs     = 2000
		timescale = 48000
	)
	cumDur := make([]uint64, nRefs+1)
	for i := range nRefs {
		// Variable segment durations (~1s to ~3s).
		step := uint64(48000 + (i%5)*24000)
		cumDur[i+1] = cumDur[i] + step
	}

	linear := func(start, end float64) []int {
		var out []int
		scale := float64(timescale)
		for i := range nRefs {
			rStart := float64(cumDur[i]) / scale
			rEnd := float64(cumDur[i+1]) / scale
			if rEnd >= start && rStart <= end {
				out = append(out, i)
			}
		}
		return out
	}

	windows := [][2]float64{
		{0, 0},
		{0, 1.5},
		{10.0, 15.0},
		{float64(cumDur[500]) / float64(timescale), float64(cumDur[505]) / float64(timescale)},
		{float64(cumDur[nRefs-2]) / float64(timescale), math.MaxFloat64},
		{float64(cumDur[nRefs])/float64(timescale) + 10, float64(cumDur[nRefs])/float64(timescale) + 20},
	}
	for _, w := range windows {
		got := overlappingSIDXRefs(cumDur, timescale, nRefs, w[0], w[1])
		want := linear(w[0], w[1])
		if !slices.Equal(got, want) {
			t.Fatalf("window [%v, %v]: got %v, want %v", w[0], w[1], got, want)
		}
	}
}
