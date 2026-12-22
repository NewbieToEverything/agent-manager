package tmux

import (
	"context"
	"strconv"
	"strings"
)

// What a server does with the text of a capture-pane -p that a control
// client asked for.
const (
	printedCaptureUnknown int32 = iota
	printedCaptureFreed
	printedCaptureKept
)

// PrintedCaptureLeaks reports whether this client's server keeps the text
// of every capture-pane -p a control client asks for. tmux 3.2 through 3.5a
// do: cmd-capture-pane.c frees it only on the path other clients take, so a
// capture taken on every frame of a watched pane grows the server until it
// exits, and the server outlives the manager. A caller that captures over
// and over reads the pane with a forked client on those servers.
//
// Capturing into a paste buffer would spare the process and keep the server
// flat as well, but tmux tells every control client about every change to a
// paste buffer, and the same versions crash when a control client is told
// anything while it attaches (tmux/tmux#4980).
//
// The server is asked for its version once, and the driver that opened this
// client remembers the answer for the clients it opens later. A server that
// does not answer, or answers with something that is not a version, is
// taken to free the text.
func (c *Control) PrintedCaptureLeaks(ctx context.Context) bool {
	switch c.printedCapture.Load() {
	case printedCaptureKept:
		return true
	case printedCaptureFreed:
		return false
	}
	version, err := c.commandContext(ctx, `display-message -p "#{version}"`, 1)
	if err != nil {
		return false
	}
	if capturePrintLeaks(version) {
		c.printedCapture.Store(printedCaptureKept)
		return true
	}
	c.printedCapture.Store(printedCaptureFreed)
	return false
}

// PrintedCaptureKnownToLeak reports what an earlier control client of this
// driver learned, without asking: true only once a server has said it is one
// that keeps its printed captures.
func (d *Driver) PrintedCaptureKnownToLeak() bool {
	return d.printedCapture.Load() == printedCaptureKept
}

// capturePrintLeaks reports whether a server of this version leaks what
// capture-pane -p prints to a control client: tmux 3.2, which gave control
// clients a print path of their own, up to the fix in 3.6.
func capturePrintLeaks(version string) bool {
	// psmux answers #{version} with its own release number, and none of
	// its releases share tmux's code.
	if Binary != "tmux" {
		return false
	}
	major, minor, ok := parseVersion(version)
	if !ok {
		return false
	}
	return major == 3 && minor >= 2 && minor <= 5
}

// parseVersion reads the major and minor of a #{version} such as "3.5a" or
// "next-3.6".
func parseVersion(version string) (major, minor int, ok bool) {
	version = strings.TrimPrefix(strings.TrimSpace(version), "next-")
	head, rest, found := strings.Cut(version, ".")
	if !found {
		return 0, 0, false
	}
	digits := 0
	for digits < len(rest) && rest[digits] >= '0' && rest[digits] <= '9' {
		digits++
	}
	major, errMajor := strconv.Atoi(head)
	minor, errMinor := strconv.Atoi(rest[:digits])
	if errMajor != nil || errMinor != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// exited reports whether the client has already gone, so that nothing
// written to it now could reach the server.
func (c *Control) exited() bool {
	select {
	case <-c.done:
		return true
	default:
		return false
	}
}
