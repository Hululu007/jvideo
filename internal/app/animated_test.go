package app

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"os"
	"testing"
)

// #230: an animated WebP's frames draw over what the ones before left: the
// fixture's second frame, a green square in the middle, keeps the red
// around it, lossless or lossy; a still picture has no frames to play.
func TestWebPFramesDrawOverTheLast(t *testing.T) {
	t.Parallel()
	for _, f := range []string{"comment-anim.webp", "comment-anim-lossy.webp"} {
		data, err := os.ReadFile("../../testdata/" + f)
		if err != nil {
			t.Fatal(err)
		}
		d, n := motionDecoder(data)
		if d == nil || n <= len(data) {
			t.Fatalf("%s: no frames to play (d=%v, bytes=%d)", f, d, n)
		}
		want := []struct{ corner, middle [3]bool }{ // which of red, green, blue is up
			{[3]bool{true, false, false}, [3]bool{true, false, false}},
			{[3]bool{true, false, false}, [3]bool{false, true, false}},
			{[3]bool{false, false, true}, [3]bool{false, false, true}},
		}
		up := func(img image.Image, x, y int) [3]bool {
			r, g, b, _ := img.At(x, y).RGBA()
			return [3]bool{r > 0xb000, g > 0xb000, b > 0xb000}
		}
		for i, w := range want {
			fr, err := d.Next()
			if err != nil {
				t.Fatalf("%s frame %d: %v", f, i, err)
			}
			if c, m := up(fr.Image, 1, 1), up(fr.Image, 16, 16); c != w.corner || m != w.middle {
				t.Errorf("%s frame %d: corner %v middle %v, want %v %v", f, i, c, m, w.corner, w.middle)
			}
		}
		if _, err := d.Next(); err != io.EOF {
			t.Errorf("%s after last frame: err=%v, want io.EOF", f, err)
		}
		if err := d.Rewind(); err != nil {
			t.Fatalf("%s Rewind: %v", f, err)
		}
		fr, err := d.Next()
		if err != nil {
			t.Fatalf("%s frame 0 after Rewind: %v", f, err)
		}
		if c, m := up(fr.Image, 1, 1), up(fr.Image, 16, 16); c != want[0].corner || m != want[0].middle {
			t.Errorf("%s frame 0 after Rewind: corner %v middle %v, want %v %v", f, c, m, want[0].corner, want[0].middle)
		}
	}
	animated, _ := os.ReadFile("../../testdata/comment-anim.webp")
	if d, _ := motionDecoder(webPPreview(animated)); d != nil {
		t.Error("a still WebP plays")
	}

	// Setting dispose-to-background (bit 0) on frame 0 clears the corner before frame 1 draws only the middle.
	disposed := append([]byte(nil), animated...)
	if idx := bytes.Index(disposed[webPHeader:], []byte("ANMF")); idx >= 0 {
		disposed[webPHeader+idx+8+15] |= 0x01
		d, err := newWebPAnim(disposed)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.Next(); err != nil {
			t.Fatal(err)
		}
		fr, err := d.Next()
		if err != nil {
			t.Fatal(err)
		}
		_, _, _, a := fr.Image.At(1, 1).RGBA()
		_, g, _, ma := fr.Image.At(16, 16).RGBA()
		if a != 0 || ma == 0 || g <= 0xb000 {
			t.Fatalf("clearBGs disposal: corner alpha=%d, middle=(g=%d,a=%d)", a, g, ma)
		}
	}
}

