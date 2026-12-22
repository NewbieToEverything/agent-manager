package preview

import (
	"strings"
	"testing"
)

// A row found in the memo has to be the row Line would paint again.
func TestKeptLinesMatchAFreshPaint(t *testing.T) {
	rows := []string{
		"",
		"plain text",
		"\x1b[1mbold\x1b[0m then plain",
		"a\ttab and a bell\x07",
		"\x1b[2Kerased, \x1b[5;10rregioned, \x1bMreversed",
		"界 wide cells 界",
		"\x1b[48;2;1;2;3man open background",
		strings.Repeat("a row longer than the column ", 20),
	}
	for round := range 3 {
		for _, width := range []int{1, 20, 80, 254} {
			for _, row := range rows {
				if got, want := Line(row, width), paintLine(row, width); got != want {
					t.Fatalf("round %d width %d: Line(%q) = %q, want %q", round, width, row, got, want)
				}
			}
		}
	}
}
