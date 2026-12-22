package ui

import (
	"github.com/YoanWai/agent-manager/internal/remote"
	uiconnections "github.com/YoanWai/agent-manager/internal/ui/connections"
	"path/filepath"
	"slices"
	"testing"

	"github.com/YoanWai/agent-manager/internal/store"
	uilink "github.com/YoanWai/agent-manager/internal/ui/connections/link"
	uirail "github.com/YoanWai/agent-manager/internal/ui/rail"
	tea "github.com/charmbracelet/bubbletea"
)

// connectionsModel stores and lists the named connections, none refreshed.
func connectionsModel(t *testing.T, fake *fakeSSH, names ...string) *Model {
	t.Helper()
	m := listedModel(t, fake)
	for _, name := range names {
		if err := m.services.store.AddConnection(store.Connection{Name: name, Destination: "me@" + name}); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := m.services.store.Connections()
	if err != nil {
		t.Fatal(err)
	}
	m.ssh = uilink.New(m.ssh.Client, stored)
	m.rebuildRows()
	return m
}

func listedConnections(m *Model) []string {
	var names []string
	for _, conn := range m.ssh.List() {
		names = append(names, conn.Name)
	}
	return names
}

func storedConnections(t *testing.T, m *Model) []string {
	t.Helper()
	stored, err := m.services.store.Connections()
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, conn := range stored {
		names = append(names, conn.Name)
	}
	return names
}

// pressList sends a list key and runs all it started.
func (m *Model) pressList(t *testing.T, key string) {
	t.Helper()
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(key)})
	m.runRemoteCmd(t, cmd)
}

// A connection's place is this machine's own, so no host hears of a move,
// and a refresh that was under way still lands.
func TestReorderingAConnectionStaysOnThisMachine(t *testing.T) {
	fake := &fakeSSH{}
	m := connectionsModel(t, fake, "box", "gpu", "lab")
	refresh := m.ssh.PollHost("box")
	m.rail.Focus(uirail.Selection{Kind: uirail.ConnectionRow, Host: "box"})
	m.pressList(t, "J")
	want := []string{"gpu", "box", "lab"}
	if got := storedConnections(t, m); !slices.Equal(got, want) {
		t.Fatalf("stored = %v, want %v", got, want)
	}
	if got := listedConnections(m); !slices.Equal(got, want) {
		t.Fatalf("listed = %v, want %v", got, want)
	}
	if calls := fake.taken(); len(calls) != 0 {
		t.Fatalf("calls = %q, want none", calls)
	}
	m.applyTestMsg(t, refresh())
	if !hostState(m, "box").OK {
		t.Error("the refresh started before the move was dropped")
	}
	if selected, _ := m.rail.Selected(); selected != boxRow {
		t.Errorf("selected = %+v", selected)
	}
}

// Another manager on this machine removed the connection meanwhile.
func TestReorderingPastARemovedConnectionReportsIt(t *testing.T) {
	m := connectionsModel(t, &fakeSSH{}, "box", "gpu")
	if err := m.services.store.DeleteConnection("gpu"); err != nil {
		t.Fatal(err)
	}
	m.rail.Focus(boxRow)
	m.pressList(t, "J")
	if m.errBar.text != `connection "gpu": connection does not exist` {
		t.Errorf("status = %q", m.errBar.text)
	}
	if got := listedConnections(m); !slices.Equal(got, []string{"box", "gpu"}) {
		t.Errorf("listed = %v", got)
	}
}

func railConnections(m *Model) []string {
	var names []string
	for _, row := range m.rail.Rows() {
		if row.Kind == uirail.ConnectionRow {
			names = append(names, row.Host)
		}
	}
	return names
}

