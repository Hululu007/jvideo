package app

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"sync/atomic"
	"testing"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImagesLRUEvictsOldestOnlyAndPreservesRecent(t *testing.T) {
	raw := makeTestPNG(t, 4, 4)
	done := make(chan func(), 64)
	im := newImages(func(url string) ([]byte, error) {
		if url == "failed-old" {
			return nil, errors.New("404")
		}
		return raw, nil
	}, func(fn func()) { done <- fn })
	im.keep = 3
	im.budget = 1 << 20

	load := func(key string) {
		im.get(key)
		(<-done)()
	}

	// Frame 0: failed-old (oldest)
	load("failed-old")
	im.sweep()

	// Frame 1: k1
	load("k1")
	im.sweep()

	// Frame 2: k2
	load("k2")
	im.sweep()

	// Frame 3: k3 -> total 4 > keep(3); only oldest ("failed-old") must be evicted.
	load("k3")
	im.sweep()

	if len(im.m) != 3 {
		t.Fatalf("len(im.m)=%d, want 3 (LRU should evict only oldest)", len(im.m))
	}
	if _, ok := im.m["failed-old"]; ok {
		t.Fatal("oldest failed entry should have been evicted")
	}
	for _, keepKey := range []string{"k1", "k2", "k3"} {
		if im.m[keepKey] == nil {
			t.Fatalf("expected recent entry %q to remain in cache", keepKey)
		}
	}
}

func TestImagesLRUByteBudgetAndAccountingToZero(t *testing.T) {
	// 100x100 RGBA = 40,000 bytes per image.
	raw := makeTestPNG(t, 100, 100)
	const oneBytes = 100 * 100 * 4
	done := make(chan func(), 32)
	im := newImages(func(string) ([]byte, error) { return raw, nil }, func(fn func()) { done <- fn })
	im.keep = 10
	im.budget = 2 * oneBytes

	load := func(key string) {
		im.get(key)
		(<-done)()
	}

	load("a")
	im.sweep() // frame 0 -> 1
	load("b")
	im.sweep() // frame 1 -> 2
	load("c")
	im.sweep() // frame 2 -> 3: 3*oneBytes > 2*oneBytes -> evict "a", keep "b" and "c"

	if len(im.m) != 2 || im.m["a"] != nil || im.m["b"] == nil || im.m["c"] == nil {
		t.Fatalf("byte-budget LRU evicted wrong entries: keys=%v bytes=%d", len(im.m), im.bytes)
	}
	if im.bytes != 2*oneBytes {
		t.Fatalf("im.bytes=%d, want %d", im.bytes, 2*oneBytes)
	}

	// Next frame shows nothing and shrinks budget to 1 byte: all non-visible evicted, bytes == 0.
	im.budget = 1
	im.sweep()
	if len(im.m) != 0 || im.bytes != 0 {
		t.Fatalf("expected all evicted and bytes=0, got len=%d bytes=%d", len(im.m), im.bytes)
	}
}

func TestImagesLRUProtectsVisibleFramePicturesEvenOverBudget(t *testing.T) {
	raw := makeTestPNG(t, 50, 50)
	const oneBytes = 50 * 50 * 4
	done := make(chan func(), 32)
	im := newImages(func(string) ([]byte, error) { return raw, nil }, func(fn func()) { done <- fn })
	im.keep = 2
	im.budget = oneBytes

	// Show 3 pictures in the SAME frame: all 3 are visible and must NOT be evicted.
	for _, k := range []string{"v1", "v2", "v3"} {
		im.get(k)
		(<-done)()
	}
	im.sweep()
	if len(im.m) != 3 || im.bytes != 3*oneBytes {
		t.Fatalf("visible pictures were evicted: len=%d bytes=%d", len(im.m), im.bytes)
	}
}

func TestImagesLRUScrollBackDoesNotRefetchRecentCovers(t *testing.T) {
	raw := makeTestPNG(t, 8, 8)
	var fetches atomic.Int32
	done := make(chan func(), 128)
	im := newImages(func(string) ([]byte, error) {
		fetches.Add(1)
		return raw, nil
	}, func(fn func()) { done <- fn })
	im.keep = 6
	im.budget = 1 << 20

	// Scroll down through pages: [0,1,2] -> [2,3,4] -> [4,5,6] (7 total, exceeds keep=6 by 1).
	show := func(ids ...int) {
		for _, id := range ids {
			k := fmt.Sprintf("cover-%d", id)
			if im.get(k) == nil {
				(<-done)()
				im.get(k)
			}
		}
		im.sweep()
	}

	show(0, 1, 2)
	show(2, 3, 4)
	show(4, 5, 6) // total 7 > 6: only cover-0 (or cover-0/1 oldest) evicted; cover-2,3 remain!
	beforeBack := fetches.Load()
	if beforeBack != 7 {
		t.Fatalf("initial fetches=%d, want 7", beforeBack)
	}

	// Scroll back to [2, 3, 4]: all 3 must still be cached (0 additional fetches!).
	show(2, 3, 4)
	if got := fetches.Load(); got != beforeBack {
		t.Fatalf("scrolling back refetched cached covers: fetches %d -> %d", beforeBack, got)
	}
}
