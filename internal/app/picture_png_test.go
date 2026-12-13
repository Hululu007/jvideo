package app

import (
	"bytes"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/transfer"
)

// copyGIF is a GIF of two 8x8 frames, red then blue.
func copyGIF(t *testing.T) []byte {
	t.Helper()
	pal := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	frames := make([]*image.Paletted, 2)
	for i := range frames {
		frames[i] = image.NewPaletted(image.Rect(0, 0, 8, 8), pal)
		if i == 1 {
			for j := range frames[i].Pix {
				frames[i].Pix[j] = 1
			}
		}
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{Image: frames, Delay: []int{0, 0}, Config: image.Config{ColorModel: pal, Width: 8, Height: 8}}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// copyWebP is an animated WebP of two 4x4 frames, red then blue.
const copyWebP = "524946468400000057454250565038580a00000002000000030000030000" +
	"414e494d06000000ffffffff0000414e4d46280000000000000000000300" +
	"00030000fa0000025650384c0f0000002f03c000000710e58ffe0722a2ff" +
	"0100414e4d4628000000000000000000030000030000fa0000005650384c" +
	"0f0000002f03c000000710d1fefe0722a2ff0100"

// A picture the clipboard cannot take as it is decodes to a PNG of its
// picture: a GIF, an animated WebP's first frame and a JPEG among them.
func TestPicturePNGMakesAClipboardPNG(t *testing.T) {
	t.Parallel()
	var jpg bytes.Buffer
	src := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			src.SetRGBA(x, y, color.RGBA{G: 200, A: 255})
		}
	}
	if err := jpeg.Encode(&jpg, src, nil); err != nil {
		t.Fatal(err)
	}
	webp, err := hex.DecodeString(copyWebP)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		data []byte
		w, h int
	}{
		"gif":  {copyGIF(t), 8, 8},
		"jpeg": {jpg.Bytes(), 8, 8},
		"webp": {webp, 4, 4},
	} {
		pngData, err := picturePNG(tc.data)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		img, err := png.Decode(bytes.NewReader(pngData))
		if err != nil {
			t.Fatalf("%s: not a PNG: %v", name, err)
		}
		if b := img.Bounds(); b.Dx() != tc.w || b.Dy() != tc.h {
			t.Fatalf("%s: %v, want %dx%d", name, b, tc.w, tc.h)
		}
	}
	pngData, err := picturePNG(copyGIF(t))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(pngData))
	if err != nil {
		t.Fatal(err)
	}
	r, _, b, _ := img.At(0, 0).RGBA()
	if r <= b {
		t.Fatalf("r=%d b=%d, want the red first frame", r, b)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatal(err)
	}
	same, err := picturePNG(pngBuf.Bytes())
	if err != nil || !bytes.Equal(same, pngBuf.Bytes()) {
		t.Fatalf("a PNG was not kept as it is: %v", err)
	}
	if _, err := picturePNG([]byte("not an image")); err == nil {
		t.Fatal("invalid bytes unexpectedly decoded to PNG")
	}
}

// The clipboard carries the picture's own file, so an animation keeps its
// frames, and a PNG of its picture.
func TestPictureDataOffersTheFileAndThePicture(t *testing.T) {
	t.Parallel()
	webpData, err := hex.DecodeString(copyWebP)
	if err != nil {
		t.Fatal(err)
	}
	a := &app{}
	for name, tc := range map[string]struct {
		url  string
		data []byte
		ext  string
	}{
		"gif":  {"https://x.test/copy-data.gif", copyGIF(t), ".gif"},
		"webp": {"https://x.test/copy-data.image", webpData, ".webp"},
	} {
		d := a.pictureData(tc.url, tc.data)
		if n := len(d.Items()); n != 1 {
			t.Fatalf("%s: %d clipboard items, want the file and the PNG in one", name, n)
		}
		files, err := d.Files()
		if err != nil || len(files) != 1 {
			t.Fatalf("%s: files %v: %v", name, files, err)
		}
		t.Cleanup(func() { os.Remove(files[0]) })
		if filepath.Ext(files[0]) != tc.ext {
			t.Fatalf("%s: file %q ext, want %q", name, files[0], tc.ext)
		}
		if filepath.Base(filepath.Dir(files[0])) != "Jvideo-copy" {
			t.Fatalf("%s: scratch dir %q, want Jvideo-copy", name, filepath.Dir(files[0]))
		}
		got, err := os.ReadFile(files[0])
		if err != nil || !bytes.Equal(got, tc.data) {
			t.Fatalf("%s: copied file bytes mismatch: err=%v", name, err)
		}
		formats := d.Formats()
		for _, want := range []transfer.Format{transfer.FileList, transfer.URIList, transfer.PNG} {
			if !slices.Contains(formats, want) {
				t.Fatalf("%s: formats %v missing %v", name, formats, want)
			}
		}
		pngData, err := d.Read(transfer.PNG)
		if err != nil || !bytes.HasPrefix(pngData, []byte("\x89PNG")) {
			t.Fatalf("%s: PNG: %v", name, err)
		}
	}
	if empty := a.pictureData("https://x.test/copy-nothing.gif", nil); len(empty.Formats()) != 0 {
		t.Fatalf("no data offered %v", empty.Formats())
	}
}

