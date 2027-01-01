package copilot

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/status"
)

func TestMain(m *testing.M) { clitest.Main(m, nil) }

func engine(t *testing.T) *status.Engine {
	t.Helper()
	return clitest.Engine(t, "copilot", CLI)
}

// copilotFrame reads a capture the way the poller does, through Plain.
func copilotFrame(t *testing.T, engine *status.Engine, name string) string {
	t.Helper()
	return engine.Plain("copilot", clitest.Pane(t, "1.0.114/"+name+".txt"))
}

func TestCopilotPanes(t *testing.T) {
	engine := engine(t)
	for _, tc := range []struct{ frame, want string }{
		{"trust", status.Waiting},
		{"idle", status.Idle},
		{"draft", status.Idle},
		{"working", status.Working},
		{"streaming", status.Working},
		{"approval", status.Waiting},
		{"ask-user", status.Waiting},
		{"ask-choice", status.Waiting},
		{"finished", status.Idle},
		{"edited", status.Idle},
		{"question", status.Idle},
		{"interrupted", status.Idle},
		{"resumed", status.Idle},
		{"picker", status.Waiting},
		{"errored", status.Errored},
	} {
		t.Run(tc.frame, func(t *testing.T) {
			if got, _ := engine.Match("copilot", copilotFrame(t, engine, tc.frame)); got != tc.want {
				t.Fatalf("Match(%s) = %q want %q", tc.frame, got, tc.want)
			}
		})
	}
}

func TestCopilotComposer(t *testing.T) {
	engine := engine(t)
	if draft, ok := engine.InputDraft("copilot", copilotFrame(t, engine, "idle")); ok || draft != "" {
		t.Fatalf("idle draft = %q %v", draft, ok)
	}
	draft, ok := engine.InputDraft("copilot", copilotFrame(t, engine, "draft"))
	if !ok || draft != "Run the shell command `date` and tell me the output." {
		t.Fatalf("draft = %q %v", draft, ok)
	}
	got, _, ok := engine.LastMessage("copilot", copilotFrame(t, engine, "question"))
	if !ok || got != "What is your favorite color?" {
		t.Fatalf("LastMessage = %q %v", got, ok)
	}
	got, _, ok = engine.LastMessage("copilot", copilotFrame(t, engine, "approval"))
	if !ok || got != "Do you want to create /private/tmp/cpl/work/hello.txt?" {
		t.Fatalf("approval LastMessage = %q %v", got, ok)
	}
	echo, ok := engine.LastUserEcho("copilot", copilotFrame(t, engine, "question"))
	if !ok || echo != "Ask me which color I like, as a single question, and wait for my answer. Do not use any tools." {
		t.Fatalf("LastUserEcho = %q %v", echo, ok)
	}
}

// Copilot draws no turn summary, so a turn that stops changing settles on
// its last content line.
func TestCopilotTurnEnd(t *testing.T) {
	engine := engine(t)
	for _, tc := range []struct{ frame, want string }{
		{"question", status.Waiting},
		{"finished", status.Finished},
		{"interrupted", status.Finished},
		{"streaming", status.Finished},
	} {
		region, ok := engine.ActivityRegion("copilot", copilotFrame(t, engine, tc.frame))
		if !ok {
			t.Fatalf("%s: no activity region", tc.frame)
		}
		if got := engine.TurnEndedState("copilot", region); got != tc.want {
			t.Fatalf("TurnEndedState(%s) = %q want %q", tc.frame, got, tc.want)
		}
	}
}

// The blinking mascot and the credit counter redraw on their own, and
// neither is the agent at work.
func TestCopilotFrameIsChrome(t *testing.T) {
	engine := engine(t)
	region, ok := engine.ActivityRegion("copilot", copilotFrame(t, engine, "idle"))
	if !ok {
		t.Fatal("no activity region")
	}
	content := strings.TrimSpace(engine.RegionContent("copilot", region))
	want := "● No Copilot instructions found for this repository. Run /init to generate them.\n ● MCP Servers reloaded: 1 server connected"
	if content != want {
		t.Fatalf("RegionContent = %q", content)
	}
}

// dialogFooter draws a Copilot dialog's footer rows and box bottom at width,
// padding every row with spaces before its right border like the pane does.
func dialogFooter(width int, rows ...string) []string {
	lines := make([]string, 0, len(rows)+1)
	for _, row := range rows {
		line := "│ " + row
		line += strings.Repeat(" ", max(0, width-1-utf8.RuneCountInString(line)))
		lines = append(lines, line+"│")
	}
	return append(lines, "╰"+strings.Repeat("─", width-2)+"╯")
}

func TestCopilotQuotedFooterStaysIdle(t *testing.T) {
	engine := engine(t)
	finished := copilotFrame(t, engine, "finished")
	quotes := []string{
		"◉ Working ctrl+c interrupt",
		"✗ Execution failed: boom",
		"│ ↑/↓ to navigate · enter to select · esc to cancel │",
		"│ ↑/↓ to navigate · enter to select · esc to cancel │\n╰" + strings.Repeat("─", 152) + "╯",
		"│ ↑/↓ navigate · tab add feedback · ctrl+e explain · enter select · esc cancel │\n╰" + strings.Repeat("─", 152) + "╯",
		"│ ↑/↓ navigate · tab add feedback · ctrl+e explain · enter select ·    │\n│ esc cancel │\n╰" + strings.Repeat("─", 70) + "╯",
	}
	for _, footer := range [][]string{
		dialogFooter(76,
			"↑/↓ navigate · tab add feedback · ctrl+e explain · enter select · esc",
			"cancel"),
		dialogFooter(56,
			"↑/↓ navigate · tab add feedback · ctrl+e explain ·",
			"enter select · esc cancel"),
	} {
		quotes = append(quotes, strings.Join(footer, "\n"))
	}
	for _, quote := range quotes {
		if got, _ := engine.Match("copilot", strings.Replace(finished, "Fri Nov 20 14:20:57 IST 2026", quote, 1)); got != status.Idle {
			t.Fatalf("quote %q = %q want idle", quote, got)
		}
	}
}

