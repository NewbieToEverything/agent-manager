package clis

import (
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// Rows as Claude Code v2.1.282 was captured with a running step's bullet
// blinked off. Only claude writes it back.
func TestPlainRestoresNoBulletForTheOtherCLIs(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	engine, err := status.NewEngine(cfg)
	testenv.Must(t, err)
	pane := "\x1b[38;5;231m\x1b[49m⏺\x1b[39m Tea, good choice.\n" +
		"\n" +
		"\x1b[38;5;246m✻\x1b[39m \x1b[38;5;246mWorked for 3s · done 1:41 AM\x1b[39m\n" +
		"\n" +
		"\x1b[38;5;239m\x1b[48;5;237m❯ \x1b[38;5;231mUse the Bash tool to run python3 -c \"import time; time.sleep(20)\" in the foreground, then reply with one short sentence.\x1b[39m\n" +
		"\n" +
		"\x1b[38;5;246m\x1b[49m \x1b[39m Sleeping 20 seconds via python\n" +
		"\x1b[38;5;246m  ⎿  $ python3 -c \"import time; time.sleep(20)\"\x1b[39m\n" +
		"\n" +
		"\x1b[38;5;174m✶\x1b[39m \x1b[38;5;216mFrosting…\x1b[38;5;174m \x1b[38;5;246m(2s · ↓\x1b[39m \x1b[38;5;246m23 tokens)\x1b[39m\n" +
		"\x1b[38;5;244m────────────\n" +
		"\x1b[38;5;246m❯\u00a0\x1b[39m"
	for name := range cfg.CLIs {
		if name == "claude" {
			continue
		}
		t.Run(name, func(t *testing.T) {
			if got, want := engine.Plain(name, pane), ansi.Strip(pane); got != want {
				t.Fatalf("%s declares no blinking marker, Plain = %q want %q", name, got, want)
			}
		})
	}
}
