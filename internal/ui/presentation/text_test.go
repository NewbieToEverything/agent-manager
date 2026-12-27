package presentation

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/muesli/termenv"
)

func TestPadRightUsesDisplayWidthAndKeepsStyledRowsClosed(t *testing.T) {
	styled := "\x1b[1m界\x1b[0m"
	got := PadRight(styled, 4)
	if width := ansi.StringWidth(got); width != 4 {
		t.Fatalf("display width = %d, want 4: %q", width, got)
	}
	if !strings.HasSuffix(got, "\x1b[0m") {
		t.Fatalf("styled padded row did not close its SGR state: %q", got)
	}
	if got := ansi.Strip(PadRight("abcdef", 4)); got != "abc…" {
		t.Fatalf("truncated row = %q, want %q", got, "abc…")
	}
}

// A general word wrap also breaks after a hyphen, which at some widths leaves
// a flag's "-" and its "e" on different rows.
func TestWrapStatusKeepsFlagsWholeAndPaintsEveryRow(t *testing.T) {
	profile := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(profile) })
	tone := lipgloss.NewStyle().Foreground(lipgloss.Color("#ff5555"))
	open, _, _ := strings.Cut(tone.Render("x"), "x")
	status := "✕ update failed: close agent-manager, then run winget upgrade --id YoanWai.AgentManager -e. For a machine-wide install, run it in an elevated PowerShell."
	for width := 24; width <= 180; width++ {
		var shown []string
		for _, row := range WrapStatus(tone.Render(status), width, math.MaxInt) {
			if ansi.StringWidth(row) > width || !strings.HasPrefix(row, open) {
				t.Fatalf("width %d: row is too wide or lost its color: %q", width, row)
			}
			shown = append(shown, strings.TrimSpace(ansi.Strip(row)))
		}
		if got := strings.Join(shown, " "); got != status {
			t.Fatalf("width %d: status reads %q", width, got)
		}
	}
	if got := strings.Join(WrapStatus(strings.Repeat("x", 50), 20, math.MaxInt), ""); strings.TrimSpace(got) != strings.Repeat("x", 50) {
		t.Fatalf("a word wider than the row was cut: %q", got)
	}
}

func TestWrapStatusCutsPastItsLimit(t *testing.T) {
	for _, status := range []string{strings.Repeat("cannot read the store ", 6), strings.Repeat("x", 130)} {
		whole := WrapStatus(status, 30, math.MaxInt)
		for limit := -1; limit <= len(whole)+1; limit++ {
			rows := WrapStatus(status, 30, limit)
			if want := min(max(limit, 1), len(whole)); len(rows) != want {
				t.Fatalf("limit %d: %d rows, want %d:\n%s", limit, len(rows), want, strings.Join(rows, "\n"))
			}
			last := strings.TrimSpace(rows[len(rows)-1])
			if cut := len(rows) < len(whole); strings.HasSuffix(last, "…") != cut || ansi.StringWidth(last) > 30 {
				t.Fatalf("limit %d: last row is %q, cut is %v", limit, last, cut)
			}
		}
	}
}

func TestDividerUsesCallerStylesAndExactWidth(t *testing.T) {
	section := lipgloss.NewStyle().Bold(true)
	rule := lipgloss.NewStyle().Underline(true)
	got := Divider("list", 20, section, rule, ChromeFor(DefaultGlyphMode).SectionGlyph)
	if width := ansi.StringWidth(got); width != 20 {
		t.Fatalf("divider width = %d, want 20: %q", width, got)
	}
	if plain := ansi.Strip(got); !strings.HasPrefix(plain, "▍list ") {
		t.Fatalf("divider = %q", plain)
	}
}

func TestWindowClampsAndMarksHiddenContent(t *testing.T) {
	lines := []string{"zero", "one", "two", "three", "four"}
	style := lipgloss.NewStyle().Bold(true)

	top := Window(lines, 3, -10, style, DefaultGlyphMode)
	if got := ansi.Strip(strings.Join(top, "\n")); got != "zero\none\n↓ more below…" {
		t.Fatalf("top window:\n%s", got)
	}

	bottom := Window(lines, 3, 99, style, DefaultGlyphMode)
	if got := ansi.Strip(strings.Join(bottom, "\n")); got != "↑ more above…\nthree\nfour" {
		t.Fatalf("bottom window:\n%s", got)
	}

	middle := Window(lines, 1, 2, style, DefaultGlyphMode)
	if got := ansi.Strip(strings.Join(middle, "\n")); got != "↕ more…" {
		t.Fatalf("one-row window = %q", got)
	}
}

func TestTruncateTailRuneSafe(t *testing.T) {
	hebrew := "/home/dev/פרויקטים/agent-manager"
	tail := TruncateTail(hebrew, 10)
	if !strings.HasPrefix(tail, "…") || len([]rune(tail)) != 10 {
		t.Fatalf("TruncateTail broken: %q (%d runes)", tail, len([]rune(tail)))
	}
	if TruncateTail("short", 10) != "short" {
		t.Fatal("short strings should pass through")
	}
	if got := TruncateTail("abcdef", 1); got != "…" {
		t.Fatalf("max 1 = %q, want ellipsis", got)
	}
	if got := TruncateTail("abcdef", 0); got != "" {
		t.Fatalf("max 0 = %q, want empty", got)
	}
}

