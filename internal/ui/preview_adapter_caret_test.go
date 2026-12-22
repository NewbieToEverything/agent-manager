package ui

import (
	"regexp"
	"testing"

	uifocus "github.com/YoanWai/agent-manager/internal/ui/focus"
	uicapture "github.com/YoanWai/agent-manager/internal/ui/preview/capture"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"
)

// stillFocusedModel is a focused session with a pane on screen and a caret
// in it.
func stillFocusedModel(t *testing.T) *Model {
	t.Helper()
	m := focusedModel(t)
	m.layout.width, m.layout.height = 160, 44
	m.workspace.preview = "› draft\n\n  gpt medium · ~/work\n"
	sess, _ := m.selected()
	updateFocusPane(m, sess.ID, func(*uifocus.PaneUpdate) {})
	setFocusCursor(m, paneCursor{x: 7, y: 0, ok: true, positionOK: true})
	return m
}

// ages are the labels that turn over with the clock, which two renders a
// moment apart may disagree on for reasons no message caused.
var ages = regexp.MustCompile(`\d+[smhd] ago`)

func withoutAges(frame string) string { return ages.ReplaceAllString(frame, "ago") }

// updateKeeping sends msg through Update and reports whether the frame on
// screen was kept. Kept or built, the frame left behind has to be the one a
// render would make now: a kept frame that a render changes is a stale screen.
func updateKeeping(t *testing.T, m *Model, msg tea.Msg) (kept bool) {
	t.Helper()
	m.prepareFrame()
	shown := m.layout.frame
	const untouched = "\x00the frame Update was handed"
	m.layout.frame = untouched
	m.Update(msg)
	kept = m.layout.frame == untouched
	if kept {
		m.layout.frame = shown
	}
	left := m.layout.frame
	m.prepareFrame()
	if withoutAges(m.layout.frame) != withoutAges(left) {
		t.Fatalf("%T left a frame a render would change (kept=%t):\n got %q\nwant %q", msg, kept, left, m.layout.frame)
	}
	return kept
}

// The caret the manager paints blinks; the terminal's own cursor needs no
// frame to do that. The manager paints it while something of its own has the
// keyboard over a focused pane, as resize mode does.
func TestCaretTickBuildsAFrameOnlyForAPaintedCaret(t *testing.T) {
	// A painted caret is a styled cell. Without colour, two frames that
	// differ only in it compare equal and a stale one would pass.
	previous := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(previous) })

	// Two ticks each time: the caret on, and off.
	m := stillFocusedModel(t)
	for range 2 {
		if !updateKeeping(t, m, uicapture.CaretMsg{}) {
			t.Fatal("a caret tick built a frame though the terminal's cursor marks the caret")
		}
	}
	updateKeeping(t, m, tea.KeyMsg{Type: tea.KeyCtrlCloseBracket})
	if !m.layout.split.ResizeMode {
		t.Fatal("test setup: resize mode did not arm")
	}
	for range 2 {
		if updateKeeping(t, m, uicapture.CaretMsg{}) {
			t.Fatal("a caret tick kept the frame though the manager paints the caret in resize mode")
		}
	}

	m = stillFocusedModel(t)
	m.focus.imeCursor = nil
	for range 2 {
		if updateKeeping(t, m, uicapture.CaretMsg{}) {
			t.Fatal("a caret tick kept the frame though the manager paints the caret")
		}
	}
}
