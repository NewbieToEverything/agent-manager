package rail

import (
	"slices"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/keybind"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

func copyMenuModel(sessions []Session, hosts []Host) Model {
	model := New(nil)
	model.Reconcile(Snapshot{Sessions: sessions, Hosts: hosts})
	return model
}

func copyKeys(m Model) []string {
	var keys []string
	for _, item := range m.menu.items {
		keys = append(keys, item.key)
	}
	return keys
}

func TestCopyMenuKeysCopyEachValue(t *testing.T) {
	full := Session{ID: "a1b2c3d4", Name: "api", Tool: "claude", Cwd: "/src/api", Branch: "am/api", AgentSessionID: "conv-1", Status: "idle"}
	target := Selection{Kind: SessionRow, SessionID: full.ID}
	ctx := KeyContext{ListKeys: keybind.DefaultList()}
	for key, want := range map[string]Intent{
		"y": {Kind: CopyReply, Target: target},
		"n": {Kind: CopyValue, Target: target, Copy: Copy{What: "name", Value: "api", Session: "api"}},
		"i": {Kind: CopyValue, Target: target, Copy: Copy{What: "session id", Value: "a1b2c3d4", Session: "api"}},
		"d": {Kind: CopyValue, Target: target, Copy: Copy{What: "directory", Value: "/src/api", Session: "api"}},
		"b": {Kind: CopyValue, Target: target, Copy: Copy{What: "branch", Value: "am/api", Session: "api"}},
		"c": {Kind: CopyValue, Target: target, Copy: Copy{What: "conversation id", Value: "conv-1", Session: "api"}},
	} {
		model := copyMenuModel([]Session{full}, nil)
		model.Focus(target)
		model.Key(runes("y"), Frame{}, ctx)
		if !model.MenuOpen() || !slices.Equal(copyKeys(model), []string{"y", "n", "i", "d", "b", "c"}) {
			t.Fatalf("y opened %v (open=%v)", copyKeys(model), model.MenuOpen())
		}
		decision := model.Key(runes(key), Frame{}, ctx)
		if decision.Intent != want || model.MenuOpen() {
			t.Errorf("y%s = %+v (open=%v), want %+v", key, decision.Intent, model.MenuOpen(), want)
		}
	}
	model := copyMenuModel([]Session{full}, nil)
	model.Focus(target)
	model.Key(runes("y"), Frame{}, ctx)
	if model.Key(tea.KeyMsg{Type: tea.KeyEsc}, Frame{}, ctx); model.MenuOpen() {
		t.Error("esc left the copy menu open")
	}
}

func TestCopyMenuHidesWhatTheRowLacks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		row   Selection
		local []Session
		hosts []Host
		want  []string
	}{
		{"bare agent", Selection{Kind: SessionRow, SessionID: "a"}, []Session{{ID: "a", Name: "a", Cwd: "/a"}}, nil, []string{"y", "n", "i", "d"}},
		{"dead agent", Selection{Kind: SessionRow, SessionID: "a"}, []Session{{ID: "a", Name: "a", Cwd: "/a", Status: "dead"}}, nil, []string{"n", "i", "d"}},
		{"terminal", Selection{Kind: SessionRow, SessionID: "t"}, []Session{{ID: "t", Name: "t", Cwd: "/t", IsShell: true, Branch: "am/t"}}, nil, []string{"n", "i", "d", "b"}},
		{"agent elsewhere", Selection{Kind: SessionRow, SessionID: "a"}, []Session{{ID: "a", Name: "a", Cwd: "/a", Elsewhere: true}}, nil, []string{"n", "i", "d"}},
		{"remote agent", Selection{Kind: SessionRow, SessionID: "r", Host: "box"}, nil,
			[]Host{{Name: "box", State: HostOnline, Sessions: []Session{{ID: "r", Name: "r", Cwd: "/r", AgentSessionID: "conv"}}}}, []string{"n", "i", "d", "c"}},
	} {
		model := copyMenuModel(tc.local, tc.hosts)
		model.Focus(tc.row)
		model.Key(runes("y"), Frame{}, KeyContext{ListKeys: keybind.DefaultList()})
		if got := copyKeys(model); !slices.Equal(got, tc.want) {
			t.Errorf("%s: copy menu keys = %v, want %v", tc.name, got, tc.want)
		}
	}
	model := copyMenuModel([]Session{{ID: "a", Name: "a", Group: "work"}}, nil)
	model.Focus(Selection{Kind: GroupRow, Group: "work"})
	if model.Key(runes("y"), Frame{}, KeyContext{ListKeys: keybind.DefaultList()}); model.MenuOpen() {
		t.Error("y opened a copy menu on a group row")
	}
}

