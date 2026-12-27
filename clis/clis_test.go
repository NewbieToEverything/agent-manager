package clis

import (
	"maps"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func clisWhere(t *testing.T, match func(config.CLI) bool) []string {
	t.Helper()
	cfg, err := Default()
	testenv.Must(t, err)
	maps.DeleteFunc(cfg.CLIs, func(_ string, cli config.CLI) bool { return !match(cli) })
	return slices.Sorted(maps.Keys(cfg.CLIs))
}

func TestDefaultCLINamesOrder(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	want := []string{"claude", "opencode", "codex", "grok", "gemini", "pi", "antigravity", "command-code", "copilot", "cursor", "hermes", "kiro", "muse", "omp"}
	if runtime.GOOS == "windows" {
		want = slices.DeleteFunc(want, func(name string) bool { return name == "command-code" })
	}
	if got := cfg.CLINames(); !slices.Equal(got, want) {
		t.Fatalf("CLINames = %v want %v", got, want)
	}
}

// Command Code's binary is cmd, which Windows resolves to cmd.exe, so it is
// refused there and left out of the picker.
func TestCommandCodeIsUnsupportedOnlyOnWindows(t *testing.T) {
	refused := clisWhere(t, func(cli config.CLI) bool { return cli.NotOnWindows != "" })
	if want := []string{"command-code"}; !slices.Equal(refused, want) {
		t.Fatalf("refused on Windows: %v, want %v", refused, want)
	}
}

// Nothing types into a pane it cannot read, so every agent CLI has to mark
// where its input box is.
func TestEveryAgentToolMarksItsInputBox(t *testing.T) {
	if got := clisWhere(t, func(cli config.CLI) bool { return cli.ActivityCutoff == "" }); len(got) > 0 {
		t.Fatalf("no activity_cutoff: %v", got)
	}
}

func TestEveryAgentToolDeclaresHowItReportsItsConversation(t *testing.T) {
	silent := clisWhere(t, func(cli config.CLI) bool {
		return cli.Report == nil && cli.StatusHooks == nil && cli.Follow == nil && cli.Closing == nil
	})
	if want := []string{"cursor", "kiro"}; !slices.Equal(silent, want) {
		t.Fatalf("CLIs that name no conversation they switch to: %v, want %v", silent, want)
	}
}

func TestOnlyPiAndOmpTakeNoMCPServer(t *testing.T) {
	without := clisWhere(t, func(cli config.CLI) bool { return cli.MCP == nil })
	if want := []string{"omp", "pi"}; !slices.Equal(without, want) {
		t.Fatalf("CLIs without the MCP server: %v, want %v", without, want)
	}
}

// Tools that accept a chosen id launch with it and resume by it. Tools that
// mint their own id declare a store to capture it from.
func TestEveryCLIResumesAConversationByItsID(t *testing.T) {
	if got := clisWhere(t, func(cli config.CLI) bool { return !strings.Contains(cli.ResumeByIDCommand, "{id}") }); len(got) > 0 {
		t.Errorf("no {id} template in resume_by_id_command: %v", got)
	}
	if got := clisWhere(t, func(cli config.CLI) bool { return cli.SessionIDFlag == "" && cli.Conversations == nil }); len(got) > 0 {
		t.Errorf("no session_id_flag and no conversations to read an id back from: %v", got)
	}
}

// A launch execs its line so the agent runs under the pid the launch
// exports, which holds only for a line that is one command.
func TestEveryLaunchLineIsOneCommand(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for name, tool := range cfg.CLIs {
		for _, line := range []string{tool.Command, tool.ReviveCommand, tool.ResumeByIDCommand, tool.ResumePickerCommand, tool.ForkCommand} {
			if strings.ContainsAny(line, ";&|\n`$()<>") {
				t.Errorf("tool %q launches with %q, which is not one command", name, line)
			}
		}
	}
}

func TestEveryShippedNameIsInExactlyOneRegistry(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for name := range cfg.Tools {
		if _, both := cfg.CLIs[name]; both {
			t.Errorf("%q ships as both a CLI and a tool", name)
		}
	}
	if !slices.Equal(cfg.ToolNames(), []string{"terminal"}) {
		t.Fatalf("tools = %v, want only the terminal", cfg.ToolNames())
	}
	if _, isCLI := cfg.CLIs["claude"]; !isCLI || cfg.IsTool("claude") {
		t.Fatal("claude must ship as a CLI and not as a tool")
	}
}

func TestDefaultWaitingRulesPrecedeWorking(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for name, tool := range cfg.CLIs {
		firstWorking := -1
		lastWaiting := -1
		for i, rule := range tool.Rules {
			switch rule.State {
			case "working":
				if firstWorking < 0 {
					firstWorking = i
				}
			case "waiting":
				lastWaiting = i
			}
		}
		if name == "claude" && (firstWorking < 0 || lastWaiting < 0) {
			t.Fatalf("claude defaults need both working and waiting rules: %#v", tool.Rules)
		}
		if firstWorking >= 0 && lastWaiting > firstWorking {
			t.Errorf("%s waiting rule at %d follows first working rule at %d", name, lastWaiting, firstWorking)
		}
	}
}

// With nothing chosen every line launches as the tool ships it, the choice
// mark gone.
func TestWithAnEmptyChoiceLaunchesAsShipped(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for name, tool := range cfg.CLIs {
		plain := tool.WithChoice(config.Choice{})
		for _, line := range []string{plain.Command, plain.ReviveCommand, plain.ResumeByIDCommand, plain.ResumePickerCommand, plain.ForkCommand} {
			if strings.Contains(line, "{choice}") || strings.Contains(line, "  ") {
				t.Errorf("%s launches %q", name, line)
			}
		}
	}
}

// Every CLI that can be asked for its models says how, and takes the model
// it answers with; the ones asked for effort levels take an effort too.
func TestEveryCatalogToolTakesWhatItLists(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for name, tool := range cfg.CLIs {
		if tool.Models == nil {
			continue
		}
		if tool.CatalogCommand == "" || !strings.Contains(tool.ModelArgs+tool.ModelEnv, "{model}") {
			t.Errorf("%s catalog command %q model_args %q model_env %q", name, tool.CatalogCommand, tool.ModelArgs, tool.ModelEnv)
		}
		if tool.EffortArgs != "" && !strings.Contains(tool.EffortArgs, "{effort}") {
			t.Errorf("%s effort_args = %q", name, tool.EffortArgs)
		}
		if tool.ProfileArgs != "" && !strings.Contains(tool.ProfileArgs, "{profile}") {
			t.Errorf("%s profile_args = %q", name, tool.ProfileArgs)
		}
	}
}

func TestEveryDefinitionAgreesWithItsCode(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for name, cli := range cfg.CLIs {
		copies := strings.Contains(cli.ForkCommand, "{new_id}") && !strings.Contains(cli.ForkCommand, "{id}") && cli.ForkKeys == ""
		for _, tc := range []struct {
			step         string
			named, coded bool
		}{
			{"fork_keys with Forks", cli.ForkKeys != "", cli.Forks != nil},
			{"{session_file} with SessionFile", strings.Contains(cli.ForkCommand, "{session_file}"), cli.SessionFile != nil},
			{"{new_id} alone with Fork", copies, cli.Fork != nil},
			{"catalog_command with Models", cli.CatalogCommand != "", cli.Models != nil},
		} {
			if tc.named != tc.coded {
				t.Errorf("%s: %s: definition %v, code %v", name, tc.step, tc.named, tc.coded)
			}
		}
		if cli.Models == nil && (cli.ModelArgs != "" || cli.ModelEnv != "" || cli.EffortArgs != "" || cli.ProfileArgs != "") {
			t.Errorf("%s takes a choice nothing can list", name)
		}
	}
}

func TestBuiltinMinimumVersionsParse(t *testing.T) {
	version := regexp.MustCompile(`\d+\.\d+\.\d+`)
	if got := clisWhere(t, func(cli config.CLI) bool { return cli.MinimumVersion != "" && !version.MatchString(cli.MinimumVersion) }); len(got) > 0 {
		t.Fatalf("minimum_version is not a version: %v", got)
	}
}

func TestOfficialInstallIsPortable(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for name, cli := range cfg.CLIs {
		got := cli.Install.Unix + cli.Install.UnixRun + cli.Install.NPM
		if got == "" || strings.Contains(got, "brew") || strings.Contains(got, "apt") || strings.Contains(got, "winget") {
			t.Errorf("%s install is missing or OS-specific: %s", name, got)
		}
	}
}

// Every agent CLI the manager ships has a runnable Windows install, so a
// spawn finding a missing one can offer the fix on any platform.
func TestEveryBuiltinAgentHasAWindowsInstall(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for name, cli := range cfg.CLIs {
		got := cli.Install.Windows + cli.Install.WindowsNPM + cli.Install.NPM
		if got == "" || strings.Contains(got, "curl") {
			t.Errorf("%s has no Windows install: %q", name, got)
		}
	}
}
