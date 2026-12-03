package media

import (
	"os"
	"strings"
	"testing"
)

func TestSanitizeStoreFileName(t *testing.T) {
	valid := "Microsoft.HEVCVideoExtension_2.4.149.0_neutral_~_8wekyb3d8bbwe"
	got, err := sanitizeStoreFileName(valid)
	if err != nil || got != valid {
		t.Fatalf("sanitizeStoreFileName(%q) = (%q, %v), want valid", valid, got, err)
	}
	bad := []string{
		"",
		".",
		"..",
		"../evil",
		`..\evil`,
		`foo/bar`,
		`foo\bar`,
		"pkg';Start-Process calc;'",
		"pkg$(whoami)",
		"pkg with space",
	}
	for _, s := range bad {
		if got, err := sanitizeStoreFileName(s); err == nil {
			t.Errorf("sanitizeStoreFileName(%q) = %q, want error", s, got)
		}
	}
}

func TestXMLEscapeText(t *testing.T) {
	in := `<cat>&"a'b`
	got := xmlEscapeText(in)
	if strings.ContainsAny(got, "<>\"") || !strings.Contains(got, "&lt;cat&gt;&amp;") {
		t.Fatalf("xmlEscapeText(%q) = %q", in, got)
	}
}

func TestHEVCWindowsUsesEnvPathAndJvideoBrand(t *testing.T) {
	src, err := os.ReadFile("hevc_windows.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	if strings.Contains(text, "MyDouyin") || strings.Contains(text, "mydouyin-hevc-") {
		t.Fatalf("hevc_windows.go still contains legacy MyDouyin branding")
	}
	if !strings.Contains(text, "-LiteralPath $env:JVIDEO_HEVC_PATH") {
		t.Fatalf("hevc_windows.go must pass package path via $env:JVIDEO_HEVC_PATH")
	}
}