func TestRowMenuCopyEntryOpensTheCopyMenuForClicks(t *testing.T) {
	session := Session{ID: "a", Name: "api", Cwd: "/src/api"}
	target := Selection{Kind: SessionRow, SessionID: "a"}
	model := copyMenuModel([]Session{session}, nil)
	ctx := hostsContext(40, 12)
	model.openMenu(target, 10, 3, false)
	entry := slices.IndexFunc(model.menu.items, func(item menuItem) bool { return item.action == CopyMenu })
	if entry < 0 {
		t.Fatalf("row menu = %v, want a Copy… entry", model.menu.items)
	}
	if menu := ansi.Strip(strings.Join(model.Render(ctx, Frame{}).Menu, "\n")); !strings.Contains(menu, "Copy…") || !strings.Contains(menu, " y ") {
		t.Errorf("row menu does not name Copy… on y:\n%s", menu)
	}
	if model.runMenuItem(entry); model.menu.title != "Copy" || model.menu.anchorX != 10 || model.menu.anchorY != 3 {
		t.Fatalf("Copy… opened %+v, want the copy menu at the row menu's place", model.menu)
	}
	frame := model.Render(ctx, Frame{})
	if menu := ansi.Strip(strings.Join(frame.Menu, "\n")); !strings.Contains(menu, "Directory") || !strings.Contains(menu, " d ") {
		t.Errorf("copy menu does not name d for Directory:\n%s", menu)
	}
	directory := slices.IndexFunc(model.menu.items, func(item menuItem) bool { return item.key == "d" })
	x, y := frame.MenuRect.Left+2, frame.MenuRect.Top+1+directory
	model.Mouse(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionPress}, frame, MouseContext{})
	decision := model.Mouse(tea.MouseMsg{X: x, Y: y, Button: tea.MouseButtonLeft, Action: tea.MouseActionRelease}, frame, MouseContext{})
	if want := (Intent{Kind: CopyValue, Target: target, Copy: Copy{What: "directory", Value: "/src/api", Session: "api"}}); decision.Intent != want {
		t.Errorf("click on Directory = %+v, want %+v", decision.Intent, want)
	}
}

func TestCopyMenuFromAKeySitsBesideItsRow(t *testing.T) {
	model := copyMenuModel([]Session{{ID: "a", Name: "a"}, {ID: "b", Name: "b"}}, nil)
	model.Focus(Selection{Kind: SessionRow, SessionID: "b"})
	model.Key(runes("y"), Frame{}, KeyContext{ListKeys: keybind.DefaultList()})
	ctx := hostsContext(30, 12)
	ctx.BodyOriginY = 2
	frame := model.Render(ctx, Frame{})
	line := slices.IndexFunc(frame.Lines, func(line Line) bool { return line.HitOK && line.Hit.SessionID == "b" })
	if line < 0 || frame.MenuRect.Top != ctx.BodyOriginY+line || frame.MenuRect.Left != ctx.Width-menuButtonWidth+1 {
		t.Errorf("menu at %+v, want beside row b on line %d", frame.MenuRect, line)
	}
}

// A remote id is written host::id, so MCP read_session and the CLI reach
// the row on its connection instead of looking on this machine.
func TestCopyMenuWritesARemoteIDWithItsHost(t *testing.T) {
	hosts := []Host{{Name: "box", State: HostOnline, Sessions: []Session{
		{ID: "abc123", Name: "far"}, {ID: "t1", Name: "shell", IsShell: true},
	}}}
	ctx := KeyContext{ListKeys: keybind.DefaultList()}
	for id, want := range map[string]string{"abc123": "box::abc123", "t1": "box::t1"} {
		model := copyMenuModel(nil, hosts)
		model.Focus(Selection{Kind: SessionRow, SessionID: id, Host: "box"})
		model.Key(runes("y"), Frame{}, ctx)
		if got := model.Key(runes("i"), Frame{}, ctx).Intent.Copy.Value; got != want {
			t.Errorf("yi on remote %s = %q, want %q", id, got, want)
		}
	}
}
