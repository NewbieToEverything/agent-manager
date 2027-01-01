package status

import (
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/config"
)

// TypingHold is what the poller reads before typing a queued message in,
// so each branch is pinned here where the rules live: no readable input
// region holds, a working or dialog rule holds, and a resting prompt takes
// the text.
func TestTypingHold(t *testing.T) {
	cfg := config.Config{
		CLIs: map[string]config.CLI{
			"claude": {
				Command:        "claude",
				DefaultStatus:  "idle",
				ActivityCutoff: `(?m)^> `,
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
	cases := []struct {
		name string
		pane string
		want string
	}{
		{"no input line drawn yet", "starting up...", Working},
		{"mid-turn spinner", "thinking... (esc to interrupt)\n> ", Working},
		{"dialog replaced input line", "Do you want to proceed?\n ❯ 1. Yes\n   2. No", Waiting},
		{"dialog on screen", "Do you want to proceed?\n ❯ 1. Yes\n   2. No\n> ", Waiting},
		{"resting prompt takes the text", "all done here\n> ", ""},
		{"errored is not a hold", "Error: something broke\n> ", ""},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			if got := engine.TypingHold("claude", testCase.pane); got != testCase.want {
				t.Fatalf("TypingHold(%q) = %q, want %q", testCase.pane, got, testCase.want)
			}
		})
	}
}

func TestTurnQuestion(t *testing.T) {
	question := `(?m)^\? [^\n]+\n[ \t]*\n  • [^\n]+(?:\n  • [^\n]+)+`
	newEngine := func(pattern string) *Engine {
		t.Helper()
		engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
			"agent": {
				ActivityCutoff: `(?m)^› Ask`,
				TurnEnd:        `(?m)^▸ Worked for [^\n]+$`,
				TurnQuestion:   pattern,
				MessageStart:   `^• `,
				ChromeLine:     `^\s*─*\s*$|^▸ Worked for .*$`,
				UserEcho:       `^› `,
			},
		}})
		if err != nil {
			t.Fatalf("NewEngine: %v", err)
		}
		return engine
	}
	asyncPane := "› request an async question\n▸ Worked for 1s • 1:00 PM\n\n? Choose a color?\n\n  • Blue\n  • Green\n\n• Asked the question\n\n────────────\n› Ask\n────────────"
	asyncLines := []string{"› request an async question", "▸ Worked for 1s • 1:00 PM", "", "? Choose a color?", "", "  • Blue", "  • Green", "", "• Asked the question"}
	if !newEngine(question).tools["agent"].turnEndHeadsReply(asyncLines, 1) {
		t.Fatal("turnEndHeadsReply did not recognize the configured question block after the turn header")
	}
	for _, tc := range []struct {
		name    string
		pattern string
		pane    string
		want    string
	}{
		{"configured question block waits", question, asyncPane, Waiting},
		{"configured pattern miss keeps finished", question, "› request\n▸ Worked for 1s • 1:00 PM\n\n• Is `?` punctuation useful?\n• Done.\n\n────────────\n› Ask\n────────────", Finished},
		{"old question before latest prompt does not wait", question, "› first request\n? Choose?\n\n  • Blue\n  • Green\n• Asked\n› answer\n▸ Worked for 1s • 1:00 PM\n\n• Received the answer.\n\n────\n› Ask\n────", Finished},
		{"old question block before newer completed turn does not wait", question, "› first request\n▸ Worked for 1s • 1:00 PM\n\n? Choose a color?\n\n  • Blue\n  • Green\n• Asked the question\n› Blue\n▸ Worked for 2s • 1:01 PM\n\n• The color is blue.\n\n────\n› Ask\n────", Finished},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := newEngine(tc.pattern)
			if got, ok := engine.Match("agent", tc.pane); !ok || got != tc.want {
				t.Fatalf("Match = %q, %v; want %q, true", got, ok, tc.want)
			}
		})
	}

	engine := newEngine("")
	lines := []string{"› request an async question", "▸ Worked for 1s • 1:00 PM", "", "? Choose a color?", "", "  • Blue", "  • Green", "• Asked the question"}
	if engine.tools["agent"].turnEndHeadsReply(lines, 1) {
		t.Fatal("turnEndHeadsReply treated an unconfigured question block as a reply head")
	}
}

func TestTurnEndHeadsReplyKeepsActiveWorkingSignal(t *testing.T) {
	engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
		"agent": {
			TurnEnd:      `(?m)^▸ Worked for [^\n]+$`,
			TurnQuestion: `(?m)^\? [^\n]+\n[ \t]*\n  • [^\n]+(?:\n  • [^\n]+)+`,
			MessageStart: `^• `,
			ChromeLine:   `^▸ Worked for .*$`,
			Rules:        []config.Rule{{State: Working, Pattern: `(?m)^Working \(\d+s • esc to interrupt\)$`}},
		},
	}})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	lines := []string{
		"▸ Worked for 1s • 1:00 PM",
		"? Choose a color?",
		"",
		"  • Blue",
		"  • Green",
		"Working (3s • esc to interrupt)",
	}
	if engine.tools["agent"].turnEndHeadsReply(lines, 0) {
		t.Fatal("turnEndHeadsReply treated a question block as the reply head across an active working row")
	}
}

