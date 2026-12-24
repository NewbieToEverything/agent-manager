//go:build darwin || linux

package clipboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"

	designclip "golang.design/x/clipboard"
)

// Overridable seams so the native retry behavior can be tested without a
// display server. Production always uses golang.design/x/clipboard directly.
var (
	nativeClipboardInit = designclip.Init
	nativeClipboardRead = func() ([]byte, error) {
		return designclip.Read(context.Background(), designclip.FmtImage)
	}
)

func init() {
	// macOS: in-process NSPasteboard via purego (no cgo, no osascript).
	// Reading a ~1MB screenshot is typically under a millisecond after the
	// first call. Linux: in-process X11/Wayland pasteboard when the runtime
	// can open a display; falls through to wl-paste/xclip/WSL when Init
	// fails or no image is set.
	readNativeImage = readNativeClipboard
}

func readNativeClipboard() ([]byte, error) {
	if runtime.GOOS == "linux" {
		// golang.design/x/clipboard.Init uses sync.Once and caches a failed
		// probe forever. Do not call it before the environment names a
		// display: a headless first paste would otherwise disable native
		// reading for the rest of the process even after DISPLAY appears.
		if os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
			return nil, fmt.Errorf("clipboard: no display environment: DISPLAY and WAYLAND_DISPLAY are unset: %w", designclip.ErrUnavailable)
		}
		// The pure-Go X11 backend connects afresh on every Read, so an X11
		// failure never needs Init's cached result. Init is only needed to
		// select the Wayland data-control backend when WAYLAND_DISPLAY is set.
		if os.Getenv("WAYLAND_DISPLAY") != "" {
			if err := nativeClipboardInit(); err != nil {
				data, readErr := nativeClipboardRead()
				if errors.Is(readErr, designclip.ErrNoData) {
					return nil, ErrNoImage
				}
				if readErr == nil {
					return data, nil
				}
				return nil, err
			}
		}
	} else if err := nativeClipboardInit(); err != nil {
		return nil, err
	}
	data, err := nativeClipboardRead()
	if errors.Is(err, designclip.ErrNoData) {
		return nil, ErrNoImage
	}
	if err != nil {
		return nil, err
	}
	return data, nil
}
