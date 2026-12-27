package clitest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// Pane is a screen captured from the CLI, read from testdata/panes.
func Pane(t testing.TB, file string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "panes", file))
	testenv.Must(t, err)
	// A Windows checkout with core.autocrlf holds the fixtures with CRLF
	// endings; the panes the engine matches use LF.
	return strings.ReplaceAll(string(data), "\r\n", "\n")
}

// WantPlainPane checks what a plain read leaves of a pane, less the hint its
// CLI draws into an empty composer.
func WantPlainPane(t *testing.T, engine *status.Engine, name, pane string, styled []string, caretY int, want []string) {
	t.Helper()
	t.Run(pane, func(t *testing.T) {
		t.Helper()
		got := status.WithoutComposerHint(engine, name, strings.Join(styled, "\n"), caretY)
		if want := strings.Join(want, "\n"); got != want {
			t.Fatalf("plain pane = %q, want %q", got, want)
		}
	})
}

// ComposerHoldsDraft reads the composer of a captured pane with the caret on
// its marker row or, for a CLI that parks the caret, on a blank row below the
// footer.
func ComposerHoldsDraft(t testing.TB, engine *status.Engine, name, pane string, parked bool) bool {
	t.Helper()
	rows := strings.Split(strings.TrimRight(pane, "\n"), "\n")
	caretY := len(rows) - 1
	for ; caretY >= 0; caretY-- {
		if _, ok := engine.InputPrefix(name, rows[caretY]); ok {
			break
		}
	}
	if caretY < 0 {
		t.Fatalf("no composer row in the frame")
	}
	if parked {
		rows = append(rows, "", "")
		caretY = len(rows) - 1
	}
	return status.ComposerHoldsDraft(engine, name, strings.Join(rows, "\n"), caretY)
}
