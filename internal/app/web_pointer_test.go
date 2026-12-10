package app

import (
	"runtime"
	"strings"
	"testing"
)

func TestPointerWarmScriptsByPlatform(t *testing.T) {
	if runtime.GOOS != "darwin" {
		if pointerSeenJS != "" || pointerWarmJS != "" {
			t.Fatalf("expected empty pointer scripts off macOS, got seen=%q warm=%q", pointerSeenJS, pointerWarmJS)
		}
		return
	}
	if !strings.Contains(pointerSeenJS, "e.isTrusted") || !strings.Contains(pointerSeenJS, "__mdPointerSeen") {
		t.Fatalf("pointerSeenJS missing trusted mousemove tracking: %q", pointerSeenJS)
	}
	if !strings.Contains(pointerWarmJS, "if (!window.__mdPointerSeen)") ||
		!strings.Contains(pointerWarmJS, `new MouseEvent("mousemove"`) ||
		!strings.Contains(pointerWarmJS, "setTimeout(r, 300)") {
		t.Fatalf("pointerWarmJS missing guarded synthetic mousemove: %q", pointerWarmJS)
	}
}
