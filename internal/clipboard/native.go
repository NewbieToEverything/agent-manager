//go:build darwin || linux

package clipboard

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	designclip "golang.design/x/clipboard"
)

// Overridable seams so the native retry behavior can be tested without a
// display server. Production always uses golang.design/x/clipboard directly.
var (
	nativeClipboardMu   sync.Mutex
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

// waylandDisplayAvailable reports whether WAYLAND_DISPLAY names a socket
// this process can likely reach. Calling the library's Init before that
// cacheable probe has a socket would permanently cache a failed init.
func waylandDisplayAvailable() bool {
	display := os.Getenv("WAYLAND_DISPLAY")
	if display == "" {
		return false
	}
	if !filepath.IsAbs(display) {
		runtimeDir := os.Getenv("XDG_RUNTIME_DIR")
		if runtimeDir == "" {
			return false
		}
		display = filepath.Join(runtimeDir, display)
	}
	info, err := os.Stat(display)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func readNativeClipboard() ([]byte, error) {
	// golang.design/x/clipboard writes its Wayland-selection flag in Init and
	// reads it in Read without a shared lock, so serialize our calls around
	// both; its own Read lock still covers concurrent readers in the library.
	nativeClipboardMu.Lock()
	defer nativeClipboardMu.Unlock()
	if runtime.GOOS == "linux" {
		wayland := waylandDisplayAvailable()
		if !wayland && os.Getenv("DISPLAY") == "" {
			return nil, fmt.Errorf("clipboard: no display environment: DISPLAY is unset and WAYLAND_DISPLAY is unavailable: %w", designclip.ErrUnavailable)
		}
		// The pure-Go X11 backend connects afresh on every Read, so an X11
		// failure never needs Init's cached result. Init is only needed to
		// select the Wayland data-control backend when its socket exists;
		// waiting until the socket exists also keeps an early incomplete
		// environment from poisoning the library's sync.Once.
		if wayland {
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