// A prompt the manager sends wraps, and Copilot then leaves one space
// between its first row and the clock.
func TestCopilotWrappedEchoReadsItsFirstRow(t *testing.T) {
	engine := engine(t)
	echo, ok := engine.LastUserEcho("copilot", copilotFrame(t, engine, "wrapped-echo"))
	if !ok || echo != `This session is already named. You can rename it later with agent-manager rename "<name>" only if the user` {
		t.Fatalf("LastUserEcho = %q %v", echo, ok)
	}
	if got, _ := engine.Match("copilot", copilotFrame(t, engine, "wrapped-echo")); got != status.Idle {
		t.Fatalf("Match = %q want idle", got)
	}
}

// A table in a reply is indented under its bullet, so its rows stay part of
// the quote while the header box at the left edge stays frame.
func TestCopilotReplyTableStaysInTheQuote(t *testing.T) {
	engine := engine(t)
	got, anchored, ok := engine.LastMessage("copilot", copilotFrame(t, engine, "table"))
	if !ok || !anchored || !strings.Contains(got, "│ Strawberry │ Red    │") || !strings.HasSuffix(got, "These are just a few common examples of colorful fruits.") {
		t.Fatalf("LastMessage = %q anchored=%v ok=%v", got, anchored, ok)
	}
}

// Assisted Permissions in 1.0.129 replaces the composer with a box whose
// footer differs from the 1.0.114 dialogs. Both the normal pane and the
// 72-column wrap have to read as waiting.
func TestCopilotPermissionPopupPanes(t *testing.T) {
	engine := engine(t)
	for _, tc := range []struct {
		name     string
		question string
	}{
		{"allow-path-access", "Do you want to allow this?"},
		{"allow-path-access-narrow", "Do you want to allow this?"},
		{"create-file", ""},
		{"create-file-narrow", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			frame := engine.Plain("copilot", clitest.Pane(t, "1.0.129/"+tc.name+".txt"))
			if got, matched := engine.Match("copilot", frame); !matched || got != status.Waiting {
				t.Fatalf("Match(%s) = %q matched=%v, want waiting matched=true", tc.name, got, matched)
			}
			if got, matched := engine.RuleMatch("copilot", frame); !matched || got != status.Waiting {
				t.Fatalf("RuleMatch(%s) = %q matched=%v, want waiting", tc.name, got, matched)
			}
			if got := engine.TypingHold("copilot", frame); got != status.Waiting {
				t.Fatalf("TypingHold(%s) = %q, want waiting", tc.name, got)
			}
			if tc.question == "" {
				return
			}
			msg, anchored, ok := engine.LastMessage("copilot", frame)
			if !ok || !anchored || msg != tc.question {
				t.Fatalf("LastMessage(%s) = %q anchored=%v ok=%v, want %q anchored=true ok=true", tc.name, msg, anchored, ok, tc.question)
			}
		})
	}
}

// The 1.0.129 permission footer wraps at its word spaces as the pane narrows,
// even inside esc cancel, and every wrapped footer still reads as waiting.
func TestCopilotPermissionFooterWraps(t *testing.T) {
	engine := engine(t)
	base := strings.TrimSuffix(engine.Plain("copilot", clitest.Pane(t, "1.0.129/allow-path-access.txt")), "\n")
	lines := strings.Split(base, "\n")
	for _, tc := range []struct {
		name  string
		width int
		rows  []string
	}{
		{
			name:  "76",
			width: 76,
			rows: []string{
				"↑/↓ navigate · tab add feedback · ctrl+e explain · enter select · esc",
				"cancel",
			},
		},
		{
			name:  "56",
			width: 56,
			rows: []string{
				"↑/↓ navigate · tab add feedback · ctrl+e explain ·",
				"enter select · esc cancel",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			footer := dialogFooter(tc.width, tc.rows...)
			for _, row := range footer {
				if got := utf8.RuneCountInString(row); got != tc.width {
					t.Fatalf("footer row width = %d, want %d: %q", got, tc.width, row)
				}
			}
			frame := strings.Join(append(lines[:len(lines)-2], footer...), "\n") + "\n"
			if got, matched := engine.Match("copilot", frame); !matched || got != status.Waiting {
				t.Fatalf("Match = %q matched=%v, want waiting matched=true", got, matched)
			}
			if got, matched := engine.RuleMatch("copilot", frame); !matched || got != status.Waiting {
				t.Fatalf("RuleMatch = %q matched=%v, want waiting matched=true", got, matched)
			}
			if got := engine.TypingHold("copilot", frame); got != status.Waiting {
				t.Fatalf("TypingHold = %q, want waiting", got)
			}
		})
	}
}
