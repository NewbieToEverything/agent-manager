//go:build !unix && !windows

package store

import (
	"fmt"
	"runtime"
)

// TryProfileLock takes an exclusive lock until release. A competing
// holder returns acquired=false without waiting.
func TryProfileLock(string) (func(), bool, error) {
	return nil, false, fmt.Errorf("cannot lock the profile on %s", runtime.GOOS)
}
