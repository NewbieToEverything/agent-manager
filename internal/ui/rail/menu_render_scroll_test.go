package rail

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/ui/theme"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func TestAMenuTallerThanTheTerminalScrollsToItsLastEntry(t *testing.T) {
	model, _ := dragRail(t)
	ctx := RenderContext{Width: 40, Height: 10, TerminalWidth: 80, TerminalHeight: 10, Theme: theme.Palettes[0]}
	mouse := MouseContext{FullWidth: true, FullLayout: true}
	model.openMenu(Selection{Kind: SessionRow, SessionID: "two"}, 4, 2, false)
	last := len(model.menu.items) - 1
	if last < ctx.TerminalHeight {
		t.Fatalf("menu has %d items, the test needs more than fit in %d rows", last+1, ctx.TerminalHeight)
	}
	frame := model.Render(ctx, Frame{})
	if frame.MenuRect.Height != ctx.TerminalHeight || frame.MenuFirst != 0 {
		t.Fatalf("menu rect %+v first %d, want it clipped to the terminal", frame.MenuRect, frame.MenuFirst)
	}
	if top, bottom := ansi.Strip(frame.Menu[0]), ansi.Strip(frame.Menu[len(frame.Menu)-1]); strings.Contains(top, "more") || !strings.Contains(bottom, "↓ more") {
		t.Fatalf("unscrolled menu edges %q / %q, want only the bottom marked", top, bottom)
	}
	for range last {
		model.Mouse(tea.MouseMsg{X: frame.MenuRect.Left + 2, Y: 3, Action: tea.MouseActionPress, Button: tea.MouseButtonWheelDown}, frame, mouse)
		frame = model.Render(ctx, frame)
	}
	if top, end := ansi.Strip(frame.Menu[0]), ansi.Strip(frame.Menu[len(frame.Menu)-1]); !strings.Contains(top, "↑ more") || strings.Contains(end, "more") {
		t.Fatalf("scrolled menu edges %q / %q, want only the top marked", top, end)
	}
	bottom := frame.MenuRect.Top + frame.MenuRect.Height - 2
	if index, ok := model.menuItemAt(frame.MenuRect.Left+2, bottom, frame); !ok || index != last {
		t.Fatalf("bottom row maps to item %d (%v), want the last item %d", index, ok, last)
	}
	// Hovering an entry already in view keeps the window still.
	model.Mouse(tea.MouseMsg{X: frame.MenuRect.Left + 2, Y: frame.MenuRect.Top + 1, Action: tea.MouseActionMotion}, frame, mouse)
	if next := model.Render(ctx, frame); next.MenuFirst != frame.MenuFirst {
		t.Fatalf("hover moved the window from %d to %d", frame.MenuFirst, next.MenuFirst)
	}
	model.Mouse(tea.MouseMsg{X: frame.MenuRect.Left + 2, Y: bottom, Action: tea.MouseActionPress, Button: tea.MouseButtonLeft}, frame, mouse)
	decision := model.Mouse(tea.MouseMsg{X: frame.MenuRect.Left + 2, Y: bottom, Action: tea.MouseActionRelease, Button: tea.MouseButtonLeft}, frame, mouse)
	if decision.Intent.Kind != Delete {
		t.Fatalf("clicking the scrolled-in last entry gave %+v, want Delete", decision.Intent)
	}
}
