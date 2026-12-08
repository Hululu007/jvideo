package media

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
	"github.com/egoist/mygo/ui"
)

func TestLayerReleasesPixelsAndNativeObjects(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow integration test in short mode")
	}
	path, err := filepath.Abs("../../testdata/silent.mp4")
	if err != nil {
		t.Fatal(err)
	}
	live, err := OpenNative(t.Context(), "file://"+path, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if w, h, err := live.WaitReady(); err != nil || w != 160 || h != 90 {
		t.Fatalf("ready: %dx%d %v", w, h, err)
	}
	live.Pause() // as app.build leaves it: the layer must still get a picture
	onMain := func(fn func()) {
		t.Helper()
		done := make(chan struct{})
		block := objc.NewBlock(func(_ objc.Block) { fn(); close(done) })
		defer block.Release()
		func() {
			defer autorelease()()
			objc.ID(objc.GetClass("NSOperationQueue")).Send(sel("mainQueue")).Send(sel("addOperationWithBlock:"), block)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("main queue did not execute video-layer operation")
		}
	}
	var layer *Layer
	onMain(func() { layer, err = live.NewLayer() })
	if err != nil {
		t.Fatal(err)
	}
	defer onMain(layer.Close)
	if live.out != 0 || live.frame != nil {
		t.Fatal("native layer retained the RGBA output or pixels")
	}
	for end := time.Now().Add(3 * time.Second); !layer.Ready(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("paused native layer never got its first picture")
		}
	}
	live.Seek(250 * time.Millisecond)
	live.Play()
	deadline := time.Now().Add(2 * time.Second)
	for live.Seeking() && time.Now().Before(deadline) {
		f, err := live.Frame()
		if err != nil {
			t.Fatal(err)
		}
		if f.Image != nil {
			t.Fatal("native presentation allocated an RGBA frame")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if live.Seeking() || live.Position() < 200*time.Millisecond {
		t.Fatal("seek without pixel output did not resume")
	}
	for _, paused := range []bool{false, true} {
		if paused {
			live.Pause()
		} else {
			live.Play()
		}
		image, err := live.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if image.Bounds().Dx() != 160 || image.Bounds().Dy() != 90 {
			t.Fatalf("snapshot dimensions: %v", image.Bounds())
		}
		if live.out != 0 || live.frame != nil {
			t.Fatal("capture left a permanent pixel output")
		}
	}
	lib, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		t.Fatal(err)
	}
	var initWeak func(unsafe.Pointer, objc.ID) objc.ID
	var loadWeak func(unsafe.Pointer) objc.ID
	var destroyWeak func(unsafe.Pointer)
	purego.RegisterLibFunc(&initWeak, lib, "objc_initWeak")
	purego.RegisterLibFunc(&loadWeak, lib, "objc_loadWeak")
	purego.RegisterLibFunc(&destroyWeak, lib, "objc_destroyWeak")
	var weak [2]objc.ID
	func() {
		defer autorelease()()
		initWeak(unsafe.Pointer(&weak[0]), layer.layer)
		initWeak(unsafe.Pointer(&weak[1]), live.item)
	}()
	defer func() { destroyWeak(unsafe.Pointer(&weak[0])); destroyWeak(unsafe.Pointer(&weak[1])) }()
	onMain(layer.Close)
	if err := live.UsePixels(); err != nil {
		t.Fatal(err)
	}
	live.Seek(100 * time.Millisecond)
	live.Play()
	if f, err := live.Next(); err != nil || f.Image == nil {
		t.Fatalf("pixel fallback failed: %v", err)
	}
	live.Close()
	deadline = time.Now().Add(3 * time.Second)
	for {
		alive := func() bool {
			defer autorelease()()
			return loadWeak(unsafe.Pointer(&weak[0])) != 0 || loadWeak(unsafe.Pointer(&weak[1])) != 0
		}()
		if !alive {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("native layer or player item outlived Close")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// A picture shown whole keeps no mask, whose offscreen pass would keep HDR
// video from reaching the display directly; a viewport cropping it gets one.
func TestLayerMasksOnlyWhenCropped(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping slow integration test in short mode")
	}
	path, err := filepath.Abs("../../testdata/silent.mp4")
	if err != nil {
		t.Fatal(err)
	}
	live, err := OpenNative(t.Context(), "file://"+path, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if _, _, err := live.WaitReady(); err != nil {
		t.Fatal(err)
	}
	onMain := func(fn func()) {
		t.Helper()
		done := make(chan struct{})
		block := objc.NewBlock(func(_ objc.Block) { defer close(done); defer autorelease()(); fn() })
		defer block.Release()
		func() {
			defer autorelease()()
			objc.ID(objc.GetClass("NSOperationQueue")).Send(sel("mainQueue")).Send(sel("addOperationWithBlock:"), block)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatal("main queue did not execute video-layer operation")
		}
	}
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		t.Fatal(err)
	}
	var layer *Layer
	onMain(func() { layer, err = live.NewLayer() })
	if err != nil {
		t.Fatal(err)
	}
	defer onMain(layer.Close)
	// Mounted as PlaceIn mounts it, in a host beside MyGo's surface, but
	// with no window or backing layer: AppKit, loaded late into the test
	// process, cannot make layer-backed views.
	const window = 1
	var parent objc.ID
	onMain(func() {
		rect := layerRect{W: 400, H: 300}
		parent = objc.ID(objc.GetClass("NSView")).Send(sel("alloc")).Send(sel("initWithFrame:"), rect)
		layer.surface = objc.ID(objc.GetClass("NSView")).Send(sel("alloc")).Send(sel("initWithFrame:"), rect)
		layer.view = objc.ID(objc.GetClass("NSView")).Send(sel("alloc")).Send(sel("initWithFrame:"), rect)
		parent.Send(sel("addSubview:"), layer.view)
		parent.Send(sel("addSubview:"), layer.surface)
		layer.window = window
	})
	defer onMain(func() { parent.Send(sel("release")) })
	whole := ui.Rect{X: 0, Y: 0, W: 400, H: 225}
	for _, step := range []struct {
		clip   ui.Rect
		radius float32
		turns  int
		bounds layerRect
		mask   layerRect
	}{
		{whole, 0, 0, layerRect{W: 400, H: 225}, layerRect{}},
		{ui.Rect{Y: 100, W: 400, H: 125}, 0, 0, layerRect{W: 400, H: 225}, layerRect{W: 400, H: 125}},
		{ui.Rect{Y: 100, W: 400, H: 125}, 0, 1, layerRect{W: 225, H: 400}, layerRect{X: 100, W: 125, H: 400}},
		{whole, 12, 0, layerRect{W: 400, H: 225}, layerRect{}},
	} {
		var bounds, maskFrame layerRect
		onMain(func() {
			if err = layer.PlaceIn(window, whole, step.clip, false, step.radius, step.turns); err == nil {
				bounds = objc.Send[layerRect](layer.layer, sel("bounds"))
				if mask := layer.layer.Send(sel("mask")); mask != 0 {
					maskFrame = objc.Send[layerRect](mask, sel("frame"))
				}
			}
		})
		if err != nil {
			t.Fatal(err)
		}
		if bounds != step.bounds || maskFrame != step.mask {
			t.Fatalf("%d°, clip %v: bounds %v, mask %v, want %v and %v", step.turns*90, step.clip, bounds, maskFrame, step.bounds, step.mask)
		}
	}
	onMain(func() {
		if objc.Send[bool](layer.layer, sel("respondsToSelector:"), sel("preferredDynamicRange")) {
			if r := layer.layer.Send(sel("preferredDynamicRange")); r == 0 || objc.Send[string](r, sel("UTF8String")) != "high" {
				err = errors.New("the video layer does not ask for the display's HDR headroom")
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

// The video host view sits above embedded WKWebViews in the content view
// hierarchy, so its hitTest: must return nil; otherwise WebKit's
// WKMouseTrackingObserver drops mousemove/pointermove events (MyDouyin #363).
func TestVideoHostViewTransparentToHitTest(t *testing.T) {
	if _, err := purego.Dlopen("/System/Library/Frameworks/AppKit.framework/AppKit", purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	block := objc.NewBlock(func(_ objc.Block) {
		defer autorelease()()
		cls, err := videoHostViewClass()
		if err != nil {
			done <- err
			return
		}
		rect := layerRect{W: 400, H: 300}
		parent := objc.ID(objc.GetClass("NSView")).Send(sel("alloc")).Send(sel("initWithFrame:"), rect)
		defer parent.Send(sel("release"))
		under := objc.ID(objc.GetClass("NSView")).Send(sel("alloc")).Send(sel("initWithFrame:"), rect)
		defer under.Send(sel("release"))
		host := objc.ID(cls).Send(sel("alloc")).Send(sel("initWithFrame:"), rect)
		defer host.Send(sel("release"))
		parent.Send(sel("addSubview:"), under)
		parent.Send(sel("addSubview:"), host)

		pt := layerPoint{X: 200, Y: 150}
		if hit := host.Send(sel("hitTest:"), pt); hit != 0 {
			done <- errors.New("video host view returned non-nil from hitTest:")
			return
		}
		if hit := parent.Send(sel("hitTest:"), pt); hit != under {
			done <- errors.New("parent hitTest: did not fall through video host view to underlying view")
			return
		}
		done <- nil
	})
	defer block.Release()
	func() {
		defer autorelease()()
		objc.ID(objc.GetClass("NSOperationQueue")).Send(sel("mainQueue")).Send(sel("addOperationWithBlock:"), block)
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("main queue did not execute hitTest check")
	}
}
