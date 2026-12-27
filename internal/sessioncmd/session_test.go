package sessioncmd

import (
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/YoanWai/agent-manager/clis"
	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/git"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
	"github.com/google/uuid"
)

type sessionHarness struct {
	driver    *tmux.Driver
	store     *store.Store
	sessions  *Sessions
	terminals *Terminals
	caller    store.Session
}

// sessionConfig gives the harness one agent CLI whose command echoes the
// prompt it launched with, so a spawn's own pane proves the prompt reached
// it, plus a terminal tool the agent tools must refuse.
const sessionConfig = `[clis.echoer]
command = "echo"
revive_command = "echo resumed"
catalog = "claude"
model_args = "--model {model}"
effort_args = "--effort {effort}"
default_status = "idle"
activity_cutoff = "(?m)^\u276f"

[clis.flagged]
command = "echo"
prompt_flag = "-n"
default_status = "idle"
activity_cutoff = "(?m)^\u276f"

[clis.blind]
command = "echo"
default_status = "idle"

# Stands in for a CLI sitting on an approval dialog: the input line is drawn
# under it, and only the rule tells that apart from a resting prompt.
[clis.dialog]
command = "sh -c \"printf 'Do you want to proceed?\\n  1. Yes\\n  2. No\\nEnter to confirm\\n❯ ' && exec cat\""
default_status = "idle"
activity_cutoff = "(?m)^❯"
rules = [{ state = "waiting", pattern = "Enter to confirm" }]

# Stands in for a dialog that replaces the composer's input line.
[clis.dialog-hidden-composer]
command = "sh -c \"printf 'Do you want to proceed?\\n  1. Yes\\n  2. No\\nEnter to confirm\\n' && exec cat\""
default_status = "idle"
activity_cutoff = "(?m)^❯"
rules = [{ state = "waiting", pattern = "Enter to confirm" }]

[clis.resting]
command = "sh -c \"printf '❯ ' && exec cat\""
default_status = "idle"
activity_cutoff = "(?m)^❯"

# Stands in for a CLI that draws a faint hint into its empty composer.
[clis.hinted]
command = "sh -c \"printf '❯ \\033[2mpush the commit\\033[0m' && exec cat\""
default_status = "idle"
activity_cutoff = "(?m)^❯"

[clis.picker]
command = "sh -c \"printf 'COMPOSER ' && exec cat\""
session_store = "codex"
resume_picker_command = "sh -c \"printf 'COMPOSER ' && exec cat\""
resume_picker_keys = "/sessions"
input_prefix = "COMPOSER"
default_status = "idle"

[clis.picker-exit]
command = "echo initial"
session_store = "codex"
resume_picker_command = "sh -c \"printf 'COMPOSER ' && exec cat\""
resume_picker_keys = "/sessions"
input_prefix = "COMPOSER"
default_status = "idle"

# Prints the conversation it resumes and the launch it was told it is.
[clis.reporter]
command = "echo launched launch=$AGENT_MANAGER_LAUNCH"
resume_by_id_command = "echo resumed {id} launch=$AGENT_MANAGER_LAUNCH"
default_status = "idle"
activity_cutoff = "(?m)^\u276f"

# Resumes only conversations its codex-format store holds.
[clis.saver]
command = "echo launched"
resume_by_id_command = "echo resumed {id}"
session_store = "codex"
default_status = "idle"

# Prints the variable the environment profile tests set.
[clis.envshow]
command = "echo launched env=[$AM_TEST_ENV]"
default_status = "idle"

[tools.terminal]
command = ""
default_status = "idle"
`

type standIn struct {
	config.CLI
	SessionStore  string `toml:"session_store"`
	SessionReport string `toml:"session_report"`
	MCP           string `toml:"mcp"`
	Catalog       string `toml:"catalog"`
}

func shippedCLI(t *testing.T, name string) config.CLI {
	t.Helper()
	cfg, err := clis.Default()
	testenv.Must(t, err)
	return cfg.CLIs[name]
}

