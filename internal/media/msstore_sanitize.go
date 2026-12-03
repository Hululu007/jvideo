package media

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
)

// sanitizeStoreFileName validates a Microsoft Store package full name before
// using it as a local filename (e.g. Microsoft.HEVCVideoExtension_2.4.149.0_neutral_~_8wekyb3d8bbwe).
func sanitizeStoreFileName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "", errors.New("media: empty or invalid Store package name")
	}
	if len(name) > 200 {
		return "", errors.New("media: Store package name too long")
	}
	for i := range len(name) {
		c := name[i]
		ok := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-' || c == '~'
		if !ok {
			return "", fmt.Errorf("media: unsafe character %q in Store package name", c)
		}
	}
	if strings.Contains(name, "..") {
		return "", errors.New("media: Store package name contains path traversal")
	}
	return name, nil
}

// xmlEscapeText escapes s for safe interpolation inside XML text nodes.
func xmlEscapeText(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}
