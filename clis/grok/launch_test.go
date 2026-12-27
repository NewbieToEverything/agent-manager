package grok

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestEnsureTerminalThemeFile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   string
		want string
	}{
		{
			name: "missing file",
			want: "[ui]\ntheme = \"terminal\"\n\n[features]\nterminal_theme = true\n",
		},
		{
			name: "adds both sections",
			in:   "screen_mode = \"fullscreen\"\n",
			want: "screen_mode = \"fullscreen\"\n\n[ui]\ntheme = \"terminal\"\n\n[features]\nterminal_theme = true\n",
		},
		{
			name: "replaces an existing theme and adds the flag",
			in:   "[ui]\ntheme = \"groknight\"\nscreen_mode = \"fullscreen\"\n",
			want: "[ui]\ntheme = \"terminal\"\nscreen_mode = \"fullscreen\"\n\n[features]\nterminal_theme = true\n",
		},
		{
			name: "fills the keys inside existing sections",
			in:   "[ui]\nscreen_mode = \"fullscreen\"\n\n[ui.display_refresh]\nauto_cadence_enabled = true\n\n[features]\ntelemetry = false\n",
			want: "[ui]\nscreen_mode = \"fullscreen\"\ntheme = \"terminal\"\n\n[ui.display_refresh]\nauto_cadence_enabled = true\n\n[features]\ntelemetry = false\nterminal_theme = true\n",
		},
		{
			name: "an array table ends the section above it",
			in:   "[features]\ntelemetry = false\n\n[[marketplace.sources]]\nname = \"official\"\n",
			want: "[features]\ntelemetry = false\nterminal_theme = true\n\n[[marketplace.sources]]\nname = \"official\"\n\n[ui]\ntheme = \"terminal\"\n",
		},
		{
			name: "a header comment keeps its table",
			in:   "[ui] # appearance\ntheme = \"groknight\"\n\n[features]\nterminal_theme = true\n",
			want: "[ui] # appearance\ntheme = \"terminal\"\n\n[features]\nterminal_theme = true\n",
		},
		{
			name: "a quoted key is the same key",
			in:   "[ui]\n\"theme\" = \"groknight\"\n\n[features]\n'terminal_theme' = false\n",
			want: "[ui]\ntheme = \"terminal\"\n\n[features]\nterminal_theme = true\n",
		},
		{
			name: "a quoted table name is the same table",
			in:   "[\"ui\"]\ntheme = \"groknight\"\n\n['features']\nterminal_theme = false\n",
			want: "[\"ui\"]\ntheme = \"terminal\"\n\n['features']\nterminal_theme = true\n",
		},
		{
			name: "leaves a finished file alone",
			in:   "[ui]\ntheme = \"terminal\"\n\n[features]\nterminal_theme = true\n",
			want: "[ui]\ntheme = \"terminal\"\n\n[features]\nterminal_theme = true\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, ".grok", "config.toml")
			if tc.in != "" {
				testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
				testenv.Must(t, os.WriteFile(path, []byte(tc.in), 0o644))
			}
			testenv.Must(t, ensureTerminalThemeFile(path))
			got, err := os.ReadFile(path)
			testenv.Must(t, err)
			if string(got) != tc.want {
				t.Fatalf("config =\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

func TestEnsureTerminalThemeFileRefusesAnEditItCannotMake(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"dotted keys":      "ui.theme = \"groknight\"\n",
		"multiline string": "[agent]\nnotes = \"\"\"\n[ui]\ntheme = \"keep\"\n\"\"\"\n\n[ui]\ntheme = \"groknight\"\n",
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "config.toml")
			testenv.Must(t, os.WriteFile(path, []byte(in), 0o644))
			if err := ensureTerminalThemeFile(path); err == nil {
				t.Fatal("want an error for a config the edit cannot express")
			}
			got, err := os.ReadFile(path)
			testenv.Must(t, err)
			if string(got) != in {
				t.Fatalf("config changed to\n%s", got)
			}
		})
	}
}

func TestPrepareSetsTheTerminalTheme(t *testing.T) {
	for _, source := range []string{"HOME", "GROK_HOME"} {
		t.Run(source, func(t *testing.T) {
			home := t.TempDir()
			testenv.SetHome(t, home)
			t.Setenv("GROK_HOME", "")
			dir := filepath.Join(home, ".grok")
			if source == "GROK_HOME" {
				dir = t.TempDir()
				t.Setenv("GROK_HOME", dir)
			}
			if _, err := clitest.Load(t, CLI).Prepare("grok"); err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			written, err := os.ReadFile(filepath.Join(dir, "config.toml"))
			if err != nil {
				t.Fatalf("grok config: %v", err)
			}
			if !strings.Contains(string(written), "theme = \"terminal\"") || !strings.Contains(string(written), "terminal_theme = true") {
				t.Fatalf("grok config = %q", written)
			}
		})
	}
}

func TestPrepareKeepsGrokOffTheSharedLeader(t *testing.T) {
	testenv.SetHome(t, t.TempDir())
	t.Setenv("GROK_HOME", "")
	command, err := clitest.Load(t, CLI).Prepare("grok --resume abc")
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if command != "grok --resume abc --no-leader" {
		t.Fatalf("grok command = %q, want every launch line to force a local agent", command)
	}
}
