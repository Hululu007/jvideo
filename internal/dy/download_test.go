package dy

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestDownloadWithProgress(t *testing.T) {
	payload := bytes.Repeat([]byte("a"), 128*1024)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Referer") != "https://www.douyin.com/" {
			http.Error(w, "missing referer", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		flusher, _ := w.(http.Flusher)
		for off := 0; off < len(payload); off += 32 * 1024 {
			end := min(off+32*1024, len(payload))
			_, _ = w.Write(payload[off:end])
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(25 * time.Millisecond)
		}
	}))
	defer srv.Close()

	c := &Client{http: srv.Client()}
	dst := filepath.Join(t.TempDir(), "sub", "video.mp4")
	var samples []DownloadProgress
	if err := c.DownloadWithProgress(context.Background(), srv.URL, dst, func(p DownloadProgress) {
		samples = append(samples, p)
	}); err != nil {
		t.Fatalf("DownloadWithProgress: %v", err)
	}
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read saved file: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("saved bytes mismatch: got %d want %d", len(got), len(payload))
	}
	if len(samples) < 2 {
		t.Fatalf("expected at least start and end progress samples, got %+v", samples)
	}
	if samples[0].Downloaded != 0 || samples[0].Total != int64(len(payload)) {
		t.Fatalf("first sample = %+v, want downloaded=0 total=%d", samples[0], len(payload))
	}
	last := samples[len(samples)-1]
	if last.Downloaded != int64(len(payload)) || last.Total != int64(len(payload)) {
		t.Fatalf("last sample = %+v, want %d/%d", last, len(payload), len(payload))
	}
}

func TestDownloadWithProgressCancelCleansPart(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "1048576")
		_, _ = w.Write(bytes.Repeat([]byte("x"), 4096))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(started)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	ctx, cancel := context.WithCancel(context.Background())
	c := &Client{http: srv.Client()}
	dst := filepath.Join(t.TempDir(), "canceled.mp4")

	done := make(chan error, 1)
	go func() {
		done <- c.DownloadWithProgress(ctx, srv.URL, dst, nil)
	}()
	<-started
	cancel()
	if err := <-done; err == nil {
		t.Fatal("expected error after cancel")
	}
	if _, err := os.Stat(dst); !os.IsNotExist(err) {
		t.Fatalf("canceled file should not exist: %v", err)
	}
	if _, err := os.Stat(dst + ".part"); !os.IsNotExist(err) {
		t.Fatalf("canceled .part file should be removed: %v", err)
	}
}
