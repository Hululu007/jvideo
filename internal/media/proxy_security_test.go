package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProxyRejectsUnrewrittenSubURLAndAllowsRewrittenHLSSegment(t *testing.T) {
	var secretHits atomic.Int32
	segPayload := bytes.Repeat([]byte{0x47, 0x01, 0x02, 0x03}, 256)

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:4\n#EXTINF:4.0,\n"+srv.URL+"/seg0.ts\n#EXT-X-ENDLIST\n")
		case "/seg0.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			_, _ = w.Write(segPayload)
		case "/secret":
			secretHits.Add(1)
			_, _ = io.WriteString(w, "internal-secret")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	proxy := &streamProxy{routes: map[string]*proxyRoute{}, client: srv.Client()}
	playlistURL, release, err := proxy.registerOptions(context.Background(), srv.URL+"/live.m3u8", StreamOptions{
		Client: srv.Client(),
	}, true)
	if err != nil {
		t.Fatalf("registerOptions: %v", err)
	}
	defer release()

	// Fetch rewritten playlist and extract the rewritten segment URL.
	resp, err := http.Get(playlistURL)
	if err != nil {
		t.Fatalf("GET playlist: %v", err)
	}
	plBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("playlist status = %d", resp.StatusCode)
	}

	var rewrittenSegURL string
	for _, line := range strings.Split(string(plBytes), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "http://") {
			rewrittenSegURL = line
			break
		}
	}
	if rewrittenSegURL == "" {
		t.Fatalf("no rewritten segment URL found in playlist:\n%s", string(plBytes))
	}

	// Rewritten segment URL must be allowed.
	segResp, err := http.Get(rewrittenSegURL)
	if err != nil {
		t.Fatalf("GET rewritten seg: %v", err)
	}
	gotSeg, _ := io.ReadAll(segResp.Body)
	segResp.Body.Close()
	if segResp.StatusCode != http.StatusOK || !bytes.Equal(gotSeg, segPayload) {
		t.Fatalf("rewritten seg failed: status=%d len=%d", segResp.StatusCode, len(gotSeg))
	}

	// Arbitrary unrewritten ?u= on the same valid token must be rejected with 403 Forbidden.
	base := playlistURL[:strings.LastIndex(playlistURL, "/")]
	evilURL := base + "/seg.ts?u=" + base64.RawURLEncoding.EncodeToString([]byte(srv.URL+"/secret"))
	evilResp, err := http.Get(evilURL)
	if err != nil {
		t.Fatalf("GET evil URL: %v", err)
	}
	_, _ = io.ReadAll(evilResp.Body)
	evilResp.Body.Close()
	if evilResp.StatusCode != http.StatusForbidden {
		t.Fatalf("unrewritten ?u= status = %d, want 403 Forbidden", evilResp.StatusCode)
	}
	if secretHits.Load() != 0 {
		t.Fatalf("unrewritten target was fetched %d times, want 0", secretHits.Load())
	}
}

func TestValidTailContentRange(t *testing.T) {
	cases := []struct {
		cr        string
		wantStart int64
		wantTotal int64
		ok        bool
	}{
		{"bytes 100-199/200", 100, 200, true},
		{"bytes 100-199/*", 100, 200, true},
		{"bytes 0-199/200", 100, 200, false},   // shifted start offset
		{"bytes 100-199/999", 100, 200, false}, // mismatched total entity size
		{"bytes 200-100/200", 200, 200, false}, // inverted range
		{"", 100, 200, false},                  // missing header
		{"items 100-199/200", 100, 200, false}, // wrong unit
	}
	for _, tc := range cases {
		if got := validTailContentRange(tc.cr, tc.wantStart, tc.wantTotal); got != tc.ok {
			t.Errorf("validTailContentRange(%q, %d, %d) = %v, want %v", tc.cr, tc.wantStart, tc.wantTotal, got, tc.ok)
		}
	}
}

func TestProxyServeCachedHeadRejectsMismatchedTail(t *testing.T) {
	headPart := bytes.Repeat([]byte("H"), 1024)
	foreignTail := bytes.Repeat([]byte("X"), 1024)

	for _, tc := range []struct {
		name string
		send func(w http.ResponseWriter, r *http.Request)
	}{
		{
			name: "mismatched-content-range-start",
			send: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("ETag", `"v1"`)
				w.Header().Set("Content-Range", "bytes 0-1023/2048")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(foreignTail)
			},
		},
		{
			name: "mismatched-etag",
			send: func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("If-Range") != `"v1"` {
					t.Errorf("expected If-Range header \"v1\", got %q", r.Header.Get("If-Range"))
				}
				w.Header().Set("ETag", `"v2"`)
				w.Header().Set("Content-Range", "bytes 1024-2047/2048")
				w.WriteHeader(http.StatusPartialContent)
				_, _ = w.Write(foreignTail)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := httptest.NewServer(http.HandlerFunc(tc.send))
			defer up.Close()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			route := &proxyRoute{
				source:     up.URL + "/video.mp4",
				client:     up.Client(),
				ctx:        ctx,
				cancel:     cancel,
				headData:   headPart,
				headTotal:  2048,
				headType:   "video/mp4",
				headETag:   `"v1"`,
				headRanges: true,
			}
			proxy := &streamProxy{}
			req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/s/tok/stream.mp4", nil)
			req.Header.Set("Range", fmt.Sprintf("bytes=0-%d", 2047))
			rec := httptest.NewRecorder()
			if !proxy.serveCachedHead(rec, req, route) {
				t.Fatalf("expected serveCachedHead to handle request")
			}
			body := rec.Body.Bytes()
			if bytes.Contains(body, []byte("X")) {
				t.Fatalf("foreign tail bytes were spliced into response (len=%d)", len(body))
			}
			if !bytes.Equal(body, headPart) {
				t.Fatalf("expected only cached head (%d bytes) before abort, got %d bytes", len(headPart), len(body))
			}
		})
	}
}
