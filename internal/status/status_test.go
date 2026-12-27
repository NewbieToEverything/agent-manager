package status

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/config"
)

func testEngine(t *testing.T) *Engine {
	t.Helper()
	cfg := config.Config{
		CLIs: map[string]config.CLI{
			"claude": {
				Command:       "claude",
				DefaultStatus: "idle",
				Rules: []config.Rule{
					{State: "working", Pattern: "esc to interrupt"},
					{State: "waiting", Pattern: `(?m)^ ❯ 1\.`},
					{State: "errored", Pattern: "(?i)^error:"},
				},
			},
		},
	}
	engine, err := NewEngine(cfg)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	return engine
}

func TestMatch(t *testing.T) {
	engine := testEngine(t)
	cases := []struct {
		name string
		tool string
		pane string
		want string
	}{
		{"working spinner", "claude", "thinking... (esc to interrupt)", Working},
		{"persisted working-first rules still prefer waiting", "claude",
			"✶ Cooking… (2m 14s · esc to interrupt)\nDo you want to proceed?\n ❯ 1. Yes\n   2. No, and tell Claude what to do differently", Waiting},
		{"errored", "claude", "Error: something broke", Errored},
		{"idle fallback", "claude", "> ", Idle},
		{"first rule wins", "claude", "Error: x\nesc to interrupt", Working},
		{"unknown tool", "ghost", "anything", Idle},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got, _ := engine.Match(tc.tool, tc.pane); got != tc.want {
				t.Fatalf("Match(%q)=%q want %q", tc.pane, got, tc.want)
			}
		})
	}
}

func TestMatchWaitingOnlyOverridesWorkingFirstMatch(t *testing.T) {
	cfg := config.Config{CLIs: map[string]config.CLI{
		"custom": {Rules: []config.Rule{
			{State: "errored", Pattern: "error signal"},
			{State: "working", Pattern: "working signal"},
			{State: "waiting", Pattern: "waiting signal"},
		}},
	}}
	engine, err := NewEngine(cfg)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}

	if got, _ := engine.Match("custom", "error signal\nworking signal\nwaiting signal"); got != Errored {
		t.Fatalf("Match() = %q want %q", got, Errored)
	}

	cfg.CLIs["custom"] = config.CLI{Rules: []config.Rule{
		{State: "working", Pattern: "working signal"},
		{State: "errored", Pattern: "error signal"},
		{State: "waiting", Pattern: "waiting signal"},
	}}
	engine, err = NewEngine(cfg)
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	if got, _ := engine.Match("custom", "working signal\nerror signal\nwaiting signal"); got != Waiting {
		t.Fatalf("Match() = %q want %q", got, Waiting)
	}
}

func TestNewEngineBadPattern(t *testing.T) {
	cfg := config.Config{
		CLIs: map[string]config.CLI{
			"bad": {Rules: []config.Rule{{State: "working", Pattern: "("}}},
		},
	}
	if _, err := NewEngine(cfg); err == nil {
		t.Fatal("expected error for invalid regex")
	}

	cfg = config.Config{
		CLIs: map[string]config.CLI{
			"bad": {LimitLine: "("},
		},
	}
	if _, err := NewEngine(cfg); err == nil {
		t.Fatal("expected error for invalid limit_line regex")
	}
}

func TestNewEngineRejectsDialogQuestionWithoutAGroup(t *testing.T) {
	cfg := config.Config{
		CLIs: map[string]config.CLI{
			"bad": {DialogQuestion: `Do you want to .*\?`},
		},
	}
	_, err := NewEngine(cfg)
	if err == nil {
		t.Fatal("expected error for dialog_question without a capture group")
	}
	if !strings.Contains(err.Error(), "CLI bad") || !strings.Contains(err.Error(), "group") {
		t.Fatalf("error = %q, want the CLI and the missing group named", err)
	}
}