func TestTurnEndHeadsReplyIgnoresQuestionAfterReplyHead(t *testing.T) {
	engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
		"agent": {
			TurnEnd:      `(?m)^▸ Worked for [^\n]+$`,
			TurnQuestion: `(?m)^\? [^\n]+\n[ \t]*\n  • [^\n]+(?:\n  • [^\n]+)+`,
			MessageStart: `^• `,
			ChromeLine:   `^▸ Worked for .*$`,
		},
	}})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	lines := []string{
		"▸ Worked for 1s • 1:00 PM",
		"Completed response without a message marker.",
		"",
		"? Choose a color?",
		"",
		"  • Blue",
		"  • Green",
	}
	if engine.tools["agent"].turnEndHeadsReply(lines, 0) {
		t.Fatal("turnEndHeadsReply treated a later question block as the reply head")
	}
}

func TestMatchRuleWithRowUsesMatchRulesPriority(t *testing.T) {
	engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
		"agent": {Rules: []config.Rule{
			{State: Working, Pattern: `working`},
			{State: Waiting, Pattern: `waiting`},
		}},
	}})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	tr := engine.tools["agent"]

	for _, tc := range []struct {
		name string
		rows []string
		want string
		row  int
	}{
		{"later waiting rule wins", []string{"working", "waiting"}, Waiting, 1},
		{"working rule remains winner alone", []string{"working", "quiet"}, Working, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state, ok, row := tr.matchRuleWithRow(tc.rows)
			if !ok || state != tc.want || row != tc.row {
				t.Fatalf("matchRuleWithRow = %q, %v, %d; want %q, true, %d", state, ok, row, tc.want, tc.row)
			}
			if matchState, matched := tr.matchRules(strings.Join(tc.rows, "\n")); !matched || matchState != state {
				t.Fatalf("matchRules = %q, %v; matchRuleWithRow = %q, %v", matchState, matched, state, ok)
			}
		})
	}
}

func TestTurnEndedStateTurnQuestion(t *testing.T) {
	question := `(?m)^\? [^\n]+\n[ \t]*\n  • [^\n]+(?:\n  • [^\n]+)+`
	newEngine := func(pattern string) *Engine {
		t.Helper()
		engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
			"agent": {
				ActivityCutoff: `(?m)^› Ask`,
				TurnEnd:        `(?m)^▸ Worked for [^\n]+$`,
				TurnQuestion:   pattern,
				ChromeLine:     `^\s*─*\s*$|^▸ Worked for .*$`,
				UserEcho:       `^› `,
			},
		}})
		if err != nil {
			t.Fatalf("NewEngine: %v", err)
		}
		return engine
	}
	for _, tc := range []struct {
		name    string
		pattern string
		region  string
		want    string
	}{
		{"configured block waits without turn end", question, "› request_user_input_async\n\n? Choose a color?\n\n  • Blue\n  • Green\n\n• Async question started\n", Waiting},
		{"configured block waits below trailing separator", question, "› request_user_input_async\n▸ Worked for 4s • 8:31 PM\n\n? Choose a color?\n\n  • Blue\n  • Green\n\n• Async question started\n\n────────────\n", Waiting},
		{"unconfigured block keeps prior finished behavior", "", "› request_user_input_async\n\n? Choose a color?\n\n  • Blue\n  • Green\n\n• Async question started\n", Finished},
		{"older block after answer does not wait", question, "› request_user_input_async\n? Choose a color?\n\n  • Blue\n  • Green\n• Asked\n› Blue\n▸ Worked for 1s • 1:00 PM\n• Thanks, you prefer blue.\n", Finished},
		{"older block after skip does not wait", question, "› request_user_input_async\n? Choose a color?\n\n  • Blue\n  • Green\n• Asked\n› Skip this question and reply done.\n▸ Worked for 1s • 1:00 PM\n• Skipped\n", Finished},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := newEngine(tc.pattern).TurnEndedState("agent", tc.region); got != tc.want {
				t.Fatalf("TurnEndedState = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTurnEndedStateTurnQuestionWithoutTurnEnd(t *testing.T) {
	engine, err := NewEngine(config.Config{CLIs: map[string]config.CLI{
		"agent": {
			TurnQuestion: `(?m)^\? [^\n]+\n[ \t]*\n  • [^\n]+(?:\n  • [^\n]+)+`,
		},
	}})
	if err != nil {
		t.Fatalf("NewEngine: %v", err)
	}
	region := "? Choose a color?\n\n  • Blue\n  • Green\n\nQuestion started"
	if got := engine.TurnEndedState("agent", region); got != Waiting {
		t.Fatalf("TurnEndedState = %q, want %q", got, Waiting)
	}
}
