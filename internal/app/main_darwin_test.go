package app

import (
	"os"
	"runtime"
	"testing"

	"github.com/ebitengine/purego"
	"github.com/egoist/mygo/ui"
)

func init() { runtime.LockOSThread() }

// stubDownloadableDarwinFonts pre-registers macOS optional/downloadable CJK
// font aliases used by reader presets with a guaranteed pre-installed system
// font. On headless macOS CI runners where assets like Kaiti.ttc are not
// installed, CoreText's CTFontDescriptorCreateMatchingFontDescriptor blocks
// indefinitely waiting on FontRegistryUI XPC with no timeout.
func stubDownloadableDarwinFonts() {
	for _, path := range []string{
		"/System/Library/Fonts/Supplemental/Arial.ttf",
		"/System/Library/Fonts/Helvetica.ttc",
		"/System/Library/Fonts/Geneva.ttf",
	} {
		data, err := os.ReadFile(path)
		if err != nil || len(data) == 0 {
			continue
		}
		if err := ui.RegisterFont(data, "Kaiti SC"); err != nil {
			continue
		}
		for _, family := range []string{"STKaiti", "KaiTi", "Songti SC"} {
			_ = ui.RegisterFont(data, family)
		}
		return
	}
}

// AVPlayer needs the main thread's run loop even when a Tester draws the UI.
func TestMain(m *testing.M) {
	stubDownloadableDarwinFonts()
	h, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		panic(err)
	}
	var run func()
	purego.RegisterLibFunc(&run, h, "CFRunLoopRun")
	go func() { os.Exit(m.Run()) }()
	run()
}
