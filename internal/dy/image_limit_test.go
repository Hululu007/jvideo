package dy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

type repeatReader struct {
	prefix []byte
	rem    int64
	fill   byte
}

func (r *repeatReader) Read(p []byte) (int, error) {
	if len(r.prefix) > 0 {
		n := copy(p, r.prefix)
		r.prefix = r.prefix[n:]
		r.rem -= int64(n)
		return n, nil
	}
	if r.rem <= 0 {
		return 0, io.EOF
	}
	n := len(p)
	if int64(n) > r.rem {
		n = int(r.rem)
	}
	for i := 0; i < n; i++ {
		p[i] = r.fill
	}
	r.rem -= int64(n)
	return n, nil
}

type cancelAfterFirstChunkReader struct {
	chunk  []byte
	sent   bool
	cancel context.CancelFunc
	ctx    context.Context
}

func (r *cancelAfterFirstChunkReader) Read(p []byte) (int, error) {
	if !r.sent {
		r.sent = true
		n := copy(p, r.chunk)
		r.cancel()
		return n, nil
	}
	<-r.ctx.Done()
	return 0, r.ctx.Err()
}

func TestImageLimitExact8MiBPassesAndOver8MiBFails(t *testing.T) {
	const limit = 8 << 20
	for _, tc := range []struct {
		name    string
		size    int64
		wantErr bool
	}{
		{name: "exact_8MiB", size: limit, wantErr: false},
		{name: "over_8MiB_by_1", size: limit + 1, wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Client{
				http: &http.Client{
					Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
						return &http.Response{
							StatusCode:    http.StatusOK,
							Status:        "200 OK",
							Header:        make(http.Header),
							ContentLength: -1,
							Body:          io.NopCloser(&repeatReader{rem: tc.size, fill: 'a'}),
						}, nil
					}),
				},
			}
			got, err := c.Image("https://cdn.test/pic.jpg")
			if tc.wantErr {
				if !errors.Is(err, ErrImageTooLarge) {
					t.Fatalf("Image(%d bytes) err=%v, want ErrImageTooLarge", tc.size, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Image(%d bytes) returned error: %v", tc.size, err)
			}
			if int64(len(got)) != tc.size {
				t.Fatalf("Image(%d bytes) len=%d", tc.size, len(got))
			}
		})
	}
}

func TestImageLimitDownloadImageStreams9MiBAndRejectsOver64MiBAndCancel(t *testing.T) {
	const nineMiB = 9 << 20
	pngHeader := []byte("\x89PNG\r\n\x1a\n")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	c := &Client{
		http: &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "/9m":
					return &http.Response{
						StatusCode:    http.StatusOK,
						Status:        "200 OK",
						Header:        make(http.Header),
						ContentLength: nineMiB,
						Body:          io.NopCloser(&repeatReader{prefix: pngHeader, rem: nineMiB, fill: 'z'}),
					}, nil
				case "/over64m":
					return &http.Response{
						StatusCode:    http.StatusOK,
						Status:        "200 OK",
						Header:        make(http.Header),
						ContentLength: -1,
						Body:          io.NopCloser(&repeatReader{prefix: pngHeader, rem: (64 << 20) + 1024, fill: 'x'}),
					}, nil
				case "/cancel":
					return &http.Response{
						StatusCode:    http.StatusOK,
						Status:        "200 OK",
						Header:        make(http.Header),
						ContentLength: -1,
						Body:          io.NopCloser(&cancelAfterFirstChunkReader{chunk: pngHeader, cancel: cancel, ctx: r.Context()}),
					}, nil
				default:
					return makeResponse(http.StatusNotFound, "not found"), nil
				}
			}),
		},
	}

	dir := t.TempDir()
	tmpPath, head, err := c.DownloadImage(context.Background(), "https://cdn.test/9m", dir)
	if err != nil {
		t.Fatalf("DownloadImage 9MiB failed: %v", err)
	}
	if !bytes.HasPrefix(head, pngHeader) {
		t.Fatalf("head=%x, want PNG prefix", head)
	}
	info, err := os.Stat(tmpPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != nineMiB {
		t.Fatalf("9MiB temp file size=%d, want %d", info.Size(), nineMiB)
	}
	_ = os.Remove(tmpPath)

	// Over 64 MiB must fail with ErrImageTooLarge and leave no partial file.
	overDir := filepath.Join(dir, "over")
	if _, _, err := c.DownloadImage(context.Background(), "https://cdn.test/over64m", overDir); !errors.Is(err, ErrImageTooLarge) {
		t.Fatalf("DownloadImage >64MiB err=%v, want ErrImageTooLarge", err)
	}
	entries, err := os.ReadDir(overDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("over-limit left partial files: %v", entries)
	}

	// Cancel mid-download must return context.Canceled and leave no partial file.
	cancelDir := filepath.Join(dir, "cancel")
	if _, _, err := c.DownloadImage(ctx, "https://cdn.test/cancel", cancelDir); !errors.Is(err, context.Canceled) {
		t.Fatalf("DownloadImage cancel err=%v, want context.Canceled", err)
	}
	entries, err = os.ReadDir(cancelDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("canceled download left partial files: %v", entries)
	}
}
