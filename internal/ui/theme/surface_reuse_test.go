package theme

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

var memoLines = []string{
	"",
	"plain text",
	"\x1b[1mbold\x1b[0m then plain",
	"界 wide cells 界",
	"1️⃣ a keycap row",
	"\x1b[38;5;39mindexed\x1b[0m \x1b[48;2;1;2;3mfilled\x1b[0m tail",
	strings.Repeat("a row longer than any width here ", 12),
}

// A line found in the memo has to be the line painting would produce again:
// the same calls made cold and warm, over widths, fills and profiles.
func TestKeptLinesMatchAFreshPaint(t *testing.T) {
	previous := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
	for round := range 3 {
		for _, profile := range []termenv.Profile{termenv.TrueColor, termenv.ANSI256, termenv.ANSI, termenv.Ascii} {
			lipgloss.SetColorProfile(profile)
			for _, width := range []int{0, 1, 10, 80} {
				for _, line := range memoLines {
					for _, bg := range []string{"", "#101010", "#c0ffee"} {
						want := plain(line, width)
						if bg != "" {
							want = paintedBefore(line, width, bg)
						}
						if got := Paint(line, width, bg); got != want {
							t.Fatalf("round %d %s width %d bg %q: Paint(%q) = %q, want %q", round, profile.Name(), width, bg, line, got, want)
						}
					}
					if got, want := Plain(line, width), plain(line, width); got != want {
						t.Fatalf("round %d width %d: Plain(%q) = %q, want %q", round, width, line, got, want)
					}
				}
				for _, colors := range [][2]string{{"#101010", "#eeeeee"}, {"#fdf6e3", "#073642"}} {
					got := FillBackdrop(strings.Join(memoLines, "\n"), width, colors[0], colors[1])
					if want := freshBackdrop(memoLines, width, colors[0], colors[1]); got != want {
						t.Fatalf("round %d %s width %d: FillBackdrop = %q, want %q", round, profile.Name(), width, got, want)
					}
				}
			}
		}
	}
}

func freshBackdrop(lines []string, width int, backgroundHex, foregroundHex string) string {
	fill, ink := BgSeq(backgroundHex), FgSeq(foregroundHex)
	parser := ansi.GetParser()
	defer ansi.PutParser(parser)
	filled := make([]string, len(lines))
	for i, line := range lines {
		filled[i] = fillBackdropLine(line, width, fill, ink, parser)
	}
	return strings.Join(filled, "\n")
}

// Frames are prepared on more than one goroutine in the suite and wherever
// two Models live in one process.
func TestPaintIsSafeFromSeveralGoroutines(t *testing.T) {
	var painters sync.WaitGroup
	for painter := range 8 {
		painters.Add(1)
		go func() {
			defer painters.Done()
			for i := range 400 {
				line := fmt.Sprintf("row %d of painter %d", i%50, painter%2)
				if got, want := Paint(line, 40, "#202020"), paintedBefore(line, 40, "#202020"); got != want {
					t.Errorf("Paint(%q) = %q, want %q", line, got, want)
					return
				}
				FillBackdrop(line+"\n"+line, 40, "#101010", "#eeeeee")
			}
		}()
	}
	painters.Wait()
}

// paintedBefore is Paint as it was before lines were kept: padded to the
// width, then filled by presentation.Fill, which reads the profile itself.
func paintedBefore(s string, width int, bg string) string {
	w := ansi.StringWidth(s)
	if w > width {
		s = ansi.Truncate(s, width, "…")
		w = ansi.StringWidth(s)
	}
	if w < width {
		s += strings.Repeat(" ", width-w)
	}
	return presentation.Fill(s, bg)
}
