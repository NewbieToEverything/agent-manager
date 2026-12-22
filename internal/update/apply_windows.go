//go:build windows

package update

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

const (
	archiveExt = ".zip"
	binaryName = "agent-manager.exe"
)

// swapBinary moves target aside and staged into its place: Windows lets a
// running executable be renamed but not replaced or deleted. A binary moved
// aside stays locked while a manager started from it runs, and a restart
// keeps the old manager alive as the new one's parent, so each update moves
// target to a name of its own instead of reusing one still in use.
func swapBinary(staged, target string) error {
	return swapAside(staged, target, renameRetrying(os.Rename, time.Sleep, heldByAnotherProcess))
}

func swapAside(staged, target string, rename func(from, to string) error) error {
	removeAsideBinaries(target)
	old := fmt.Sprintf("%s.old-%d", target, time.Now().UnixNano())
	if err := rename(target, old); err != nil {
		os.Remove(staged)
		return err
	}
	if err := rename(staged, target); err != nil {
		restoreErr := rename(old, target)
		os.Remove(staged)
		if restoreErr != nil {
			return fmt.Errorf("%w; the previous binary could not be put back and remains at %s: %w", err, old, restoreErr)
		}
		return err
	}
	return nil
}

// heldByAnotherProcess reports a rename refused while another process, such
// as a virus scanner reading a freshly written binary, has the file open
// without delete sharing. It clears once that process closes the file.
func heldByAnotherProcess(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}

// removeAsideBinaries deletes what earlier updates moved aside. One that a
// running manager still holds refuses the delete and waits for a later
// update.
func removeAsideBinaries(target string) {
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil {
		return
	}
	prefix := filepath.Base(target) + ".old-"
	for _, entry := range entries {
		stamp, ok := strings.CutPrefix(entry.Name(), prefix)
		if !ok {
			continue
		}
		if _, err := strconv.ParseInt(stamp, 10, 64); err == nil {
			os.Remove(filepath.Join(filepath.Dir(target), entry.Name()))
		}
	}
}
