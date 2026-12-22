//go:build windows

package stderrlog

import (
	"log"
	"os"

	"golang.org/x/sys/windows"
)

// swap moves the standard handle and both Go writers that captured the old
// one at startup.
func swap(logFile *os.File) (terminal *os.File, putBack func() error, err error) {
	terminal = os.Stderr
	if err := point(logFile); err != nil {
		return nil, nil, err
	}
	return terminal, func() error { return point(terminal) }, nil
}

func point(file *os.File) error {
	if err := windows.SetStdHandle(windows.STD_ERROR_HANDLE, windows.Handle(file.Fd())); err != nil {
		return os.NewSyscallError("SetStdHandle", err)
	}
	os.Stderr = file
	log.SetOutput(file)
	return nil
}
