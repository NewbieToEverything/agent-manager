//go:build unix

package inputguard

import (
	"io"
	"os"
	"sync/atomic"

	"golang.org/x/sys/unix"
)

// readSize bounds one call to the terminal. The caller's room is smaller in
// production (Bubble Tea reads 256 bytes), so a burst leaves the rest for the
// next call instead of splitting a message across two reads.
const readSize = 1024

// Guard wraps terminal input for Bubble Tea. Only immediately readable
// continuations are read within a call; no timer delays ready-mode keys.
type Guard struct {
	file *os.File
	// reader is the file in production. Tests replace it to land a reset
	// inside a read.
	reader  io.Reader
	pending []byte
	// reset is bumped by ResetActive. The read loop compares it and drops
	// what it holds, so reset never touches the reader's state directly.
	reset            atomic.Uint64
	gen              uint64
	err              error
	scratch          [readSize]byte
	sampling         atomic.Bool
	replies          chan ColorReply
	color            colorState
	heldSamplingHead int
	readable         func() bool
}

// New wraps a terminal file and makes it the guard ResetActive resets. One
// reader must use it at a time.
func New(file *os.File) *Guard {
	g := &Guard{file: file, reader: file, replies: make(chan ColorReply, 64)}
	g.readable = g.ready
	current.Store(g)
	return g
}

var current atomic.Pointer[Guard]

// ResetActive asks the active guard to drop bytes it is holding, so a command
// handed the terminal (an editor, ssh attach) starts from a clean boundary.
// The read loop performs the drop, because it is the only owner of that state.
func ResetActive() {
	if g := current.Load(); g != nil {
		g.reset.Add(1)
	}
}

func (g *Guard) SetSamplingMode(enabled bool) { g.sampling.Store(enabled) }

func (g *Guard) Replies() <-chan ColorReply { return g.replies }

func (g *Guard) ready() bool {
	fds := []unix.PollFd{{Fd: int32(g.file.Fd()), Events: unix.POLLIN}}
	n, err := unix.Poll(fds, 0)
	return err == nil && n > 0 && fds[0].Revents&unix.POLLIN != 0
}

// Read returns complete ordinary messages and consumes color replies. The
// cancel reader drives the next read when a partial sequence needs more bytes.
func (g *Guard) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	out := p[:0:len(p)]
	read := false
	for {
		if gen := g.reset.Load(); gen != g.gen {
			g.gen = gen
			g.pending = nil
			g.err = nil
			g.color = colorState{}
			g.heldSamplingHead = 0
			out = p[:0:len(p)]
		}
		out = g.scan(out, true)
		room := len(p) - len(out) - len(g.pending)
		// An ESC held as a potential ST can return to ordinary input.
		// Leave room for it if the caller can accommodate both bytes.
		if g.color.sawESC && len(p) > 1 {
			room--
		}
		if g.err != nil {
			out = g.scan(out, false)
			if len(out) > 0 {
				return len(out), nil
			}
			err := g.err
			g.err = nil
			return 0, err
		}
		// Only extend incomplete tails or an entirely consumed color burst.
		ready := (read || len(out) > 0) && (len(g.pending) > 0 || len(out) == 0) && g.readable()
		if room > 0 && (!read && len(out) == 0 || ready) {
			read = true
			if err := g.readOnce(room); err != nil {
				g.err = err
			}
			continue
		}
		if g.sampling.Load() {
			if len(g.pending) > 0 && shortColorHead(g.pending) {
				g.heldSamplingHead = len(g.pending)
			}
		} else if !(ready && room == 0 && len(out) > 0) {
			out = g.scan(out, false)
		}
		if len(out) == 0 && room <= 0 {
			// The caller cannot hold this incomplete non-color sequence.
			g.pending = nil
			g.heldSamplingHead = 0
		}
		return len(out), nil
	}
}

// readOnce performs at most one terminal read, bounded by the caller's room.
// Bytes that arrived while a reset was in flight belong to the command that
// asked for the handoff, not to the manager, so they are discarded.
func (g *Guard) readOnce(limit int) error {
	if limit > readSize {
		limit = readSize
	}
	if limit <= 0 {
		return nil
	}
	gen := g.reset.Load()
	n, err := g.reader.Read(g.scratch[:limit])
	if g.reset.Load() != gen {
		return nil
	}
	if n > 0 {
		g.pending = append(g.pending, g.scratch[:n]...)
	}
	return err
}

// Write, Close, Fd and Name keep the wrapped input recognizable as a terminal
// file to Bubble Tea and its cancel reader.
func (g *Guard) Write(p []byte) (int, error) { return g.file.Write(p) }
func (g *Guard) Close() error                { return g.file.Close() }
func (g *Guard) Fd() uintptr                 { return g.file.Fd() }
func (g *Guard) Name() string                { return g.file.Name() }

var _ io.ReadWriteCloser = (*Guard)(nil)
