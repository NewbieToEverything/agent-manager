package status

import (
	"strings"
	"testing"
)

// Codex 0.179.0 frames its composer between two horizontal rules above the
// status footer. The upper rule sits in the activity region and must not be
// mistaken for a turn-end marker while the turn is still running.
func codex0179Pane(body string) string {
	rule := strings.Repeat("─", 80)
	return body + "\n" +
		rule + "\n" +
		"› Ask Codex to do anything\n" +
		rule + "\n" +
		"  GPT-6-Luna low · /workspace/demo\n" +
		"  codex-demo-4f2a9c · ready\n" +
		"  ← for agents · ? for shortcuts                      ⚠ 2 warnings · f2 to view"
}

func TestCodex0179ActiveTurnAboveComposerRuleIsWorking(t *testing.T) {
	engine := defaultEngine(t)
	cases := map[string]string{
		"working row": "› run the checks and report\n\n" +
			"• Running the full suite\n" +
			"  └ ok\n\n" +
			"◦ Working (12s • esc to interrupt)",
		"working row with background terminal": "› run the dev server\n\n" +
			"• Checking the page\n\n" +
			"◦ Working (17s • esc to interrupt) · 1 background terminal running · /ps to view",
		"filled bullet": "› run the checks and report\n\n" +
			"• Working (16s • esc to interrupt) · 1 background terminal running · /ps to view",
		"blank row above composer rule": "› run the checks and report\n\n" +
			"• Running the full suite\n\n" +
			"◦ Working (12s • esc to interrupt)\n",
		"after completed turn": "› first question\n\n" +
			"▸ Worked for 12s • 13:55\n\n" +
			"• First answer.\n\n" +
			"› second question\n\n" +
			"• Running the next checks\n\n" +
			"◦ Working (3s • esc to interrupt)",
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			pane := codex0179Pane(body)
			if got, ok := engine.Match("codex", pane); !ok || got != Working {
				t.Fatalf("Match = %q, %v; want %q, true", got, ok, Working)
			}
			if hold := engine.TypingHold("codex", pane); hold != Working {
				t.Fatalf("TypingHold = %q; want %q", hold, Working)
			}
		})
	}
	t.Run("blank row between top rule and composer", func(t *testing.T) {
		rule := strings.Repeat("─", 80)
		pane := "› run the checks and report\n\n" +
			"◦ Working (12s • esc to interrupt)\n\n" +
			rule + "\n\n" +
			"› Ask Codex to do anything\n" +
			rule + "\n" +
			"  GPT-6-Luna low · /workspace/demo\n" +
			"  codex-demo-4f2a9c · ready"
		if got, ok := engine.Match("codex", pane); !ok || got != Working {
			t.Fatalf("Match = %q, %v; want %q, true", got, ok, Working)
		}
		if hold := engine.TypingHold("codex", pane); hold != Working {
			t.Fatalf("TypingHold = %q; want %q", hold, Working)
		}
	})
}

func TestCodex0179ActiveTurnWithMultiLineDraftIsWorking(t *testing.T) {
	engine := defaultEngine(t)
	rule := strings.Repeat("─", 80)
	body := "› run the checks and report\n\n" +
		"• Running make test\n" +
		"  └ ok\n\n" +
		"◦ Working (12s • esc to interrupt)"
	cases := map[string]string{
		"continuation directly above bottom rule": "› rename the flag and update the docs\n" +
			"  then fix the example in the README\n",
		"blank row above bottom rule": "› rename the flag and update the docs\n" +
			"  then fix the example in the README\n\n",
	}
	for name, draft := range cases {
		t.Run(name, func(t *testing.T) {
			pane := body + "\n" +
				rule + "\n" +
				draft +
				rule + "\n" +
				"  GPT-6-Luna low · /workspace/demo"
			if got, matched := engine.Match("codex", pane); got != Working || !matched {
				t.Fatalf("Match = %q, %v; want %q, true", got, matched, Working)
			}
			if hold := engine.TypingHold("codex", pane); hold != Working {
				t.Fatalf("TypingHold = %q; want %q", hold, Working)
			}
		})
	}
}

