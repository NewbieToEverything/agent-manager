//go:build windows

package update

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// TestHoldRunningHelper is the process TestApplySwapsARunningBinaryAside
// runs from the target path; it lives until its stdin closes.
func TestHoldRunningHelper(t *testing.T) {
	if os.Getenv("AGENT_MANAGER_HOLD_RUNNING") != "1" {
		return
	}
	io.Copy(io.Discard, os.Stdin)
}

// A running executable is mapped with rename sharing but not delete or
// overwrite, so the target has to be a live process image: a plain os.Open
// handle forbids the rename too and would not model the update. The first
// manager outlives a restart as the new one's parent, so a second update
// runs while the first binary moved aside is still locked.
func TestApplySwapsARunningBinaryAside(t *testing.T) {
	self, err := os.Executable()
	testenv.Must(t, err)
	oldBinary, err := os.ReadFile(self)
	testenv.Must(t, err)
	newBinary := []byte("new build bytes")
	archive := releaseArchive(t, newBinary)
	digest := sha256.Sum256(archive)
	serveRelease(t, "v9.9.9", archive, hex.EncodeToString(digest[:]))

	target := filepath.Join(t.TempDir(), binaryName)
	testenv.Must(t, os.WriteFile(target, oldBinary, 0o755))
	running := exec.Command(target, "-test.run=^TestHoldRunningHelper$")
	running.Env = append(os.Environ(), "AGENT_MANAGER_HOLD_RUNNING=1")
	stdin, err := running.StdinPipe()
	testenv.Must(t, err)
	testenv.Must(t, running.Start())
	stopRunning := func() {
		stdin.Close()
		running.Wait()
	}
	defer stopRunning()

	if err := Apply(context.Background(), "v9.9.9", target); err != nil {
		t.Fatalf("apply over a running binary: %v", err)
	}
	swapped, err := os.ReadFile(target)
	testenv.Must(t, err)
	if !bytes.Equal(swapped, newBinary) {
		t.Fatalf("binary not swapped, got %d bytes", len(swapped))
	}
	aside := asideBinaries(t, target)
	if len(aside) != 1 {
		t.Fatalf("binaries moved aside = %v, want one", aside)
	}
	held, err := os.ReadFile(aside[0])
	testenv.Must(t, err)
	if !bytes.Equal(held, oldBinary) {
		t.Fatal("the running binary should sit beside the target")
	}

	if err := Apply(context.Background(), "v9.9.9", target); err != nil {
		t.Fatalf("a second update while the first old binary still runs: %v", err)
	}
	if got := asideBinaries(t, target); len(got) != 2 || got[0] != aside[0] {
		t.Fatalf("binaries moved aside = %v, want the running one kept and one more", got)
	}

	stopRunning()
	unrelated := target + ".old"
	testenv.Must(t, os.WriteFile(unrelated, nil, 0o644))
	if err := Apply(context.Background(), "v9.9.9", target); err != nil {
		t.Fatalf("a third update: %v", err)
	}
	if got := asideBinaries(t, target); len(got) != 1 || got[0] == aside[0] {
		t.Fatalf("binaries moved aside = %v, want only the latest once nothing runs the older ones", got)
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("a file the update did not create was removed: %v", err)
	}
}

func asideBinaries(t *testing.T, target string) []string {
	t.Helper()
	matches, err := filepath.Glob(target + ".old-*")
	testenv.Must(t, err)
	return matches
}

func swapFixture(t *testing.T) (staged, target string) {
	t.Helper()
	dir := t.TempDir()
	staged = filepath.Join(dir, binaryName+".update")
	target = filepath.Join(dir, binaryName)
	testenv.Must(t, os.WriteFile(staged, []byte("new build"), 0o755))
	testenv.Must(t, os.WriteFile(target, []byte("old build"), 0o755))
	return staged, target
}

func sharingViolation(from, to string) error {
	return &os.LinkError{Op: "rename", Old: from, New: to, Err: windows.ERROR_SHARING_VIOLATION}
}

func renameHeldFrom(source string, times int) func(from, to string) error {
	return func(from, to string) error {
		if from == source && times != 0 {
			times--
			return sharingViolation(from, to)
		}
		return os.Rename(from, to)
	}
}

func retryingWithoutWait(rename func(from, to string) error) func(from, to string) error {
	return renameRetrying(rename, func(time.Duration) {}, heldByAnotherProcess)
}

func assertBinary(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	testenv.Must(t, err)
	if string(got) != want {
		t.Fatalf("%s = %q, want %q", filepath.Base(path), got, want)
	}
}

func TestSwapAsideWaitsOutAScannerHold(t *testing.T) {
	staged, target := swapFixture(t)
	if err := swapAside(staged, target, retryingWithoutWait(renameHeldFrom(target, 2))); err != nil {
		t.Fatalf("swap after a short hold: %v", err)
	}
	assertBinary(t, target, "new build")
	if aside := asideBinaries(t, target); len(aside) != 1 {
		t.Fatalf("binaries moved aside = %v, want one", aside)
	}
}

func TestSwapAsideRestoresTheOldBinaryWhenTheHoldPersists(t *testing.T) {
	staged, target := swapFixture(t)
	err := swapAside(staged, target, retryingWithoutWait(renameHeldFrom(staged, -1)))
	if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("err = %v, want the sharing violation", err)
	}
	assertBinary(t, target, "old build")
	if aside := asideBinaries(t, target); len(aside) != 0 {
		t.Fatalf("binaries left aside = %v, want the old one back in place", aside)
	}
	if _, err := os.Stat(staged); !os.IsNotExist(err) {
		t.Fatalf("staged binary should be removed: %v", err)
	}
}

func TestSwapAsideReportsAccessDeniedAtOnce(t *testing.T) {
	staged, target := swapFixture(t)
	denied := func(from, to string) error {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: windows.ERROR_ACCESS_DENIED}
	}
	slept := false
	rename := renameRetrying(denied, func(time.Duration) { slept = true }, heldByAnotherProcess)
	if err := swapAside(staged, target, rename); !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("err = %v, want access denied", err)
	}
	if slept {
		t.Fatal("access denied was retried")
	}
	assertBinary(t, target, "old build")
}

func TestSwapAsideNamesTheOldBinaryWhenItCannotBePutBack(t *testing.T) {
	staged, target := swapFixture(t)
	refused := func(from, to string) error {
		switch from {
		case target:
			return os.Rename(from, to)
		case staged:
			return &os.LinkError{Op: "rename", Old: from, New: to, Err: windows.ERROR_ACCESS_DENIED}
		}
		return sharingViolation(from, to)
	}
	err := swapAside(staged, target, refused)
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) || !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("err = %v, want the install and the restore failures", err)
	}
	aside := asideBinaries(t, target)
	if len(aside) != 1 {
		t.Fatalf("binaries moved aside = %v, want the old one kept", aside)
	}
	assertBinary(t, aside[0], "old build")
	if !strings.Contains(err.Error(), aside[0]) {
		t.Fatalf("err = %v, want it to name %s", err, aside[0])
	}
	if _, statErr := os.Stat(target); !os.IsNotExist(statErr) {
		t.Fatalf("target should be missing: %v", statErr)
	}
}
