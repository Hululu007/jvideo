package app

import (
	"bytes"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"douyin/internal/dy"
)

func TestDownloadPhoto9MiBExactBytesNoFallback(t *testing.T) {
	const nineMiB = 9 << 20
	want := make([]byte, nineMiB)
	copy(want, []byte("\x89PNG\r\n\x1a\n"))
	for i := 8; i < len(want); i++ {
		want[i] = byte((i * 31) & 0xff)
	}
	var fallbackHits atomic.Int32
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/origin":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(want)
		case "/fallback":
			fallbackHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("low-res"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	p := stub("推荐", 1)
	s := p.list[0]
	s.v.AwemeType = 68
	s.v.Album = &dy.PhotoAlbum{
		Photos: []dy.Photo{{
			DownloadURL: "https://cdn.test/origin",
			FallbackURL: "https://cdn.test/fallback",
			URL:         "https://cdn.test/fallback",
		}},
	}
	outDir := t.TempDir()
	a := withRoots(&app{c: c, pages: []*page{p}, posted: make(chan func(), 16)})
	a.startDownload(s, downloadAlbumAll, outDir, 0)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case fn := <-a.posted:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
		if len(a.downloads) > 0 && a.downloads[0].state != dlRunning {
			break
		}
	}
	if len(a.downloads) == 0 || a.downloads[0].state != dlDone {
		t.Fatalf("download did not succeed: state=%v saved=%q", a.downloads[0].state, s.saved)
	}
	if fallbackHits.Load() != 0 {
		t.Fatalf("expected no fallback hits for 9MiB photo, got %d", fallbackHits.Load())
	}
	dst := filepath.Join(outDir, albumDir("抖音", s.v), "01.png")
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read saved photo %s: %v", dst, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("saved photo bytes mismatch: got %d bytes, want %d", len(got), len(want))
	}
}

func TestDownloadPhotoOver64MiBFailsWithoutFallbackAndLeavesNoPartial(t *testing.T) {
	var fallbackHits atomic.Int32
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/huge":
			w.Header().Set("Content-Length", "68157440") // 65 MiB
			w.WriteHeader(http.StatusOK)
		case "/fallback":
			fallbackHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("low-res"))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	p := stub("推荐", 1)
	s := p.list[0]
	s.v.AwemeType = 68
	s.v.Album = &dy.PhotoAlbum{
		Photos: []dy.Photo{{
			DownloadURL: "https://cdn.test/huge",
			FallbackURL: "https://cdn.test/fallback",
			URL:         "https://cdn.test/fallback",
		}},
	}
	outDir := t.TempDir()
	a := withRoots(&app{c: c, pages: []*page{p}, posted: make(chan func(), 16)})
	a.startDownload(s, downloadAlbumAll, outDir, 0)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case fn := <-a.posted:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
		if len(a.downloads) > 0 && a.downloads[0].state != dlRunning {
			break
		}
	}
	if len(a.downloads) == 0 || a.downloads[0].state != dlFailed {
		t.Fatalf("expected dlFailed for >64MiB photo, got state=%v saved=%q", a.downloads[0].state, s.saved)
	}
	if fallbackHits.Load() != 0 {
		t.Fatalf("over-limit photo must not silently fall back to lower-res URL, fallbackHits=%d", fallbackHits.Load())
	}
	entries, err := os.ReadDir(filepath.Join(outDir, albumDir("抖音", s.v)))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("over-limit photo left files in album dir: %v", entries)
	}
}

func TestDownloadPhoto403FallsBackToFallbackURL(t *testing.T) {
	want := []byte("RIFF\x00\x00\x00\x00WEBPfallback-data")
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/origin":
			w.WriteHeader(http.StatusForbidden)
		case "/fallback":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(want)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	p := stub("推荐", 1)
	s := p.list[0]
	s.v.AwemeType = 68
	s.v.Album = &dy.PhotoAlbum{
		Photos: []dy.Photo{{
			DownloadURL: "https://cdn.test/origin",
			FallbackURL: "https://cdn.test/fallback",
			URL:         "https://cdn.test/url",
		}},
	}
	outDir := t.TempDir()
	a := withRoots(&app{c: c, pages: []*page{p}, posted: make(chan func(), 16)})
	a.startDownload(s, downloadAlbumAll, outDir, 0)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case fn := <-a.posted:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
		if len(a.downloads) > 0 && a.downloads[0].state != dlRunning {
			break
		}
	}
	if len(a.downloads) == 0 || a.downloads[0].state != dlDone {
		t.Fatalf("expected 403 fallback to succeed, got state=%v saved=%q", a.downloads[0].state, s.saved)
	}
	dst := filepath.Join(outDir, albumDir("抖音", s.v), "01.webp")
	got, err := os.ReadFile(dst)
	if err != nil {
		t.Fatalf("read fallback photo %s: %v", dst, err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("fallback bytes=%q, want %q", got, want)
	}
}

func TestDownloadPhotoCancelCleansUpPartialFile(t *testing.T) {
	started := make(chan struct{})
	c, _ := fakeDouyin(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\n"))
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
		close(started)
		<-r.Context().Done()
	})

	p := stub("推荐", 1)
	s := p.list[0]
	s.v.AwemeType = 68
	s.v.Album = &dy.PhotoAlbum{
		Photos: []dy.Photo{{DownloadURL: "https://cdn.test/slow"}},
	}
	outDir := t.TempDir()
	a := withRoots(&app{c: c, pages: []*page{p}, posted: make(chan func(), 16)})
	a.startDownload(s, downloadAlbumAll, outDir, 0)

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("download did not start")
	}
	a.downloads[0].cancel()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case fn := <-a.posted:
			fn()
		case <-time.After(10 * time.Millisecond):
		}
		if len(a.downloads) == 0 {
			break
		}
	}
	if len(a.downloads) != 0 {
		t.Fatalf("canceled task was not removed: state=%v", a.downloads[0].state)
	}
	entries, err := os.ReadDir(filepath.Join(outDir, albumDir("抖音", s.v)))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("canceled photo download left partial files: %v", entries)
	}
}
