package copilot

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

// The transcript's scrollbar, in the pane's last column.
var scrollbar = regexp.MustCompile(`[ \t]+┃$`)

func screen(pane string) string {
	return withoutScrollbar(ansi.Strip(pane))
}

// withoutScrollbar strips the scrollbar from the rows that reach the pane's
// right edge, the widest rows, so it never joins a reply: a shorter row
// ending in the same glyph is text.
func withoutScrollbar(plain string) string {
	lines := strings.Split(plain, "\n")
	width := 0
	for _, line := range lines {
		width = max(width, ansi.StringWidth(line))
	}
	for i, line := range lines {
		if ansi.StringWidth(line) == width {
			lines[i] = scrollbar.ReplaceAllString(line, "")
		}
	}
	return strings.Join(lines, "\n")
}
