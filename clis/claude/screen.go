package claude

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// blankedMarker is a row opening on one styled cell captured as a space,
// the shape a blinking marker's off frame takes under capture-pane -e.
var blankedMarker = regexp.MustCompile(`^((?:\x1b\[[0-9;:]*m)+) (\x1b\[39m )`)

// The bullet of a step still running blinks, and its off frame is a blank
// cell. screen writes the bullet back, so the step reads the same in both
// frames.
func screen(pane string) string {
	lines := strings.Split(pane, "\n")
	for i, line := range lines {
		lines[i] = blankedMarker.ReplaceAllString(line, "${1}⏺${2}")
	}
	return ansi.Strip(strings.Join(lines, "\n"))
}