func TestPruneOlderRemovesStaleFilesAndKeepsRecent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	oldFile := filepath.Join(dir, "old.gif")
	newFile := filepath.Join(dir, "new.gif")
	if err := os.WriteFile(oldFile, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newFile, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	stale := time.Now().Add(-25 * time.Hour)
	if err := os.Chtimes(oldFile, stale, stale); err != nil {
		t.Fatal(err)
	}
	pruneOlder(dir, 24*time.Hour)
	if _, err := os.Stat(oldFile); !os.IsNotExist(err) {
		t.Fatalf("stale file was not pruned: err=%v", err)
	}
	if _, err := os.Stat(newFile); err != nil {
		t.Fatalf("fresh file was unexpectedly pruned: err=%v", err)
	}
}

func TestCopyCommentPicClipboardAndToasts(t *testing.T) {
	origWrite := writeClipboard
	t.Cleanup(func() { writeClipboard = origWrite })

	var wrote transfer.Data
	writeClipboard = func(data transfer.Data) error {
		wrote = data
		return nil
	}

	gifData := copyGIF(t)
	a := &app{posted: make(chan func(), 4)}
	a.picViewer.img = newImages(func(u string) ([]byte, error) {
		switch u {
		case "https://x.test/copy-e2e.gif":
			return gifData, nil
		case "https://x.test/copy-empty.gif":
			return nil, nil
		default:
			return nil, errors.New("network down")
		}
	}, a.post)

	setToast := func(msg string) { a.toast = msg }
	// Animated GIF copy succeeds and preserves raw GIF bytes in clipboard file + PNG.
	a.copyCommentPic(a.picViewer.img, "https://x.test/copy-e2e.gif", setToast)
	(<-a.posted)()
	if a.toast != "图片已复制" {
		t.Fatalf("toast = %q, want 图片已复制", a.toast)
	}
	files, err := wrote.Files()
	if err != nil || len(files) != 1 {
		t.Fatalf("clipboard files = %v, err=%v", files, err)
	}
	t.Cleanup(func() { os.Remove(files[0]) })
	raw, err := os.ReadFile(files[0])
	if err != nil || !bytes.Equal(raw, gifData) {
		t.Fatalf("clipboard file did not preserve animated GIF bytes: err=%v", err)
	}
	if !slices.Contains(wrote.Formats(), transfer.PNG) {
		t.Fatalf("clipboard formats %v missing PNG", wrote.Formats())
	}

	// Empty payload reports conversion failure.
	a.toast = ""
	a.copyCommentPic(a.picViewer.img, "https://x.test/copy-empty.gif", setToast)
	(<-a.posted)()
	if a.toast != "复制图片失败：图片无法转换" {
		t.Fatalf("empty payload toast = %q", a.toast)
	}

	// Fetch failure reports error.
	a.toast = ""
	a.copyCommentPic(a.picViewer.img, "https://x.test/copy-fail.gif", setToast)
	(<-a.posted)()
	if !strings.HasPrefix(a.toast, "复制图片失败：network down") {
		t.Fatalf("fetch error toast = %q", a.toast)
	}
}
