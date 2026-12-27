package sessioncmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/clis"
	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func envName(name string) *string { return &name }

func TestSessionsCreateLaunchesUnderItsEnvironmentAndKeepsItThroughRevive(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	h := newSessionHarness(t)
	if _, err := h.store.SetEnvVars("work", map[string]string{"AM_TEST_ENV": "first"}); err != nil {
		t.Fatal(err)
	}
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Tool: "envshow", Name: "worker", Environment: envName("work")})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.Environment != "work" {
		t.Fatalf("created = %+v, want environment work", created)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "env=[first]")
	// The surviving pane relaunches in place; the killed one gets a new pane.
	if _, err := h.store.SetEnvVars("work", map[string]string{"AM_TEST_ENV": "second"}); err != nil {
		t.Fatal(err)
	}
	waitForAgentGone(t, h.driver, created.ID)
	if _, err := h.sessions.Revive(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Revive in the pane: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "env=[second]")
	if _, err := h.store.SetEnvVars("work", map[string]string{"AM_TEST_ENV": "third"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.sessions.Kill(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if _, err := h.sessions.Revive(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Revive: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "env=[third]")

	if _, err := h.store.DeleteEnvProfile("work"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.sessions.Kill(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if _, err := h.sessions.Revive(h.caller.ID, created.ID); err == nil || !strings.Contains(err.Error(), `environment "work" no longer exists`) {
		t.Fatalf("revive under a deleted profile = %v, want a refusal", err)
	}
}

func TestSessionsCreatePicksTheEnvironmentFromTheGroupThenTheCaller(t *testing.T) {
	h := newSessionHarness(t)
	for _, name := range []string{"work", "team"} {
		if _, err := h.store.SetEnvVars(name, map[string]string{"AM_TEST_ENV": name}); err != nil {
			t.Fatal(err)
		}
	}
	testenv.Must(t, h.store.SetGroupEnvironment(h.caller.Group, "team"))
	testenv.Must(t, h.store.CreateGroup(h.caller.Group+"/api", ""))
	inGroup, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Tool: "envshow", Name: "grouped", Group: envName(h.caller.Group + "/api")})
	if err != nil {
		t.Fatalf("Create in a subgroup: %v", err)
	}
	if inGroup.Environment != "team" {
		t.Fatalf("subgroup spawn environment = %q, want the parent group's team", inGroup.Environment)
	}
	none, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Tool: "envshow", Name: "plain", Environment: envName("")})
	if err != nil {
		t.Fatalf("Create with no environment: %v", err)
	}
	if none.Environment != "" {
		t.Fatalf("an empty environment still picked %q", none.Environment)
	}
	worker, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Tool: "envshow", Name: "root-worker", Group: envName(""), Environment: envName("work")})
	if err != nil {
		t.Fatalf("Create in the root: %v", err)
	}
	helper, err := h.sessions.Create(worker.ID, CreateSessionOptions{Tool: "envshow", Name: "helper"})
	if err != nil {
		t.Fatalf("Create beside the worker: %v", err)
	}
	if helper.Environment != "work" {
		t.Fatalf("helper environment = %q, want its caller's work", helper.Environment)
	}
	shell, err := h.terminals.Create(worker.ID, CreateTerminalOptions{})
	if err != nil {
		t.Fatalf("terminal Create: %v", err)
	}
	row, err := h.store.Get(shell.ID)
	if err != nil || row.Environment != "work" {
		t.Fatalf("terminal environment = %q, %v; want its caller's work", row.Environment, err)
	}
}

func TestSessionsCreateRefusesAnEnvironmentThatIsNotDefined(t *testing.T) {
	h := newSessionHarness(t)
	if _, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Tool: "envshow", Environment: envName("work")}); err == nil || !strings.Contains(err.Error(), "none is defined") {
		t.Fatalf("Create with no profiles = %v", err)
	}
	if _, err := h.store.SetEnvVars("team", map[string]string{"A": "1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Tool: "envshow", Environment: envName("work")}); err == nil || !strings.Contains(err.Error(), "defined are team") {
		t.Fatalf("Create with an unknown profile = %v", err)
	}
	sessions, err := h.store.ListSessions(true)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("a refused environment still spawned: %d rows, %v", len(sessions), err)
	}
}