func TestMotionDecoderLimitsAndGIF(t *testing.T) {
	t.Parallel()

	// Animated GIF fixture decodes with positive byte budget.
	gifBytes, err := os.ReadFile("../../testdata/comment-anim.gif")
	if err != nil {
		t.Fatal(err)
	}
	if !gifMoves(gifBytes) {
		t.Fatal("gifMoves returned false for animated GIF fixture")
	}
	d, n := motionDecoder(gifBytes)
	if d == nil || n <= len(gifBytes) {
		t.Fatalf("animated GIF motionDecoder = (%v, %d), want decoder and > %d bytes", d, n, len(gifBytes))
	}

	// Single-frame GIF stays static.
	var oneFrame bytes.Buffer
	pal := color.Palette{color.RGBA{R: 255, A: 255}}
	img := image.NewPaletted(image.Rect(0, 0, 8, 8), pal)
	if err := gif.Encode(&oneFrame, img, nil); err != nil {
		t.Fatal(err)
	}
	if gifMoves(oneFrame.Bytes()) {
		t.Fatal("single-frame GIF reported as animated")
	}
	if d, _ := motionDecoder(oneFrame.Bytes()); d != nil {
		t.Fatal("single-frame GIF produced a motion decoder")
	}

	// Truncated/corrupt GIF does not panic or claim animation.
	for _, bad := range [][]byte{
		nil,
		[]byte("GIF89a"),
		append([]byte("GIF89a\x01\x00\x01\x00\x80\x00\x00"), 0, 0),
		append([]byte("GIF89a\x01\x00\x01\x00\x00\x00\x00"), 0x2c, 0, 0),
	} {
		if gifMoves(bad) {
			t.Fatalf("malformed GIF %x reported as animated", bad)
		}
	}

	// Payload exceeding motionMaxBytes stays static.
	oversized := make([]byte, motionMaxBytes+1)
	copy(oversized, gifBytes)
	if d, n := motionDecoder(oversized); d != nil || n != 0 {
		t.Fatalf("oversized payload got (%v, %d), want (nil, 0)", d, n)
	}

	// Animated GIF whose logical screen exceeds motionMaxPixels stays static.
	bigGIF := append([]byte(nil), gifBytes...)
	binary.LittleEndian.PutUint16(bigGIF[6:8], 1025)
	binary.LittleEndian.PutUint16(bigGIF[8:10], 1025)
	if d, n := motionDecoder(bigGIF); d != nil || n != 0 {
		t.Fatalf("oversized GIF canvas got (%v, %d), want (nil, 0)", d, n)
	}

	// Animated WebP whose canvas exceeds motionMaxPixels stays static.
	webpBytes, err := os.ReadFile("../../testdata/comment-anim.webp")
	if err != nil {
		t.Fatal(err)
	}
	bigWebP := append([]byte(nil), webpBytes...)
	putU24 := func(dst []byte, v int) {
		dst[0], dst[1], dst[2] = byte(v), byte(v>>8), byte(v>>16)
	}
	putU24(bigWebP[24:27], 1024) // 1025 px wide
	putU24(bigWebP[27:30], 1024) // 1025 px tall
	if d, n := motionDecoder(bigWebP); d != nil || n != 0 {
		t.Fatalf("oversized WebP canvas got (%v, %d), want (nil, 0)", d, n)
	}
}

func TestImagesMotionBudgetEvictionAndClear(t *testing.T) {
	t.Parallel()
	gifBytes, err := os.ReadFile("../../testdata/comment-anim.gif")
	if err != nil {
		t.Fatal(err)
	}
	var stillBuf bytes.Buffer
	if err := png.Encode(&stillBuf, image.NewRGBA(image.Rect(0, 0, 32, 32))); err != nil {
		t.Fatal(err)
	}

	release := make(chan struct{})
	done := make(chan func(), 8)
	im := newImages(func(u string) ([]byte, error) {
		switch u {
		case "gif":
			return gifBytes, nil
		case "still":
			return stillBuf.Bytes(), nil
		case "inflight-gif":
			<-release
			return gifBytes, nil
		default:
			return nil, io.EOF
		}
	}, func(fn func()) { done <- fn })
	im.keep = 1
	im.budget = 1 << 20

	// Animated GIF loads with player and accounts extra playing bytes.
	im.getMotion("gif", "gif", commentPicEdge)
	(<-done)()
	bmp, player := im.getMotion("gif", "gif", commentPicEdge)
	if bmp == nil || player == nil {
		t.Fatalf("animated GIF getMotion = (%v, %v), want both non-nil", bmp, player)
	}
	w, h := bmp.Size()
	if im.bytes <= w*h*4 {
		t.Fatalf("im.bytes = %d, want > static bitmap bytes %d", im.bytes, w*h*4)
	}
	im.sweep() // frame 0 -> 1

	// Loading another still picture on the next frame evicts the GIF and drops its bytes and player.
	im.getMotion("still", "still", commentPicEdge)
	(<-done)()
	sbmp, splayer := im.getMotion("still", "still", commentPicEdge)
	if sbmp == nil || splayer != nil {
		t.Fatalf("still PNG getMotion = (%v, %v), want bmp and nil player", sbmp, splayer)
	}
	gifEntry := im.m["@motion:gif"]
	im.sweep() // frame 1 -> 2: evicts @motion:gif because keep == 1
	if im.m["@motion:gif"] != nil {
		t.Fatal("animated GIF entry was not evicted past keep limit")
	}
	if gifEntry.player != nil {
		t.Fatal("evicted animated GIF did not clear its player in drop()")
	}
	sw, sh := sbmp.Size()
	if im.bytes != sw*sh*4 {
		t.Fatalf("after eviction im.bytes = %d, want %d", im.bytes, sw*sh*4)
	}

	// Clearing while an animated load is in flight cleanly drops the late player without corrupting im.bytes.
	im.getMotion("inflight-gif", "inflight-gif", commentPicEdge)
	im.clear()
	close(release)
	(<-done)()
	if len(im.m) != 0 || im.bytes != 0 {
		t.Fatalf("stale in-flight animated load corrupted cleared cache: len=%d bytes=%d", len(im.m), im.bytes)
	}
}