func TestCodex0179FinishedTurnWithSummaryAndComposerRule(t *testing.T) {
	engine := defaultEngine(t)
	cases := map[string]struct {
		body string
		want string
	}{
		"summary above final reply": {
			body: "› run the checks\n\n" +
				"▸ Worked for 39s • 13:55\n\n" +
				"• All checks passed. E2E-DONE",
			want: Finished,
		},
		"summary closes the reply": {
			body: "› run the checks\n\n" +
				"• All checks passed.\n\n" +
				"▸ Worked for 39s • 13:55",
			want: Finished,
		},
		"summary above a question": {
			body: "› tell me what to edit\n\n" +
				"▸ Worked for 3s • 13:55\n\n" +
				"• Which file should I edit, A or B?",
			want: Waiting,
		},
		"question above closing summary": {
			body: "› tell me what to edit\n\n" +
				"• Which file should I edit, A or B?\n\n" +
				"▸ Worked for 3s • 13:55",
			want: Waiting,
		},
		"quoted signals in final reply": {
			body: "› explain the status rows\n\n" +
				"▸ Worked for 5s • 13:55\n\n" +
				"• The picker footer says Press enter to confirm or esc to cancel.\n" +
				"  ■ unexpected error example\n" +
				"  ◦ Working (12s • esc to interrupt)",
			want: Finished,
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			got, matched := engine.Match("codex", codex0179Pane(tc.body))
			if got != tc.want {
				t.Fatalf("Match = %q, %v; want %q", got, matched, tc.want)
			}
			if hold := engine.TypingHold("codex", codex0179Pane(tc.body)); hold != "" {
				t.Fatalf("TypingHold = %q; want none", hold)
			}
		})
	}
}

func TestCodex0179SummaryOnlyTurnIsFinished(t *testing.T) {
	engine := defaultEngine(t)
	pane := codex0179Pane("▸ Worked for 39s • 13:55")
	if got, matched := engine.Match("codex", pane); got != Finished || !matched {
		t.Fatalf("Match = %q, %v; want %q, true", got, matched, Finished)
	}
	if hold := engine.TypingHold("codex", pane); hold != "" {
		t.Fatalf("TypingHold = %q; want none", hold)
	}
}

func TestCodex0179LegacyAdjacentRuleStillEndsTurn(t *testing.T) {
	engine := defaultEngine(t)
	pane := "• Fixed.\n────────\n› Ask Codex to do anything\n  GPT-6-Luna low · /workspace/demo"
	if got, matched := engine.Match("codex", pane); got != Finished || !matched {
		t.Fatalf("Match = %q, %v; want %q, true", got, matched, Finished)
	}
}

func TestCodex0179FullTurnTextKeepsFinalReplyAfterSummary(t *testing.T) {
	engine := defaultEngine(t)
	pane := codex0179Pane("› run the checks\n\n" +
		"• Ran make test\n\n" +
		"▸ Worked for 39s • 13:55\n\n" +
		"• All checks passed.")
	got, _, ok := engine.FullTurnText("codex", pane)
	if !ok || got != "• Ran make test\n\n• All checks passed." {
		t.Fatalf("FullTurnText = %q, %v; want final reply without summary chrome", got, ok)
	}
}

func TestCodex0179FullTurnTextPromptAbsentKeepsPreSummaryProse(t *testing.T) {
	engine := defaultEngine(t)
	pane := codex0179Pane("• Ran make test\n\n" +
		"▸ Worked for 5s • 13:55\n\n" +
		"• All checks passed.")
	got, bounded, ok := engine.FullTurnText("codex", pane)
	if !ok || bounded || got != "• Ran make test\n\n• All checks passed." {
		t.Fatalf("FullTurnText = %q bounded=%v ok=%v; want full turn prose without summary chrome", got, bounded, ok)
	}
}