// A choice is checked against what the CLI lists under the environment the
// session launches under, wherever that comes from.
func TestSessionsCreateChecksTheChoiceUnderItsEnvironment(t *testing.T) {
	h := newSessionHarness(t)
	for _, name := range []string{"work", "team"} {
		if _, err := h.store.SetEnvVars(name, map[string]string{"AM_TEST_ENV": name}); err != nil {
			t.Fatal(err)
		}
	}
	testenv.Must(t, h.store.CreateGroup("office", h.caller.Cwd))
	testenv.Must(t, h.store.SetGroupEnvironment("office", "work"))
	asked := 0
	h.sessions.loadCatalog = func(_, _ string, _ config.CLI, env store.EnvProfile) (catalog.Catalog, error) {
		asked++
		if env.Vars["AM_TEST_ENV"] != env.Name {
			t.Errorf("asked under %+v", env)
		}
		return catalog.Catalog{Models: []catalog.Model{{ID: "for-" + env.Name}}}, nil
	}
	worker, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Tool: "echoer", Name: "worker", Group: envName(""), Environment: envName("work")})
	if err != nil || asked != 0 {
		t.Fatalf("a spawn with no choice asked %d times, %v", asked, err)
	}
	for _, tc := range []struct {
		from, caller string
		opts         CreateSessionOptions
		refused      string
	}{
		{"named", h.caller.ID, CreateSessionOptions{Environment: envName("work")}, ""},
		{"the group's", h.caller.ID, CreateSessionOptions{Group: envName("office")}, ""},
		{"the caller's", worker.ID, CreateSessionOptions{Group: envName("")}, ""},
		{"none", worker.ID, CreateSessionOptions{Environment: envName("")}, "it lists for-"},
		{"another", worker.ID, CreateSessionOptions{Environment: envName("team")}, "it lists for-team"},
	} {
		tc.opts.Tool, tc.opts.Name, tc.opts.Model = "echoer", "chosen", "for-work"
		_, err := h.sessions.Create(tc.caller, tc.opts)
		if tc.refused == "" && err != nil || tc.refused != "" && (err == nil || !strings.HasSuffix(err.Error(), tc.refused)) {
			t.Errorf("under %s environment: %v, want refusal %q", tc.from, err, tc.refused)
		}
	}
	asked = 0
	_, err = h.sessions.Create(h.caller.ID, CreateSessionOptions{Tool: "echoer", Model: "for-work", Environment: envName("gone")})
	if err == nil || !strings.Contains(err.Error(), "defined are team, work") || asked != 0 {
		t.Fatalf("an undefined environment asked %d times: %v", asked, err)
	}
}

// A list is kept for hours, and signing in to an account adds to it, so a
// model the kept one lacks is looked for once more before it is refused.
func TestSessionsCreateAsksAgainBeforeRefusingAModelOnAKeptList(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	h := newSessionHarness(t)
	dir := t.TempDir()
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "listing-cli"), []byte("#!/bin/sh\ncd '"+dir+"'\necho x >> asks\necho p/free\n[ ! -e signed-in ] || echo p/paid\n[ ! -e broken ]\n"), 0o755))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	cfg, err := h.sessions.loadConfig()
	testenv.Must(t, err)
	tool := cfg.CLIs["echoer"]
	shipped, err := clis.Default()
	testenv.Must(t, err)
	tool.Models, tool.CatalogCommand = shipped.CLIs["opencode"].Models, "listing-cli"
	cfg.CLIs["echoer"] = tool
	h.sessions.loadCatalog = loadCatalog
	spawn := func(step, model, refusal string, wantAsks int) {
		t.Helper()
		_, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Tool: "echoer", Name: "chosen", Model: model})
		if refusal == "" && err != nil || refusal != "" && (err == nil || !strings.Contains(err.Error(), refusal)) {
			t.Fatalf("%s: %v, want refusal %q", step, err, refusal)
		}
		raw, err := os.ReadFile(filepath.Join(dir, "asks"))
		testenv.Must(t, err)
		if asks := strings.Count(string(raw), "x"); asks != wantAsks {
			t.Fatalf("%s: the CLI was asked %d times, want %d", step, asks, wantAsks)
		}
	}
	spawn("no list kept yet", "p/paid", "it lists p/free", 1)
	spawn("on the kept list", "p/free", "", 1)
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "signed-in"), nil, 0o644))
	spawn("signed in since", "p/paid", "", 2)
	spawn("on the newer list", "p/paid", "", 2)
	spawn("on neither list", "p/none", "it lists p/free, p/paid", 3)
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "broken"), nil, 0o644))
	spawn("no answer the second time", "p/none", "cannot read what echoer offers", 4)
	spawn("on the list kept through it", "p/paid", "", 4)
}