// testConfigLoader stands the document's tool blocks in for the built-in
// CLIs, so a test gets a pane it can predict.
func testConfigLoader(t *testing.T, doc string) func() (config.Config, error) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		doc = unwrapExecFixtures.Replace(doc)
	}
	var declared struct {
		CLIs  map[string]standIn     `toml:"clis"`
		Tools map[string]config.Tool `toml:"tools"`
	}
	if _, err := toml.Decode(doc, &declared); err != nil {
		t.Fatalf("decode the test tools: %v", err)
	}
	shipped, err := clis.Default()
	testenv.Must(t, err)
	cfg := config.Config{CLIs: map[string]config.CLI{}, Tools: declared.Tools}
	for name, stand := range declared.CLIs {
		cli := stand.CLI
		cli.Conversations = shipped.CLIs[stand.SessionStore].Conversations
		cli.Follow = shipped.CLIs[stand.SessionReport].Follow
		cli.MCP = shipped.CLIs[stand.MCP].MCP
		cli.Models = shipped.CLIs[stand.Catalog].Models
		cfg.CLIs[name] = cli
	}
	return func() (config.Config, error) { return cfg, nil }
}

// unwrapExecFixtures drops the sh -c wrapper a POSIX launch needs to exec a
// two-command fixture whole. A Windows launch types the line into the pane's
// PowerShell without exec, which runs both commands as written. PowerShell's
// cat asks for a path on three lines under the prompt marker, which reads as
// text in the prompt, so the resting and hinted stand-ins hold their panes with a sleep.
var unwrapExecFixtures = strings.NewReplacer(
	`sh -c \"printf '❯ ' && exec cat\"`, "printf '❯ ' && Start-Sleep 3600",
	`sh -c \"printf '❯ \\033[2mpush the commit\\033[0m' && exec cat\"`, `printf '❯ \\033[2mpush the commit\\033[0m' && Start-Sleep 3600`,
	`sh -c \"`, "", `&& exec cat\"`, "&& cat")