func TestCodex0179FullTurnTextPromptAbsentLegacySummaryStillBoundsTurn(t *testing.T) {
	engine := defaultEngine(t)
	cases := map[string]string{
		"bare rule":               "────────",
		"worked-for closing line": "─── Worked for 2s ───",
	}
	for name, boundary := range cases {
		t.Run(name, func(t *testing.T) {
			pane := codex0179Pane("• First answer.\n\n" +
				boundary + "\n\n" +
				"• Second answer.")
			got, bounded, ok := engine.FullTurnText("codex", pane)
			if !ok || !bounded || got != "• Second answer." {
				t.Fatalf("FullTurnText = %q bounded=%v ok=%v; want newest turn after legacy summary", got, bounded, ok)
			}
		})
	}
}

func TestCodex0179IdlePaneWithComposerRule(t *testing.T) {
	engine := defaultEngine(t)
	pane := codex0179Pane("" +
		"  >_ OpenAI Codex (v0.179.0)\n" +
		"     /workspace/demo\n\n" +
		"  To get started, describe a task or try one of these commands:\n\n" +
		"  /init - create an AGENTS.md file with instructions for Codex\n" +
		"  /status - show current session configuration\n" +
		"  /permissions - choose what Codex is allowed to do\n" +
		"  /model - choose what model and reasoning effort to use\n" +
		"  /review - review any changes and find issues\n\n" +
		"  Local  ^x b cycle")
	if got, matched := engine.Match("codex", pane); got != Idle || matched {
		t.Fatalf("Match = %q, %v; want %q, false", got, matched, Idle)
	}
	if hold := engine.TypingHold("codex", pane); hold != "" {
		t.Fatalf("TypingHold = %q; want none", hold)
	}
}

func TestCodex0179DialogsWait(t *testing.T) {
	engine := defaultEngine(t)
	rule := strings.Repeat("─", 80)
	cases := map[string]string{
		"approval": "  $ echo hello world\n\n" +
			"  ── approval ──\n" +
			"  › 1. Yes, proceed (y)\n" +
			"    2. No, and tell Codex what to do differently (esc)\n" +
			"  ──────────────\n" +
			"  Press enter to confirm or esc to cancel",
		"confirmation": "  Trust this folder? Codex can read, edit, and run files here.\n\n" +
			rule + "\n" +
			"› 1. Trust and continue\n" +
			"  2. Quit\n" +
			rule + "\n" +
			"  enter continue · esc quit",
		"picker": "  Hooks need review\n" +
			"  2 hooks are new or changed.\n\n" +
			rule + "\n" +
			"› 1. Review hooks\n" +
			"  2. Trust all and continue\n" +
			rule + "\n" +
			"  enter confirm · esc skip",
	}
	for name, pane := range cases {
		t.Run(name, func(t *testing.T) {
			if got, ok := engine.Match("codex", pane); !ok || got != Waiting {
				t.Fatalf("Match = %q, %v; want %q, true", got, ok, Waiting)
			}
			if hold := engine.TypingHold("codex", pane); hold != Waiting {
				t.Fatalf("TypingHold = %q; want %q", hold, Waiting)
			}
		})
	}
}

// The older bare divider turn-end label stays recognised when it closes a
// turn above the composer, separated from the prompt by a blank row.
func TestCodexLegacyBareRuleTurnEndStillFinished(t *testing.T) {
	engine := defaultEngine(t)
	pane := "• Fixed the failing test.\n\n" +
		"────────────────────────────────\n\n" +
		"› Ask Codex to do anything\n" +
		"  GPT-5.6-Sol default · /workspace/demo"
	if got, ok := engine.Match("codex", pane); !ok || got != Finished {
		t.Fatalf("Match = %q, %v; want %q, true", got, ok, Finished)
	}
	if hold := engine.TypingHold("codex", pane); hold != "" {
		t.Fatalf("TypingHold = %q; want none", hold)
	}
}
