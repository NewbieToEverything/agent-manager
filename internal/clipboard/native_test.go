//go:build linux

package clipboard

import (
	"bytes"
	"errors"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
	designclip "golang.design/x/clipboard"
)

func saveNativeSeams(t *testing.T) {
	t.Helper()
	origInit, origRead := nativeClipboardInit, nativeClipboardRead
	t.Cleanup(func() {
		nativeClipboardInit, nativeClipboardRead = origInit, origRead
	})
}

// A first paste with no display variables must not call designclip.Init and
// poison its sync.Once: a later DISPLAY change has to reach the clipboard.
func TestNativeReadRetriesAfterMissingDisplay(t *testing.T) {
	saveNativeSeams(t)
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")

	initCalls := 0
	nativeClipboardInit = func() error {
		initCalls++
		return errors.New("Init must not run without a display")
	}
	readCalls := 0
	nativeClipboardRead = func() ([]byte, error) {
		readCalls++
		return nil, designclip.ErrUnavailable
	}

	_, err := readNativeImage()
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "display") {
		t.Fatalf("native read without display = %v, want a display error", err)
	}
	if initCalls != 0 || readCalls != 0 {
		t.Fatalf("headless native read called Init %d and Read %d times, want 0", initCalls, readCalls)
	}

	t.Setenv("DISPLAY", ":42")
	want := []byte("native-png")
	nativeClipboardRead = func() ([]byte, error) {
		readCalls++
		return want, nil
	}
	got, err := readNativeImage()
	testenv.Must(t, err)
	if !bytes.Equal(got, want) {
		t.Fatalf("native image = %q, want %q", got, want)
	}
	if readCalls != 1 || initCalls != 0 {
		t.Fatalf("after DISPLAY appears, Init calls = %d and Read calls = %d, want 0 and 1", initCalls, readCalls)
	}
}

// Init's failure is cached by the library, but a later X11 Read can still
// recover once a display becomes reachable.
func TestNativeReadRetriesAfterWaylandInitFailure(t *testing.T) {
	saveNativeSeams(t)
	t.Setenv("DISPLAY", ":42")
	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	dir := t.TempDir()
	listener, err := net.Listen("unix", filepath.Join(dir, "wayland-0"))
	testenv.Must(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("XDG_RUNTIME_DIR", dir)

	initCalls := 0
	nativeClipboardInit = func() error {
		initCalls++
		return errors.New("X11 display unavailable")
	}
	readCalls := 0
	nativeClipboardRead = func() ([]byte, error) {
		readCalls++
		if readCalls == 1 {
			return nil, designclip.ErrUnavailable
		}
		return []byte("native-png"), nil
	}

	if _, err := readNativeImage(); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("first native read = %v, want init failure", err)
	}
	got, err := readNativeImage()
	testenv.Must(t, err)
	if string(got) != "native-png" {
		t.Fatalf("retried native image = %q, want native-png", got)
	}
	if initCalls != 2 || readCalls != 2 {
		t.Fatalf("Init calls = %d, Read calls = %d, want 2 and 2", initCalls, readCalls)
	}
}

// An incomplete Wayland environment must not call Init before the socket
// exists; once it does, a later read can initialize and succeed.
func TestNativeReadWaitsForWaylandSocketBeforeInit(t *testing.T) {
	saveNativeSeams(t)
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "wayland-test")
	t.Setenv("XDG_RUNTIME_DIR", "")

	initCalls := 0
	nativeClipboardInit = func() error {
		initCalls++
		return nil
	}
	nativeClipboardRead = func() ([]byte, error) { return []byte("native-png"), nil }

	if _, err := readNativeImage(); err == nil || !strings.Contains(strings.ToLower(err.Error()), "display") {
		t.Fatalf("incomplete Wayland environment = %v, want a display error", err)
	}
	if initCalls != 0 {
		t.Fatalf("Init calls with incomplete environment = %d, want 0", initCalls)
	}

	dir := t.TempDir()
	listener, err := net.Listen("unix", filepath.Join(dir, "wayland-test"))
	testenv.Must(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	got, err := readNativeImage()
	testenv.Must(t, err)
	if string(got) != "native-png" {
		t.Fatalf("retried native image = %q, want native-png", got)
	}
	if initCalls != 1 {
		t.Fatalf("Init calls after socket appeared = %d, want 1", initCalls)
	}
}

func TestNativeReadSerializesConcurrentCalls(t *testing.T) {
	saveNativeSeams(t)
	t.Setenv("DISPLAY", ":42")
	t.Setenv("WAYLAND_DISPLAY", "")
	nativeClipboardInit = func() error {
		t.Fatal("X11 native read should not call Init")
		return nil
	}
	active, maxActive := 0, 0
	nativeClipboardRead = func() ([]byte, error) {
		active++
		if active > maxActive {
			maxActive = active
		}
		time.Sleep(2 * time.Millisecond)
		active--
		return []byte("native-png"), nil
	}

	const callers = 8
	failures := make(chan error, callers)
	var wg sync.WaitGroup
	for range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := readNativeImage()
			if err == nil && string(got) != "native-png" {
				err = errors.New("unexpected native image")
			}
			if err != nil {
				failures <- err
			}
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Fatalf("concurrent native read: %v", err)
	}
	if maxActive != 1 {
		t.Fatalf("concurrent native reads overlapped: max active = %d, want 1", maxActive)
	}
}

func TestNativeReadMapsNoDataToErrNoImage(t *testing.T) {
	saveNativeSeams(t)
	t.Setenv("DISPLAY", ":42")
	t.Setenv("WAYLAND_DISPLAY", "")
	nativeClipboardInit = func() error {
		t.Fatal("X11 native read should not call Init")
		return nil
	}
	nativeClipboardRead = func() ([]byte, error) { return nil, designclip.ErrNoData }

	if _, err := readNativeImage(); !errors.Is(err, ErrNoImage) {
		t.Fatalf("native read error = %v, want ErrNoImage", err)
	}
}
