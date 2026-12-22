package tmux

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"

	"golang.org/x/sys/unix"
)

// processArgs reads pid's arguments the way ps does, kept apart so a path
// with spaces stays one argument. alive is false once pid has exited,
// reaped or not.
func processArgs(pid int) (args []string, alive bool) {
	buf, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil {
		// The kernel refuses alike a process that exited and one another
		// user owns, and answers a running one of ours without needing a
		// descriptor. Only another user's process refuses a signal too.
		return nil, errors.Is(unix.Kill(pid, 0), unix.EPERM)
	}
	if len(buf) < 4 {
		return nil, true
	}
	argc := int(binary.NativeEndian.Uint32(buf))
	// The executable path comes first, padded with NULs, then the arguments.
	_, rest, found := bytes.Cut(buf[4:], []byte{0})
	args = strings.SplitN(string(bytes.TrimLeft(rest, "\x00")), "\x00", argc+1)
	if !found || len(args) < argc {
		return nil, true
	}
	return args[:argc], true
}
