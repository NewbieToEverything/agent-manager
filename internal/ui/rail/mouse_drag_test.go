package rail

import (
	"errors"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	"github.com/YoanWai/agent-manager/internal/ui/theme"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func dragRail(t *testing.T) (*Model, Frame) {
	t.Helper()
	model := New(nil)
	model.Reconcile(Snapshot{Sessions: []Session{{ID: "one", Name: "one"}, {ID: "two", Name: "two"}, {ID: "three", Name: "three"}}})
	model.Focus(Selection{Kind: SessionRow, SessionID: "one"})
	frame := model.Render(RenderContext{Width: 40, Height: 10, TerminalWidth: 80, TerminalHeight: 24, Theme: theme.Palettes[0]}, Frame{})
	return &model, frame
}

func lineOf(t *testing.T, frame Frame, key string) int {
	t.Helper()
	for index, line := range frame.Lines {
		if line.HitOK && line.Hit.key() == key {
			return index
		}
	}
	t.Fatalf("no line for %s", key)
	return -1
}

func mouseAt(x, y int, action tea.MouseAction, button tea.MouseButton) tea.MouseMsg {
	return tea.MouseMsg{X: x, Y: y, Action: action, Button: button}
}

func TestPressAndDragOnARowBodyLiftsItOnceThePointerLeavesTheRow(t *testing.T) {
	model, frame := dragRail(t)
	ctx := MouseContext{FullWidth: true, FullLayout: true}
	x := frame.Handles["s:one"] + 4
	one, three := lineOf(t, frame, "s:one"), lineOf(t, frame, "s:three")

	model.Mouse(mouseAt(x, one, tea.MouseActionPress, tea.MouseButtonLeft), frame, ctx)
	model.Mouse(mouseAt(x+3, one, tea.MouseActionMotion, tea.MouseButtonLeft), frame, ctx)
	if model.Reordering() {
		t.Fatal("a wobble inside the pressed row lifted it")
	}
	decision := model.Mouse(mouseAt(x, three, tea.MouseActionMotion, tea.MouseButtonLeft), frame, ctx)
	if !model.Reordering() || !model.ReorderInfo().Dragging {
		t.Fatal("dragging the row body onto another row did not lift it")
	}
	if len(decision.Mutations) != 2 || decision.Mutations[0].Kind != SwapSession || decision.Mutations[0].SessionID != "one" {
		t.Fatalf("drag planned %+v, want two swaps of one", decision.Mutations)
	}
	model.Mouse(mouseAt(x, three, tea.MouseActionRelease, tea.MouseButtonLeft), frame, ctx)
	if model.Reordering() {
		t.Fatal("letting go of a body drag left the row lifted")
	}
}

func TestGrabbingTheHandleWhileItsDropSavesStartsADragTheReplyLeavesAlone(t *testing.T) {
	for _, saveErr := range []error{errors.New("store is locked"), nil} {
		model := New(nil)
		model.Reconcile(Snapshot{Groups: []string{"alpha", "beta"}, Sessions: []Session{{ID: "mover", Name: "mover", Group: "alpha"}}})
		model.Focus(Selection{Kind: SessionRow, SessionID: "mover", Group: "alpha"})
		frame := model.Render(RenderContext{Width: 40, Height: 10, TerminalWidth: 80, TerminalHeight: 24, Theme: theme.Palettes[0]}, Frame{})
		ctx := MouseContext{FullWidth: true, FullLayout: true}
		x, mover, beta := frame.Handles["s:mover"], lineOf(t, frame, "s:mover"), lineOf(t, frame, "g:beta")

		model.Mouse(mouseAt(x, mover, tea.MouseActionPress, tea.MouseButtonLeft), frame, ctx)
		model.Mouse(mouseAt(x, beta, tea.MouseActionMotion, tea.MouseButtonLeft), frame, ctx)
		decision := model.Mouse(mouseAt(x, beta, tea.MouseActionRelease, tea.MouseButtonLeft), frame, ctx)
		if len(decision.Mutations) != 1 || decision.Mutations[0].Kind != PlaceSession {
			t.Fatalf("dropping mover on beta planned %+v, want one PlaceSession", decision.Mutations)
		}
		// mover's handle is grabbed again before the drop's reply lands.
		model.Mouse(mouseAt(x, mover, tea.MouseActionPress, tea.MouseButtonLeft), frame, ctx)
		model.ApplyMutation(decision.Mutations[0], saveErr)
		if !model.Reordering() || !model.ReorderInfo().Dragging {
			t.Fatalf("the drop's reply (err %v) ended the drag that grabbed mover again", saveErr)
		}
	}
}

func TestAForgottenPressNeverLiftsItsRow(t *testing.T) {
	model, frame := dragRail(t)
	ctx := MouseContext{FullWidth: true, FullLayout: true}
	x := frame.Handles["s:one"] + 4
	one, three := lineOf(t, frame, "s:one"), lineOf(t, frame, "s:three")

	model.Mouse(mouseAt(x, one, tea.MouseActionPress, tea.MouseButtonLeft), frame, ctx)
	// The release went to another surface, and the next press landed on
	// something the root handles itself.
	model.ForgetPress()
	model.Mouse(mouseAt(x, three, tea.MouseActionMotion, tea.MouseButtonLeft), frame, ctx)
	if model.Reordering() {
		t.Fatal("motion after a forgotten press lifted the old row")
	}
}

func TestABodyDragAfterTheWheelMovedTheCursorPreviewsThePressedRow(t *testing.T) {
	model, frame := dragRail(t)
	ctx := MouseContext{FullWidth: true, FullLayout: true}
	x := frame.Handles["s:one"] + 4
	one, three := lineOf(t, frame, "s:one"), lineOf(t, frame, "s:three")

	model.Mouse(mouseAt(x, one, tea.MouseActionPress, tea.MouseButtonLeft), frame, ctx)
	model.Mouse(mouseAt(x, one, tea.MouseActionPress, tea.MouseButtonWheelDown), frame, ctx)
	if id, _ := model.SelectedSession(); id == "one" {
		t.Fatal("the wheel did not move the cursor off the pressed row")
	}
	decision := model.Mouse(mouseAt(x, three, tea.MouseActionMotion, tea.MouseButtonLeft), frame, ctx)
	if !model.Reordering() {
		t.Fatal("the drag did not lift the pressed row")
	}
	if !decision.SelectionChanged || decision.SelectionEffect != SelectionEffectPreview || decision.Selection.SessionID != "one" {
		t.Fatalf("lifting after the wheel gave %+v, want a preview of one", decision)
	}
}

func TestClicksAndHoversOnARowBodyNeverLiftIt(t *testing.T) {
	model, frame := dragRail(t)
	ctx := MouseContext{FullWidth: true, FullLayout: true}
	x := frame.Handles["s:one"] + 4
	one, two := lineOf(t, frame, "s:one"), lineOf(t, frame, "s:two")

	model.Mouse(mouseAt(x, one, tea.MouseActionPress, tea.MouseButtonLeft), frame, ctx)
	model.Mouse(mouseAt(x, one, tea.MouseActionRelease, tea.MouseButtonLeft), frame, ctx)
	model.Mouse(mouseAt(x, two, tea.MouseActionMotion, tea.MouseButtonNone), frame, ctx)
	model.Mouse(mouseAt(x, two, tea.MouseActionMotion, tea.MouseButtonLeft), frame, ctx)
	if model.Reordering() {
		t.Fatal("motion after a finished click lifted the row")
	}

	root := lineOf(t, frame, Selection{Kind: GroupRow}.key())
	model.Mouse(mouseAt(x, root, tea.MouseActionPress, tea.MouseButtonLeft), frame, ctx)
	model.Mouse(mouseAt(x, two, tea.MouseActionMotion, tea.MouseButtonLeft), frame, ctx)
	if model.Reordering() {
		t.Fatal("the root row, which paints no handle, was lifted")
	}

	// Search opened while the button is still down: the filtered list never
	// reorders, as with the keys.
	model.Mouse(mouseAt(x, one, tea.MouseActionPress, tea.MouseButtonLeft), frame, ctx)
	model.searching = true
	model.Mouse(mouseAt(x, two, tea.MouseActionMotion, tea.MouseButtonLeft), frame, ctx)
	if model.Reordering() {
		t.Fatal("a body drag lifted the row while search was open")
	}
}

func TestADoubleClickOnADraggableRowWaitsForTheReleaseSoADragNeverTriggersIt(t *testing.T) {
	model, frame := dragRail(t)
	ctx := MouseContext{FullWidth: true, FullLayout: true}
	x := frame.Handles["s:one"] + 4
	one, three := lineOf(t, frame, "s:one"), lineOf(t, frame, "s:three")
	press := func(y int) Decision {
		return model.Mouse(mouseAt(x, y, tea.MouseActionPress, tea.MouseButtonLeft), frame, ctx)
	}
	release := func(y int) Decision {
		return model.Mouse(mouseAt(x, y, tea.MouseActionRelease, tea.MouseButtonLeft), frame, ctx)
	}

	press(one)
	release(one)
	if decision := press(one); decision.Intent.Kind == Focus {
		t.Fatal("the second press focused before the drag was ruled out")
	}
	model.Mouse(mouseAt(x, three, tea.MouseActionMotion, tea.MouseButtonLeft), frame, ctx)
	if decision := release(three); decision.Intent.Kind == Focus {
		t.Fatalf("a click then a drag focused the row: %+v", decision.Intent)
	}

	press(one)
	release(one)
	press(one)
	if decision := release(one); decision.Intent.Kind != Focus || decision.Intent.Target.SessionID != "one" {
		t.Fatalf("a double click released on its row gave %+v, want Focus one", decision.Intent)
	}
}

func TestLiftedAndDropRowsCarryAMarkInTheirInset(t *testing.T) {
	model := New(nil)
	model.Reconcile(Snapshot{Groups: []string{"alpha", "beta"}, Sessions: []Session{{ID: "mover", Name: "mover", Group: "alpha"}}})
	model.Focus(Selection{Kind: SessionRow, SessionID: "mover", Group: "alpha"})
	model.enterReorder("s:mover")
	drop, ok := model.resolveDrop(Selection{Kind: GroupRow, Group: "beta"})
	if !ok {
		t.Fatal("no drop into beta")
	}
	model.reorder.drop = &drop
	ctx := RenderContext{Width: 40, Height: 10, TerminalWidth: 80, TerminalHeight: 24, Theme: theme.Palettes[0]}
	frame := model.Render(ctx, Frame{})
	head := func(key string) string { return ansi.Strip(frame.Lines[lineOf(t, frame, key)].Text) }
	if lifted := head("s:mover"); !strings.HasPrefix(lifted, presentation.GlyphsFor(ctx.GlyphMode).SelectionGlyph) {
		t.Fatalf("lifted row = %q, want the selection mark first", lifted)
	}
	if target := head(Selection{Kind: GroupRow, Group: "beta"}.key()); !strings.HasPrefix(target, "+") {
		t.Fatalf("drop row = %q, want + first", target)
	}
	if other := head(Selection{Kind: GroupRow, Group: "alpha"}.key()); !strings.HasPrefix(other, " ") {
		t.Fatalf("an uninvolved row = %q, want a blank inset", other)
	}
}
