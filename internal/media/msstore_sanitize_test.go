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

func TestValidateStoreDownloadURL(t *testing.T) {
	okURLs := []string{
		"http://tlu.dl.delivery.mp.microsoft.com/filestreamingservice/files/abc",
		"https://tlu.dl.delivery.mp.microsoft.com/filestreamingservice/files/abc",
		"https://download.microsoft.com/pkg.appxbundle",
	}
	for _, u := range okURLs {
		if err := validateStoreDownloadURL(u); err != nil {
			t.Errorf("validateStoreDownloadURL(%q) unexpected error: %v", u, err)
		}
	}
	badURLs := []string{
		"",
		"http://evil.example.com/pkg.appxbundle",
		"http://dl.delivery.mp.microsoft.com.evil.com/pkg.appxbundle",
		"file:///C:/pkg.appxbundle",
	}
	for _, u := range badURLs {
		if err := validateStoreDownloadURL(u); err == nil {
			t.Errorf("validateStoreDownloadURL(%q) = nil, want error", u)
		}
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
	if strings.Contains(text, "-LiteralPath") {
		t.Fatalf("Add-AppxPackage does not support -LiteralPath; must use -Path")
	}
	if !strings.Contains(text, "Add-AppxPackage -Path $env:JVIDEO_HEVC_PATH") {
		t.Fatalf("hevc_windows.go must pass package path via Add-AppxPackage -Path $env:JVIDEO_HEVC_PATH")
	}
}
