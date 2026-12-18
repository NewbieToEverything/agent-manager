//go:build !windows

package stderrlog

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// swap points descriptor 2 at logFile. The saved terminal is close-on-exec,
// so only a child handed it explicitly gets it.
func swap(logFile *os.File) (terminal *os.File, putBack func() error, err error) {
	saved, err := unix.FcntlInt(uintptr(unix.Stderr), unix.F_DUPFD_CLOEXEC, unix.Stderr+1)
	if err != nil {
		return nil, nil, os.NewSyscallError("dup stderr", err)
	}
	terminal = os.NewFile(uintptr(saved), os.Stderr.Name())
	if err := unix.Dup2(int(logFile.Fd()), unix.Stderr); err != nil {
		return nil, nil, errors.Join(os.NewSyscallError("redirect stderr", err), terminal.Close())
	}
	return terminal, func() error {
		return errors.Join(os.NewSyscallError("restore stderr", unix.Dup2(saved, unix.Stderr)), terminal.Close())
	}, nil
}
