// Package presentation holds the pure text helpers every UI package shares:
// the row marks in both symbol modes, width-aware padding, truncation and
// centering, and the control glyphs. It imports nothing from the module.
package presentation

import (
	"fmt"
	"strings"
	"sync"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// PadRight pads or clips a possibly-styled string to an exact display width.
func PadRight(s string, width int) string {
	w := ansi.StringWidth(s)
	if w > width {
		s = ansi.Truncate(s, width, "…")
		w = ansi.StringWidth(s)
	}
	if w < width {
		s += strings.Repeat(" ", width-w)
	}
	if strings.ContainsRune(s, 0x1b) {
		s += "\x1b[0m"
	}
	return s
}

// WrapStatus breaks a painted status line into rows of at most width cells.
// It breaks only at spaces unless a word is wider than a row, so a command
// the status names keeps its flags whole, and every row keeps the status's
// color. Past limit rows it is cut, and it always gets one.
func WrapStatus(status string, width, limit int) []string {
	var rows []string
	for _, word := range strings.Fields(status) {
		if last := len(rows) - 1; last >= 0 && ansi.StringWidth(rows[last]+" "+word) <= width {
			rows[last] += " " + word
		} else {
			rows = append(rows, strings.Split(ansi.Hardwrap(word, width, false), "\n")...)
		}
	}
	if limit = max(limit, 1); len(rows) > limit {
		rows = append(rows[:limit-1], ansi.Truncate(strings.Join(rows[limit-1:], " "), width, "…"))
	}
	return strings.Split(lipgloss.NewStyle().Width(width).Render(strings.Join(rows, "\n")), "\n")
}

// ColorSequence is the raw SGR that sets hex as the background or the
// foreground under the live color profile, so a 256-color terminal gets an
// indexed sequence. It is empty when the profile has no colors.
func ColorSequence(hex string, background bool) string {
	// Read once: the answer is kept under the profile it was worked out for.
	profile := lipgloss.ColorProfile()
	key := colorSequenceKey{profile: int(profile), hex: hex, background: background}
	colorSequences.RLock()
	sequence, resolved := colorSequences.byColor[key]
	colorSequences.RUnlock()
	if resolved {
		return sequence
	}
	if sequence = profile.Color(hex).Sequence(background); sequence != "" {
		sequence = "\x1b[" + sequence + "m"
	}
	colorSequences.Lock()
	if len(colorSequences.byColor) >= colorSequenceCap {
		clear(colorSequences.byColor)
	}
	colorSequences.byColor[key] = sequence
	colorSequences.Unlock()
	return sequence
}

// colorSequences keeps what ColorSequence worked out. Every painted row asks
// for its fill, and on an indexed profile each answer is a search of the
// 256-color cube. The profile is part of the key because it can change
// while the manager runs.
var colorSequences = struct {
	sync.RWMutex
	byColor map[colorSequenceKey]string
}{byColor: map[colorSequenceKey]string{}}

type colorSequenceKey struct {
	profile    int
	hex        string
	background bool
}

const colorSequenceCap = 1024

// Fill paints bg under every cell of a styled line. Each segment's own
// reset would end the fill partway across, so every reset sets it again.
func Fill(s, bg string) string {
	fill := ColorSequence(bg, true)
	if fill == "" {
		return s
	}
	return fill + strings.ReplaceAll(s, "\x1b[0m", "\x1b[0m"+fill) + "\x1b[0m"
}

// Divider renders a labeled section rule with styles supplied by its caller.
func Divider(label string, width int, section, rule lipgloss.Style, marker string) string {
	head := section.Render(marker+label) + " "
	dashes := width - ansi.StringWidth(label) - 2
	if dashes < 0 {
		dashes = 0
	}
	return head + rule.Render(strings.Repeat("─", dashes))
}

// Window returns a bounded slice and marks content hidden above or below it.
func Window(lines []string, rows, offset int, overflow lipgloss.Style, mode GlyphMode) []string {
	if rows < 1 {
		rows = 1
	}
	if rows >= len(lines) {
		return lines
	}
	maxOffset := max(0, len(lines)-rows)
	offset = min(max(offset, 0), maxOffset)
	window := append([]string(nil), lines[offset:min(offset+rows, len(lines))]...)
	above := offset > 0
	below := offset+rows < len(lines)
	if len(window) == 1 && above && below {
		window[0] = overflow.Render(NavigationFor(mode).UpDownGlyph + " more…")
		return window
	}
	if above {
		window[0] = overflow.Render(NavigationFor(mode).UpGlyph + " more above…")
	}
	if below {
		window[len(window)-1] = overflow.Render(NavigationFor(mode).DownGlyph + " more below…")
	}
	return window
}

// Follow is the first row of a window visible rows tall over count rows
// that keeps cursor on screen. It holds at first while the cursor stays
// inside and scrolls just far enough when it leaves, so the row under the
// pointer holds still between two clicks.
func Follow(first, cursor, count, visible int) int {
	if visible >= count {
		return 0
	}
	switch {
	case cursor < first:
		first = cursor
	case cursor >= first+visible:
		first = cursor - visible + 1
	}
	return min(max(first, 0), count-visible)
}

// TruncateTail keeps the end of the string, best for paths and URLs.
func TruncateTail(s string, max int) string {
	runes := []rune(s)
	if max <= 0 {
		return ""
	}
	if len(runes) <= max {
		return s
	}
	if max == 1 {
		return "…"
	}
	return "…" + string(runes[len(runes)-max+1:])
}

// CenterLine centers text inside width, clipping it when it is wider.
func CenterLine(text string, width int) string {
	if width <= 0 {
		return text
	}
	visible := ansi.StringWidth(text)
	if visible >= width {
		return ansi.Truncate(text, width, "…")
	}
	return strings.Repeat(" ", (width-visible)/2) + text
}

// TruncatePath keeps the end of a path and cuts at a separator when one is near.
func TruncatePath(path string, limit int) string {
	runes := []rune(path)
	if limit <= 0 {
		return ""
	}
	if len(runes) <= limit {
		return path
	}
	if limit == 1 {
		return "…"
	}
	tail := string(runes[len(runes)-limit+1:])
	if i := strings.IndexByte(tail, '/'); i >= 0 && i < len(tail)-1 {
		return "…" + tail[i:]
	}
	return "…" + tail
}

// PadToHeight appends blank rows until the text is height rows tall.
func PadToHeight(s string, height int) string {
	missing := height - lipgloss.Height(s)
	if missing > 0 {
		s += strings.Repeat("\n", missing)
	}
	return s
}

// OverflowLabel names the hidden rows without resembling a foldable group in Compatible.
func OverflowLabel(mode GlyphMode, count int, above bool) string {
	direction, glyph := "below", "↓"
	if above {
		direction, glyph = "above", "↑"
	}
	if mode.Effective() == GlyphModeBasic {
		return fmt.Sprintf("%d more %s", count, direction)
	}
	return fmt.Sprintf("%s %d more", NavigationLabel(mode, glyph), count)
}