func newStoreSessionHarness(t *testing.T) *sessionHarness {
	t.Helper()
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	configDir := t.TempDir()
	driver, err := tmux.NewWithSocket("amsesstest-" + uuid.NewString()[:8])
	if err != nil {
		t.Fatalf("tmux driver: %v", err)
	}
	st, err := store.Open(filepath.Join(configDir, "state.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	callerDir := t.TempDir()
	caller := store.Session{
		ID:     uuid.NewString()[:8],
		Name:   "calling-agent",
		Tool:   "echoer",
		Cwd:    callerDir,
		Group:  "backend",
		Status: status.Idle,
	}
	if err := st.CreateGroup("backend", callerDir); err != nil {
		t.Fatalf("create group: %v", err)
	}
	if err := st.CreateSession(caller); err != nil {
		t.Fatalf("create caller row: %v", err)
	}
	newDriver := func() (*tmux.Driver, error) { return driver, nil }
	loadConfig := testConfigLoader(t, sessionConfig)
	sessions := newSessions(configDir, MCPVocabulary(), newDriver, git.New)
	sessions.loadConfig = loadConfig
	h := &sessionHarness{
		driver:   driver,
		store:    st,
		caller:   caller,
		sessions: sessions,
	}
	t.Cleanup(func() {
		if err := st.Close(); err != nil {
			t.Errorf("close harness store: %v", err)
		}
	})
	return h
}

// addSessionRow models a valid command caller without starting a pane.
func (h *sessionHarness) addSessionRow(t *testing.T, name string) string {
	t.Helper()
	id := uuid.NewString()[:8]
	if err := h.store.CreateSession(store.Session{
		ID: id, Name: name, Tool: h.caller.Tool, Cwd: h.caller.Cwd, Status: status.Idle,
	}); err != nil {
		t.Fatalf("create session row: %v", err)
	}
	return id
}

func newSessionHarness(t *testing.T) *sessionHarness {
	t.Helper()
	if _, err := exec.LookPath(tmux.Binary); err != nil {
		t.Skip(tmux.Binary + " not installed")
	}
	configDir := t.TempDir()
	driver, err := tmux.NewWithSocket("amsesstest-" + uuid.NewString()[:8])
	if err != nil {
		t.Fatalf("tmux driver: %v", err)
	}
	st, err := store.Open(filepath.Join(configDir, "state.db"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	// Panes report the resolved spelling (macOS /private/var, Windows long names, not RUNNER~1).
	callerDir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatalf("resolve caller dir: %v", err)
	}
	caller := store.Session{
		ID:     uuid.NewString()[:8],
		Name:   "calling-agent",
		Tool:   "echoer",
		Cwd:    callerDir,
		Group:  "backend",
		Status: status.Idle,
	}
	if err := st.CreateGroup("backend", callerDir); err != nil {
		t.Fatalf("create group: %v", err)
	}
	if err := driver.Create(caller.ID, caller.Cwd, "", nil, 80, 24); err != nil {
		t.Fatalf("create caller pane: %v", err)
	}
	if err := st.CreateSession(caller); err != nil {
		_ = driver.Kill(caller.ID)
		t.Fatalf("create caller row: %v", err)
	}
	newDriver := func() (*tmux.Driver, error) { return driver, nil }
	loadConfig := testConfigLoader(t, sessionConfig)
	sessions := newSessions(configDir, MCPVocabulary(), newDriver, git.New)
	sessions.loadConfig = loadConfig
	sessions.loadCatalog = func(string, string, config.CLI, store.EnvProfile) (catalog.Catalog, error) {
		return catalog.Catalog{Models: []catalog.Model{
			{ID: "small", Default: true},
			{ID: "big", Efforts: []string{"low", "high"}},
		}}, nil
	}
	terminals := newTerminals(configDir, MCPVocabulary(), newDriver)
	terminals.loadConfig = loadConfig
	h := &sessionHarness{
		driver:    driver,
		store:     st,
		caller:    caller,
		sessions:  sessions,
		terminals: terminals,
	}
	t.Cleanup(func() { tearDownHarness(t, driver, st) })
	return h
}

func waitForSessionOutput(t *testing.T, sessions *Sessions, callerID, targetID, marker string) SessionScreen {
	t.Helper()
	var screen SessionScreen
	var err error
	if !testenv.WaitFor(3*time.Second, func() bool {
		screen, err = sessions.Read(callerID, targetID)
		return err == nil && strings.Contains(screen.Output, marker)
	}) {
		t.Fatalf("session never showed %q: output=%q err=%v", marker, screen.Output, err)
	}
	return screen
}

func TestSessionsListCoversAgentsOnlyAndMarksTheCaller(t *testing.T) {
	h := newSessionHarness(t)
	if _, err := h.terminals.Create(h.caller.ID, CreateTerminalOptions{}); err != nil {
		t.Fatalf("create terminal: %v", err)
	}
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "worker"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	listed, err := h.sessions.List(h.caller.ID)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(listed) != 2 {
		t.Fatalf("list should hold the caller and the new agent only, got %+v", listed)
	}
	seen := map[string]Session{}
	for _, sess := range listed {
		seen[sess.ID] = sess
	}
	if !seen[h.caller.ID].Self || seen[created.ID].Self {
		t.Fatalf("self marking = %+v", listed)
	}
	if !seen[created.ID].Running || seen[created.ID].Name != "worker" || seen[created.ID].SpawnedBy != h.caller.ID || seen[h.caller.ID].SpawnedBy != "" {
		t.Fatalf("listed spawn = %+v", seen[created.ID])
	}
}

func TestSessionHarnessCleanupRemovesSocket(t *testing.T) {
	var socket string
	t.Run("harness", func(t *testing.T) {
		socket = newSessionHarness(t).driver.SocketPath()
	})
	if socket == "" {
		t.Skip(tmux.Binary + " not installed")
	}
	if _, err := os.Stat(socket); !os.IsNotExist(err) {
		t.Fatalf("socket %q survived harness cleanup: %v", socket, err)
	}
}
func TestSessionsWithNoCallerListAndReadButStillRefuseToMessage(t *testing.T) {
	h := newSessionHarness(t)
	listed, err := h.sessions.List("")
	if err != nil {
		t.Fatalf("List with no caller: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != h.caller.ID || listed[0].Self {
		t.Fatalf("listed with no caller = %+v", listed)
	}
	groups, err := h.sessions.Groups("")
	if err != nil || len(groups) != 1 || groups[0].Path != "backend" {
		t.Fatalf("Groups with no caller = %+v, %v", groups, err)
	}
	if _, err := h.sessions.Read("", h.caller.ID); err != nil {
		t.Fatalf("Read with no caller: %v", err)
	}
	if _, err := h.sessions.Send("", h.caller.ID, "hello"); err == nil || !strings.Contains(err.Error(), "not inside an Agent Manager session") {
		t.Fatalf("Send with no caller = %v, want the missing caller named", err)
	}
}

func harnessRuntime(t *testing.T, h *sessionHarness) Runtime {
	t.Helper()
	cfg, err := h.sessions.loadConfig()
	testenv.Must(t, err)
	return Runtime{
		Config:   cfg,
		Store:    h.store,
		Driver:   h.driver,
		Hooks:    hooks.NewManager(h.sessions.configDir),
		Snapshot: h.store.SetSnapshot,
	}
}

// A CLI that stops answering while the manager registers the MCP server must
// not keep a spawn or a revive from starting the session: it starts without
// the agent-manager tools and says so in the result.
func TestSessionsStartThroughAMCPRegistrationThatTimesOut(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	bin := t.TempDir()
	testenv.Must(t, os.WriteFile(filepath.Join(bin, "grok"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	saved := mcpreg.RegistrationTimeout
	mcpreg.RegistrationTimeout = 300 * time.Millisecond
	t.Cleanup(func() { mcpreg.RegistrationTimeout = saved })

	h := newSessionHarness(t)
	h.sessions.loadConfig = testConfigLoader(t, sessionConfig+`
[clis.slowmcp]
command = "echo started"
revive_command = "echo restarted"
mcp = "grok"
default_status = "idle"
`)
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "slow", Tool: "slowmcp"})
	if err != nil {
		t.Fatalf("Create failed on a registration timeout: %v", err)
	}
	if !strings.Contains(created.Warning, "grok MCP registration did not finish within 300ms") {
		t.Fatalf("created.Warning = %q, want the timeout named", created.Warning)
	}
	if !strings.Contains(FormatSession(created), "warning: "+created.Warning) {
		t.Fatalf("FormatSession = %q, want the warning shown", FormatSession(created))
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "started")

	if _, err := h.sessions.Kill(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	revived, err := h.sessions.Revive(h.caller.ID, created.ID)
	if err != nil {
		t.Fatalf("Revive failed on a registration timeout: %v", err)
	}
	if revived.Warning == "" {
		t.Fatal("revived.Warning is empty, want the timeout named")
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "restarted")
	if _, err := os.Stat(filepath.Join(hooks.NewManager(h.sessions.configDir).Dir(), "mcp-grok-registered")); !os.IsNotExist(err) {
		t.Fatalf("a timed-out registration left a marker: %v", err)
	}
}

func TestReadLeavesOutTheComposerHintUnlessStyled(t *testing.T) {
	h := newSessionHarness(t)
	const pane = "ready\n❯ \x1b[2mpush the commit\x1b[0m\n────\n"
	target := store.Session{ID: uuid.NewString()[:8], Name: "hinted", Tool: "resting", Cwd: h.caller.Cwd, Status: status.Idle}
	testenv.Must(t, h.store.CreateSession(target))
	testenv.Must(t, h.store.SetSnapshot(target.ID, pane))
	stopped, err := h.sessions.Read(h.caller.ID, target.ID)
	testenv.Must(t, err)
	if want := "ready\n❯\n────"; stopped.Output != want {
		t.Fatalf("stopped screen = %q, want %q", stopped.Output, want)
	}

	live, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "live", Tool: "hinted"})
	testenv.Must(t, err)
	var styled SessionScreen
	if !testenv.WaitFor(3*time.Second, func() bool {
		styled, err = h.sessions.ReadStyled(h.caller.ID, live.ID)
		return err == nil && strings.Contains(styled.Output, "push the commit")
	}) {
		t.Fatalf("styled read never showed the hint: %q, %v", styled.Output, err)
	}
	screen, err := h.sessions.Read(h.caller.ID, live.ID)
	testenv.Must(t, err)
	if strings.Contains(screen.Output, "push the commit") || !strings.Contains(screen.Output, "❯") {
		t.Fatalf("plain read = %q, want the empty prompt without its hint", screen.Output)
	}
}