func TestConnectionReorderAfterAnotherManager(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	m := buildModelWithStorePath(t, path)
	for _, name := range []string{"box", "gpu", "lab"} {
		if err := m.services.store.AddConnection(store.Connection{Name: name, Destination: "me@" + name}); err != nil {
			t.Fatal(err)
		}
	}
	stored, err := m.services.store.Connections()
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeSSH{snapshot: boxSnapshot()}
	m.ssh = uilink.New(testRemoteClient(t, remote.WithRunner(fake.run)), stored)
	m.rebuildRows()
	generation := m.ssh.Gen()
	var refreshes []tea.Cmd
	for _, name := range []string{"box", "gpu", "lab"} {
		setHost(m, name, uiconnections.Host{OK: true, Groups: []uiconnections.Group{{Path: name}}})
		refreshes = append(refreshes, m.ssh.PollHost(name))
	}
	other, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { other.Close() })
	if _, err := other.SwapConnectionOrder("box", "lab"); err != nil {
		t.Fatal(err)
	}
	m.rail.Focus(boxRow)
	m.pressList(t, "J")
	want := []string{"lab", "box", "gpu"}
	for label, got := range map[string][]string{
		"stored": storedConnections(t, m), "listed": listedConnections(m), "rail": railConnections(m),
	} {
		if !slices.Equal(got, want) {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
	if m.ssh.Gen() != generation {
		t.Fatal("an order change invalidated refresh generations")
	}
	for index, name := range []string{"box", "gpu", "lab"} {
		if state := hostState(m, name); !slices.Equal(state.Groups, []uiconnections.Group{{Path: name}}) {
			t.Fatalf("%s lost its last refresh: %+v", name, state)
		}
		message := refreshes[index]().(uilink.RefreshMsg)
		if !m.ssh.Refreshed(message.Host, message.Gen, message.State) {
			t.Fatalf("%s lost its in-flight refresh", name)
		}
	}
	m.pressList(t, "K")
	want = []string{"box", "lab", "gpu"}
	if got := storedConnections(t, m); !slices.Equal(got, want) || !slices.Equal(railConnections(m), want) {
		t.Fatalf("K stored = %v, rail = %v", got, railConnections(m))
	}
}

func TestConnectionReorderAdoptsConcurrentListChanges(t *testing.T) {
	for _, change := range []string{"add", "remove", "repoint"} {
		t.Run(change, func(t *testing.T) {
			m := connectionsModel(t, &fakeSSH{}, "box", "gpu", "lab")
			generation := m.ssh.Gen()
			refresh := m.ssh.PollHost("box")
			var err error
			want := []string{"gpu", "box", "lab"}
			switch change {
			case "add":
				err = m.services.store.AddConnection(store.Connection{Name: "new", Destination: "me@new"})
				want = append(want, "new")
			case "remove":
				err = m.services.store.DeleteConnection("lab")
				want = want[:2]
			case "repoint":
				err = m.services.store.UpdateConnection("lab", store.Connection{Name: "lab", Destination: "me@other"})
			}
			if err != nil {
				t.Fatal(err)
			}
			m.rail.Focus(boxRow)
			m.pressList(t, "J")
			if got := storedConnections(t, m); !slices.Equal(got, want) ||
				!slices.Equal(listedConnections(m), want) || !slices.Equal(railConnections(m), want) {
				t.Fatalf("stored = %v, listed = %v, rail = %v, want %v", got, listedConnections(m), railConnections(m), want)
			}
			stored, err := m.services.store.Connections()
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(m.ssh.Client.Connections(), m.ssh.List()) {
				t.Fatal("SSH client retained the old destinations")
			}
			for index, conn := range stored {
				if remote.Connection(conn) != m.ssh.List()[index] {
					t.Fatal("connection destination was not adopted")
				}
			}
			message := refresh().(uilink.RefreshMsg)
			if message.Gen != generation || !m.ssh.Refreshed(message.Host, message.Gen, message.State) {
				t.Fatal("unchanged box lost its refresh across a list change")
			}
		})
	}
}

// Escape pressed before a dragged connection's move is saved still puts
// the connection back once the move lands.
func TestEscBeforeAConnectionMoveSavesPutsItBack(t *testing.T) {
	m := connectionsModel(t, &fakeSSH{}, "box", "gpu", "lab")
	preparedView(m)
	y0, _ := m.bodyYRange()
	line := func(host string) int {
		for index, painted := range m.layout.displayedRail.Lines {
			if painted.HitOK && painted.Hit == (uirail.Selection{Kind: uirail.ConnectionRow, Host: host}) {
				return y0 + index
			}
		}
		t.Fatalf("test setup: %s is not painted", host)
		return 0
	}
	press := tea.MouseMsg{X: m.layout.displayedRail.Handles["c:box"], Y: line("box"), Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}
	m.handleMouse(press)
	if !m.rail.Reordering() {
		t.Fatal("a press on the handle should lift box")
	}
	move := press
	move.Y, move.Action = line("gpu"), tea.MouseActionMotion
	m.handleMouse(move)
	if !m.railMutationPending() {
		t.Fatal("test setup: the move saved before Escape")
	}
	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	m.drainEffects(t)
	want := []string{"box", "gpu", "lab"}
	if got := storedConnections(t, m); !slices.Equal(got, want) || !slices.Equal(railConnections(m), want) {
		t.Fatalf("stored = %v, rail = %v, want %v", got, railConnections(m), want)
	}
	if m.rail.Reordering() {
		t.Error("the cancelled lift stayed up")
	}
}

// dragBoxOnto lifts box by its handle, drags it onto gpu and lets that swap
// land, then drags it on to lab, leaving the second swap saving and the
// button still down. It returns the last motion.
func dragBoxOnto(t *testing.T, m *Model, land bool) tea.MouseMsg {
	t.Helper()
	preparedView(m)
	y0, _ := m.bodyYRange()
	line := func(host string) int {
		for index, painted := range m.layout.displayedRail.Lines {
			if painted.HitOK && painted.Hit == (uirail.Selection{Kind: uirail.ConnectionRow, Host: host}) {
				return y0 + index
			}
		}
		t.Fatalf("test setup: %s is not painted", host)
		return 0
	}
	press := tea.MouseMsg{X: m.layout.displayedRail.Handles["c:box"], Y: line("box"), Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}
	m.handleMouse(press)
	if !m.rail.Reordering() {
		t.Fatal("a press on the handle should lift box")
	}
	move := press
	move.Y, move.Action = line("gpu"), tea.MouseActionMotion
	m.handleMouse(move)
	if !m.railMutationPending() {
		t.Fatal("test setup: the first move saved at once")
	}
	if !land {
		return move
	}
	job := m.effects.Main.Active
	if job == nil {
		t.Fatal("test setup: the first move is not running")
	}
	m.applyTestMsg(t, job.Command())
	if m.railMutationPending() {
		t.Fatal("test setup: the first move did not land")
	}
	preparedView(m)
	move.Y = line("lab")
	m.handleMouse(move)
	if !m.railMutationPending() {
		t.Fatal("test setup: the second move saved before Escape")
	}
	return move
}

// Letting the button go after Escape cancelled a drag whose move is still
// saving keeps the cancel, so the connection goes back once the move lands.
func TestReleasingAfterEscDuringASavingConnectionMoveStillPutsItBack(t *testing.T) {
	m := connectionsModel(t, &fakeSSH{}, "box", "gpu", "lab")
	move := dragBoxOnto(t, m, true)
	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	release := move
	release.Action = tea.MouseActionRelease
	m.handleMouse(release)
	if !m.rail.Reordering() {
		t.Fatal("the release dropped the cancelled lift before its move landed")
	}
	m.drainEffects(t)
	want := []string{"box", "gpu", "lab"}
	if got := storedConnections(t, m); !slices.Equal(got, want) || !slices.Equal(railConnections(m), want) {
		t.Fatalf("stored = %v, rail = %v, want %v", got, railConnections(m), want)
	}
	if m.rail.Reordering() {
		t.Error("the cancelled lift stayed up")
	}
}

// Quitting after Escape cancelled a move that is still saving still waits
// for the undo, while refusing new work meanwhile.
func TestQuitAfterEscDuringASavingConnectionMoveWaitsForTheUndo(t *testing.T) {
	m := connectionsModel(t, &fakeSSH{}, "box", "gpu", "lab")
	dragBoxOnto(t, m, false)
	m.handleKey(tea.KeyMsg{Type: tea.KeyEsc})
	_, quit := m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !m.effects.Quitting {
		t.Fatal("ctrl+c did not start quitting")
	}
	if quit != nil && quits(quit()) {
		t.Fatal("quit before the saving move landed")
	}
	job := m.effects.Main.Active
	if job == nil {
		t.Fatal("test setup: no saving move is running")
	}
	updated, settled := m.Update(job.Command())
	*m = *updated.(*Model)
	if m.effects.Main.Active == nil && len(m.effects.Main.Pending) == 0 {
		t.Fatal("the deferred undo was not queued when the move landed")
	}
	if settled != nil && quits(settled()) {
		t.Fatal("quit before the deferred undo ran")
	}
	before := len(m.effects.Main.Pending)
	m.queueRail([]uirail.Mutation{{Kind: uirail.SwapConnection, Host: "gpu", TargetHost: "lab"}}, 0, false)
	if len(m.effects.Main.Pending) != before {
		t.Fatal("quit accepted a new rail change")
	}
	m.drainEffects(t)
	want := []string{"box", "gpu", "lab"}
	if got := storedConnections(t, m); !slices.Equal(got, want) || !slices.Equal(railConnections(m), want) {
		t.Fatalf("stored = %v, rail = %v, want %v", got, railConnections(m), want)
	}
	if m.rail.Reordering() {
		t.Error("the cancelled lift stayed up")
	}
	if _, ok := m.nextEffectCmd()().(tea.QuitMsg); !ok {
		t.Fatal("the drained quit did not finish")
	}
}
