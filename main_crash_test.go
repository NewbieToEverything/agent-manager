package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/crashreport"
	"github.com/YoanWai/agent-manager/internal/store"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

type panicFixture struct{ method string }

func (model panicFixture) Init() tea.Cmd {
	if model.method == "Init" {
		panic("private panic")
	}
	return func() tea.Msg { panic("private command") }
}
func (model panicFixture) Update(tea.Msg) (tea.Model, tea.Cmd) { panic("private panic") }
func (model panicFixture) View() string                        { panic("private panic") }

func TestCrashPreferenceUsesStore(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_MANAGER_CONFIG_DIR", dir)
	if enabled, err := crashReportsEnabled(); enabled || err != nil {
		t.Fatalf("missing store = %v, %v", enabled, err)
	}
	saved, err := store.Open(filepath.Join(dir, "state.db"))
	testenv.Must(t, err)
	defer saved.Close()
	for _, value := range []string{"on", "off", "", "true"} {
		testenv.Must(t, saved.SetSetting(crashreport.Setting, value))
		enabled, err := crashReportsEnabled()
		if err != nil || enabled != (value == "on") {
			t.Fatalf("stored %q = %v, %v", value, enabled, err)
		}
	}
}

func TestCrashModelPreservesPanic(t *testing.T) {
	t.Setenv("AGENT_MANAGER_CRASH_REPORTS", "0")
	for _, method := range []string{"Init", "Update", "View", "command", "batch"} {
		t.Run(method, func(t *testing.T) {
			reporter := crashreport.New("dev", func() (bool, error) { t.Fatal("environment must override config"); return false, nil })
			model := crashModel{Model: panicFixture{method: method}, reporter: reporter}
			defer func() {
				if recover() == nil {
					t.Error("panic swallowed")
				}
			}()
			switch method {
			case "Init":
				model.Init()
			case "Update":
				model.Update(nil)
			case "View":
				model.View()
			case "command":
				model.Init()()
			case "batch":
				batch := model.command(tea.Batch(func() tea.Msg { panic("private panic") }, func() tea.Msg { return nil }))().(tea.BatchMsg)
				batch[0]()
			}
		})
	}
}

func TestCrashModelKeepsBubbleTeaRecovery(t *testing.T) {
	t.Setenv("AGENT_MANAGER_CRASH_REPORTS", "0")
	for _, method := range []string{"Init", "command"} {
		t.Run(method, func(t *testing.T) {
			reporter := crashreport.New("dev", func() (bool, error) { return false, nil })
			model := crashModel{Model: panicFixture{method: method}, reporter: reporter}
			program := tea.NewProgram(model, tea.WithInput(strings.NewReader("")), tea.WithOutput(io.Discard), tea.WithoutRenderer(), tea.WithoutSignalHandler())
			_, err := program.Run()
			if !errors.Is(err, tea.ErrProgramPanic) {
				t.Fatalf("Run = %v", err)
			}
		})
	}
}

func TestCrashRepanicExitStatus(t *testing.T) {
	if os.Getenv("CRASH_TEST_CHILD") == "1" {
		reporter := crashreport.New("dev", func() (bool, error) { return false, nil })
		defer reporter.Repanic()
		panic("private panic")
	}
	command := exec.Command(os.Args[0], "-test.run=^TestCrashRepanicExitStatus$")
	command.Env = append(os.Environ(), "CRASH_TEST_CHILD=1", "AGENT_MANAGER_CRASH_REPORTS=0")
	output, err := command.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(string(output), "private panic") {
		t.Fatalf("exit = %v, output = %s", err, output)
	}
}
