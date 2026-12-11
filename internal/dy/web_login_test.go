package dy

import (
	"strings"
	"testing"
)

// Ported from upstream's TestLoginScriptsChrome66CompatibilityAndQRFormats
// (14ef668, #555): only the PassportVerifyJS checks, since Jvideo's other
// login scripts still live in internal/app/web.go.
func TestPassportVerifyJS(t *testing.T) {
	t.Parallel()
	pv := PassportVerifyJS(`{"account_flow":"verify","url":"https://cdn.example/v.js"}`)
	if strings.Contains(pv, "catch {") || strings.Contains(pv, "catch{") {
		t.Errorf("PassportVerifyJS uses optional catch binding, unsupported by Chrome 66")
	}
	for _, want := range []string{
		`webpackChunkdouyin_web`,
		`x-tt-verify-passport-decision`,
		`"second_verify"`,
		`parsed.verify_from !== "verify_center"`,
	} {
		if !strings.Contains(pv, want) {
			t.Errorf("PassportVerifyJS missing %q", want)
		}
	}
	for _, forbidden := range []string{
		`window.fetch =`,
		`XMLHttpRequest.prototype.open =`,
	} {
		if strings.Contains(pv, forbidden) {
			t.Errorf("PassportVerifyJS must not hook native APIs (%q)", forbidden)
		}
	}
	if !strings.Contains(PassportVerifyJS(`a"b`), `"a\"b"`) {
		t.Errorf("PassportVerifyJS did not JSON-quote the decision safely")
	}
}
