package app

import (
	"strings"
	"testing"
)

// #363, #421: both macOS WKWebView and Windows WebView2 need guarded synthetic
// mousemove warming on hidden signing/verification pages that receive no real
// pointer input.
func TestPointerWarmScriptsByPlatform(t *testing.T) {
	if !strings.Contains(pointerSeenJS, "e.isTrusted") || !strings.Contains(pointerSeenJS, "__mdPointerSeen") {
		t.Fatalf("pointerSeenJS missing trusted mousemove tracking: %q", pointerSeenJS)
	}
	if !strings.Contains(pointerWarmJS, "if (!window.__mdPointerSeen)") ||
		!strings.Contains(pointerWarmJS, `new MouseEvent("mousemove"`) ||
		!strings.Contains(pointerWarmJS, "setTimeout(r, 300)") {
		t.Fatalf("pointerWarmJS missing guarded synthetic mousemove: %q", pointerWarmJS)
	}
}
