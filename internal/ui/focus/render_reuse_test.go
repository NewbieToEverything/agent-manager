package focus

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// A row found in the memo has to be the row the helpers would produce
// again, cold and warm, at every width a pane is fitted to.
func TestKeptPaneRowsMatchAFreshFit(t *testing.T) {
	rows := []string{
		"",
		"plain text",
		"\x1b[1mbold\x1b[0m then plain",
		"a\ttab and a bell\x07",
		"\x1b[2Kerased, \x1b[5;10rregioned, \x1bMreversed",
		"界 wide cells 界",
		capturedCursorMarker + "a row carrying the cursor marker",
		"\x1b[38;5;39mindexed\x1b[0m \x1b[48;2;1;2;3mfilled",
		strings.Repeat("a row longer than the pane ", 20),
	}
	for round := range 3 {
		for _, width := range []int{1, 20, 80, 254} {
			for _, row := range rows {
				if got, want := fitPaneLine(row, width), fitPaneLineFresh(row, width); got != want {
					t.Fatalf("round %d width %d: fitPaneLine(%q) = %q, want %q", round, width, row, got, want)
				}
				safe := safePaneLineFresh(row)
				if got := safePaneLine(row); got != safe {
					t.Fatalf("round %d: safePaneLine(%q) = %q, want %q", round, row, got, safe)
				}
				if got, want := plainPaneLine(safe), ansi.Strip(safe); got != want {
					t.Fatalf("round %d: plainPaneLine(%q) = %q, want %q", round, safe, got, want)
				}
			}
		}
	}
}
