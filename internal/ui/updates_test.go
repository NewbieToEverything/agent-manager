package ui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/keybind"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	uicapture "github.com/YoanWai/agent-manager/internal/ui/preview/capture"
	uirail "github.com/YoanWai/agent-manager/internal/ui/rail"
	uisettings "github.com/YoanWai/agent-manager/internal/ui/settings"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// handleMsg routes each message family to the file that owns it. A case
// body written here instead grows the router back into a monolith.
const maxHandleMsgLines = 60

func TestHandleMsgLineCap(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "updates.go", nil, 0)
	if err != nil {
		t.Fatalf("parse updates.go: %v", err)
	}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "handleMsg" {
			continue
		}
		lines := fset.Position(fn.Body.Rbrace).Line - fset.Position(fn.Body.Lbrace).Line - 1
		if lines > maxHandleMsgLines {
			t.Fatalf("handleMsg body has %d lines, cap is %d: route the message to its owner's file", lines, maxHandleMsgLines)
		}
		return
	}
	t.Fatal("handleMsg not found in updates.go")
}

func TestSecondQuitBindingAbandonsDrain(t *testing.T) {
	for _, name := range []string{"q", "f12"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ownServer(t)
			m := buildModel(t)
			key, err := keybind.Parse(name)
			testenv.Must(t, err)
			m.services.listKeys = m.services.listKeys.With(keybind.Quit, keybind.Keys(key))
			msg := tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}
			if name == "f12" {
				msg = tea.KeyMsg{Type: tea.KeyF12}
			}
			m.queueRail([]uirail.Mutation{{Kind: uirail.SaveCollapsed, Collapsed: []string{"a"}}}, 0, false)
			m.Update(msg)
			if !m.effects.Quitting || m.effects.Main.Active == nil {
				t.Fatal("first quit did not begin draining")
			}
			if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("n")}); cmd != nil {
				t.Fatal("ordinary input was accepted during drain")
			}
			_, cmd := m.Update(msg)
			if cmd == nil {
				t.Fatal("second quit was discarded")
			}
			if _, ok := cmd().(tea.QuitMsg); !ok {
				t.Fatal("second quit did not exit")
			}
			if len(m.AbandonedEffects()) != 1 {
				t.Fatalf("abandoned = %v", m.AbandonedEffects())
			}
		})
	}
}

// A capture tick that captures nothing leaves the drawn frame standing, and
// the next message renders again.
func TestCaptureTickThatCapturesNothingKeepsTheFrame(t *testing.T) {
	rows := []treeRow{{sess: store.Session{ID: "a", Status: status.Working}}}
	m := &Model{layout: layoutState{width: 120, height: 40}, rail: railModelFromRows(rows, 0), base: baseReview}
	m.workspace.sessions = []store.Session{rows[0].sess}
	m.layout.frame = "drawn"
	m.Update(uicapture.TickMsg{})
	if m.layout.frame != "drawn" {
		t.Fatal("a tick that captured nothing rendered a new frame")
	}
	m.Update(struct{}{})
	if m.layout.frame == "drawn" {
		t.Fatal("the message after a kept frame did not render")
	}
}

// What a quit waits for is on screen with the key press. The next message
// that paints can be a poll away.
func TestCtrlCPaintsWhatTheQuitWaitsFor(t *testing.T) {
	m := settingsModel(t)
	m.walkToSetting(t, uisettings.FieldLayout)
	pressSettings(m, key("enter"))
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if frame := ansi.Strip(m.View()); !strings.Contains(frame, "finishing settings save before quitting") {
		t.Fatalf("the quit waits and the frame does not say so:\n%s", frame)
	}
}
