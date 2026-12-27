package rail

import (
	"errors"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/ui/theme"
	tea "github.com/charmbracelet/bubbletea"
)

func TestAFailedDropPutsTheLiftedRowDown(t *testing.T) {
	model := New(nil)
	model.Reconcile(Snapshot{Groups: []string{"alpha", "beta"}, Sessions: []Session{{ID: "mover", Name: "mover", Group: "alpha"}}})
	model.Focus(Selection{Kind: SessionRow, SessionID: "mover", Group: "alpha"})
	model.enterReorder("s:mover")
	drop, ok := model.resolveDrop(Selection{Kind: GroupRow, Group: "beta"})
	if !ok {
		t.Fatal("no drop into beta")
	}
	request, ok := model.dropMutation(drop)
	if !ok {
		t.Fatal("no mutation for the drop into beta")
	}
	decision := model.ApplyMutation(request, errors.New("store is locked"))
	if decision.Error == "" || model.Reordering() {
		t.Fatalf("a failed drop gave error %q, lifted = %v; want the error and the row put down", decision.Error, model.Reordering())
	}
}

func TestAFailedDropLeavesALaterLiftAlone(t *testing.T) {
	for _, later := range []string{"s:other", "s:mover"} {
		model := New(nil)
		model.Reconcile(Snapshot{Groups: []string{"alpha", "beta"}, Sessions: []Session{{ID: "mover", Name: "mover", Group: "alpha"}, {ID: "other", Name: "other", Group: "alpha"}}})
		model.Focus(Selection{Kind: SessionRow, SessionID: "mover", Group: "alpha"})
		model.enterReorder("s:mover")
		drop, ok := model.resolveDrop(Selection{Kind: GroupRow, Group: "beta"})
		if !ok {
			t.Fatal("no drop into beta")
		}
		request, ok := model.dropMutation(drop)
		if !ok {
			t.Fatal("no mutation for the drop into beta")
		}
		// A row, the same one or another, is lifted while the drop is still saving.
		model.finishReorder()
		model.enterReorder(later)
		model.ApplyMutation(request, errors.New("store is locked"))
		if !model.Reordering() {
			t.Fatalf("the failed drop of mover put down the later lift of %s", later)
		}
		model.ApplyMutation(request, nil)
		if !model.Reordering() {
			t.Fatalf("the saved drop of mover put down the later lift of %s", later)
		}
	}
}

func TestAFailedPutBackKeepsTheRowLiftedForAnotherEsc(t *testing.T) {
	model := New(nil)
	model.Reconcile(Snapshot{Sessions: []Session{{ID: "one", Name: "one"}, {ID: "two", Name: "two"}}})
	model.Focus(Selection{Kind: SessionRow, SessionID: "one"})
	model.enterReorder("s:one")
	model.reorder.offset = -1
	requests := model.planUndo()
	if len(requests) == 0 || requests[len(requests)-1].FinishLift != model.reorder.lift {
		t.Fatalf("esc planned %+v, want a put-back that ends the lift of one", requests)
	}
	model.ApplyMutation(requests[len(requests)-1], errors.New("store is locked"))
	if !model.Reordering() {
		t.Fatal("a failed put-back ended the lift, so esc cannot try again")
	}
}

func TestResolveDropKindsStayInsideRailPolicy(t *testing.T) {
	model := New(nil)
	model.Reconcile(Snapshot{Groups: []string{"alpha", "beta"}, Sessions: []Session{
		{ID: "mover", Name: "mover", Group: "alpha"},
		{ID: "agent", Name: "agent", Group: "beta"},
		{ID: "shell", Name: "shell", Group: "alpha", IsShell: true},
	}})

	model.Focus(Selection{Kind: SessionRow, SessionID: "mover", Group: "alpha"})
	model.enterReorder("s:mover")
	if drop, ok := model.resolveDrop(Selection{Kind: GroupRow, Group: "beta"}); !ok || drop.kind != dropInto {
		t.Fatalf("session onto group = %+v, %v; want dropInto", drop, ok)
	}

	model.finishReorder()
	model.Focus(Selection{Kind: SessionRow, SessionID: "shell", Group: "alpha"})
	model.enterReorder("s:shell")
	if drop, ok := model.resolveDrop(Selection{Kind: SessionRow, SessionID: "agent", Group: "beta"}); !ok || drop.kind != dropUnder {
		t.Fatalf("shell onto agent = %+v, %v; want dropUnder", drop, ok)
	}
}

func TestFilteredRailRefusesCrossLevelDrop(t *testing.T) {
	model := New(nil)
	model.Reconcile(Snapshot{Groups: []string{"alpha", "beta"}, Sessions: []Session{
		{ID: "mover", Name: "mover", Group: "alpha"}, {ID: "stay", Name: "stay", Group: "beta"},
	}})
	model.SetSearch("e", false)
	model.Focus(Selection{Kind: SessionRow, SessionID: "mover", Group: "alpha"})
	model.enterReorder("s:mover")
	if drop, ok := model.resolveDrop(Selection{Kind: GroupRow, Group: "beta"}); ok {
		t.Fatalf("filtered cross-level drop = %+v", drop)
	}
}

func TestStaleAutoscrollTickCannotSteerANewerLift(t *testing.T) {
	model := New(nil)
	model.Reconcile(Snapshot{Sessions: []Session{{ID: "one", Name: "one"}, {ID: "two", Name: "two"}}})
	model.Focus(Selection{Kind: SessionRow, SessionID: "one"})
	model.enterReorder("s:one")
	stale := model.reorder.lift
	model.finishReorder()
	model.enterReorder("s:one")
	model.reorder.autoscroll = autoscrollState{edge: 1, running: true}

	decision := model.ApplyAutoScroll(AutoScrollTick{Lift: stale}, Frame{}, MouseContext{})
	if !decision.Consumed || !model.reorder.autoscroll.running || model.reorder.autoscroll.anchored {
		t.Fatalf("stale tick changed scroll = %+v decision = %+v", model.reorder.autoscroll, decision)
	}
	// The newer lift already runs its own tick; a second would scroll it
	// twice as fast.
	if decision.AutoScroll != nil {
		t.Fatalf("stale tick scheduled another tick: %+v", decision.AutoScroll)
	}
}

func TestDragEdgeSchedulesTypedAutoscroll(t *testing.T) {
	model := New(nil)
	for index := 0; index < 20; index++ {
		model.snapshot.Sessions = append(model.snapshot.Sessions, Session{ID: string(rune('a' + index)), Name: "row", CreatedAt: time.Now()})
	}
	model.rebuildRows()
	model.Focus(model.rows[1].selection())
	model.enterReorder(model.rows[1].key())
	frame := model.Render(RenderContext{Width: 30, Height: 5, TerminalWidth: 80, TerminalHeight: 24, Theme: theme.Palettes[0]}, Frame{})
	last := len(frame.Lines) - 1
	decision := model.Mouse(tea.MouseMsg{X: 2, Y: last, Action: tea.MouseActionMotion, Button: tea.MouseButtonLeft}, frame, MouseContext{FullWidth: true})
	if decision.AutoScroll == nil || decision.AutoScroll.Lift != model.reorder.lift {
		t.Fatalf("autoscroll request = %+v", decision.AutoScroll)
	}
}