func TestTruncatePathCutsAtSeparator(t *testing.T) {
	path := "internal/api/handlers/sessions.go"
	got := TruncatePath(path, 16)
	if !strings.HasPrefix(got, "…/") || !strings.HasSuffix(got, "sessions.go") {
		t.Fatalf("TruncatePath = %q, want a slash-cut tail ending in sessions.go", got)
	}
	if strings.Contains(got, "ternal") {
		t.Fatalf("cut mid-segment: %q", got)
	}
	if TruncatePath("short.go", 20) != "short.go" {
		t.Fatal("short paths should pass through")
	}
	if got := TruncatePath(path, 1); got != "…" {
		t.Fatalf("limit 1 = %q, want ellipsis", got)
	}
	if got := TruncatePath(path, 0); got != "" {
		t.Fatalf("limit 0 = %q, want empty", got)
	}
}

func TestFollowHoldsTheWindowWhileTheCursorIsInside(t *testing.T) {
	for _, tc := range []struct {
		first, cursor, count, visible, want int
	}{
		{0, 3, 10, 10, 0},
		{2, 4, 20, 5, 2},
		{2, 6, 20, 5, 2},
		{2, 7, 20, 5, 3},
		{2, 1, 20, 5, 1},
		{2, 19, 20, 5, 15},
		{18, 0, 20, 5, 0},
		{19, 17, 20, 5, 15},
	} {
		if got := Follow(tc.first, tc.cursor, tc.count, tc.visible); got != tc.want {
			t.Errorf("Follow(%d, %d, %d, %d) = %d, want %d", tc.first, tc.cursor, tc.count, tc.visible, got, tc.want)
		}
	}
}

func TestFillSetsTheBackgroundAgainAfterEveryReset(t *testing.T) {
	previous := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
	line := "\x1b[1mname\x1b[0m meta \x1b[2mdim\x1b[0m"

	lipgloss.SetColorProfile(termenv.TrueColor)
	fill := "\x1b[48;2;35;40;48m"
	want := fill + "\x1b[1mname\x1b[0m" + fill + " meta \x1b[2mdim\x1b[0m" + fill + "\x1b[0m"
	if got := Fill(line, "#232830"); got != want {
		t.Fatalf("filled line = %q, want %q", got, want)
	}

	lipgloss.SetColorProfile(termenv.Ascii)
	if got := Fill(line, "#232830"); got != line {
		t.Fatalf("a profile with no colors changed the line to %q", got)
	}
}

func TestWindowDirectionsKeepBoundsAndInput(t *testing.T) {
	input := []string{"literal ↑↓←→", "one", "two", "three", "four"}
	for _, mode := range []GlyphMode{GlyphModeBasic, GlyphModeAdvanced, ""} {
		for _, tc := range []struct {
			rows, offset int
			want         string
		}{
			{3, -10, "literal ↑↓←→\none\n%s more below…"},
			{3, 99, "%s more above…\nthree\nfour"}, {1, 2, "%s more…"},
		} {
			g := NavigationFor(mode)
			mark := g.DownGlyph
			if tc.offset == 99 {
				mark = g.UpGlyph
			}
			if tc.rows == 1 {
				mark = g.UpDownGlyph
			}
			got := ansi.Strip(strings.Join(Window(input, tc.rows, tc.offset, lipgloss.NewStyle(), mode), "\n"))
			if want := fmt.Sprintf(tc.want, mark); got != want {
				t.Fatalf("%s: %q != %q", mode, got, want)
			}
		}
	}
	if input[0] != "literal ↑↓←→" || input[2] != "two" {
		t.Fatal("window mutated input")
	}
	for _, tc := range []struct {
		above           bool
		basic, advanced string
	}{{true, "3 more above", "↑ 3 more"}, {false, "3 more below", "↓ 3 more"}} {
		if got := OverflowLabel(GlyphModeBasic, 3, tc.above); got != tc.basic {
			t.Fatal(got)
		}
		if got := OverflowLabel(GlyphModeAdvanced, 3, tc.above); got != tc.advanced {
			t.Fatal(got)
		}
	}
}

// The sequence is kept per profile: a profile change mid-run must answer
// with that profile's sequence, never the one worked out before.
func TestColorSequenceFollowsTheProfile(t *testing.T) {
	previous := lipgloss.ColorProfile()
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })
	for range 2 {
		for _, profile := range []termenv.Profile{termenv.TrueColor, termenv.ANSI256, termenv.ANSI, termenv.Ascii} {
			lipgloss.SetColorProfile(profile)
			for _, hex := range []string{"#0f1115", "#c6ccd6", "#ffffff", "#7aa2f7"} {
				for _, background := range []bool{false, true} {
					want := ""
					if sequence := profile.Color(hex).Sequence(background); sequence != "" {
						want = "\x1b[" + sequence + "m"
					}
					if got := ColorSequence(hex, background); got != want {
						t.Fatalf("%s %s background=%t: got %q, want %q", profile.Name(), hex, background, got, want)
					}
				}
			}
		}
	}
}
