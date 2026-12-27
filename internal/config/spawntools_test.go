package config

import (
	"reflect"
	"testing"
)

func TestCLINamesOrder(t *testing.T) {
	cfg := Config{CLIs: map[string]CLI{
		"grok":     {Command: "grok", Order: 4},
		"gemini":   {Command: "gemini", Order: 5},
		"codex":    {Command: "codex", Order: 3},
		"claude":   {Command: "claude", Order: 1},
		"opencode": {Command: "opencode", Order: 2},
		"pi":       {Command: "pi", Order: 6},
	}, Tools: map[string]Tool{"terminal": {}}}
	got := cfg.CLINames()
	want := []string{"claude", "opencode", "codex", "grok", "gemini", "pi"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("CLINames = %v want %v", got, want)
	}
}

func TestDefaultCLIKeepsAnEnabledChoiceElseTakesTheFirstEnabled(t *testing.T) {
	cfg := Config{CLIs: map[string]CLI{
		"claude": {Command: "claude"},
		"codex":  {Command: "codex"},
	}, Tools: map[string]Tool{"terminal": {}}}
	for _, tc := range []struct {
		name   string
		chosen string
		hidden map[string]bool
		want   string
	}{
		{name: "an enabled choice", chosen: "codex", want: "codex"},
		{name: "no choice", want: "claude"},
		{name: "a CLI this build dropped", chosen: "deleted-tool", want: "claude"},
		{name: "a hidden choice", chosen: "codex", hidden: map[string]bool{"codex": true}, want: "claude"},
		{name: "the first one hidden", hidden: map[string]bool{"claude": true}, want: "codex"},
		{name: "the shell", chosen: "terminal", want: "claude"},
		{name: "every CLI hidden", chosen: "codex", hidden: map[string]bool{"claude": true, "codex": true}, want: ""},
	} {
		if got := cfg.DefaultCLI(tc.chosen, tc.hidden); got != tc.want {
			t.Errorf("%s: DefaultCLI = %q want %q", tc.name, got, tc.want)
		}
	}
}

func TestNotOnWindowsRefusesTheCLIOnlyThere(t *testing.T) {
	refused := CLI{NotOnWindows: "its binary is named cmd"}
	for _, goos := range []string{"darwin", "linux", "windows"} {
		err := refused.checkSupported(goos, "acme")
		if (err != nil) != (goos == "windows") {
			t.Errorf("%s: checkSupported(acme) = %v", goos, err)
		}
		if err != nil && err.Error() != "acme is not supported on Windows: its binary is named cmd" {
			t.Errorf("%s: checkSupported(acme) = %v, want the CLI and why", goos, err)
		}
		if err := (CLI{}).checkSupported(goos, "other"); err != nil {
			t.Errorf("%s: checkSupported(other) = %v", goos, err)
		}
	}
}
