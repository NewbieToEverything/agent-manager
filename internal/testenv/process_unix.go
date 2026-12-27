//go:build !windows

package testenv

import "syscall"

// ProcessAlive reports whether a pid still has a process behind it, through
// the POSIX signal-0 probe.
func ProcessAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
