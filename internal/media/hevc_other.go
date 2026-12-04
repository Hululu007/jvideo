//go:build !windows

package media

import (
	"context"
	"errors"
)

// HasHEVCDecoder reports whether the OS already provides HEVC decoding without
// installing an external extension (always true on macOS/Linux).
func HasHEVCDecoder() bool { return true }

// InstallHEVC is Windows-only: the system players elsewhere decode HEVC
// without an extension.
func InstallHEVC(context.Context, bool, func(int)) (bool, error) {
	return false, errors.New("media: the HEVC extension install is Windows-only")
}
