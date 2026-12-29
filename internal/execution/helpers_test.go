package execution

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/clis"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/git"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/notify"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/sysstat"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/testfixture"
	"github.com/YoanWai/agent-manager/internal/tmux"
	"github.com/charmbracelet/x/ansi"
	"github.com/google/uuid"
)

const testSocket = "amexectest"

func tmuxCmd(args ...string) *exec.Cmd {
	cmd := exec.Command(tmux.Binary, tmux.SocketArgs(testSocket, args...)...)
	if runtime.GOOS == "windows" {
		cmd.Env = append(os.Environ(), "PSMUX_NO_WARM=1")
	}
	return cmd
}

func TestMain(m *testing.M) {
	// A copy of this binary a pane launched as a test tool's stand-in runs
	// that fixture, not the suite.
	if code, ok := testfixture.Run(os.Args); ok {
		os.Exit(code)
	}
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	tmux.ConfigFile = os.DevNull
	// An inherited GIT_DIR points the temp repos these tests build at the
	// repo running them.
	if err := testenv.IsolateGit(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	removeHome, err := testenv.IsolateAgentHome()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer removeHome()
	cleanup, err := testfixture.Prepare(testSocket)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer cleanup()
	// A loaded runner can take longer than the production budget to paste
	// and confirm a submit; a run out of time fails the send, which is not
	// what the delivery tests check. The tests that do check it set their own.
	automaticDeliveryTimeout = 20 * time.Second
	tmuxCmd("kill-server").Run()
	if _, err := exec.LookPath(tmux.Binary); err == nil {
		if out, err := tmuxCmd("new-session", "-d", "-s", "anchor").CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "anchor: %v: %s", err, out)
			return 1
		}
	}
	code := m.Run()
	tmuxCmd("kill-server").Run()
	return code
}

type harness struct {
	cfg            config.Config
	store          *store.Store
	dbPath         string
	tmux           *tmux.Driver
	hooks          *hooks.Manager
	gitDrv         *git.Driver
	poller         *Runner
	sessions       []store.Session
	showArchived   bool
	queuedMessages map[string]int
}
type errMsg struct{ err error }

func testPollMessage(result Result) any {
	if result.Err != nil {
		return errMsg{result.Err}
	}
	return result.Snapshot
}
func buildModel(t *testing.T) *harness {
	t.Helper()
	if _, err := exec.LookPath(tmux.Binary); err != nil {
		t.Skip(tmux.Binary + " not installed")
	}
	builtin := builtinCLIs(t)
	cfg := config.Config{
		CLIs: map[string]config.CLI{
			"claude": {Adapter: config.Adapter{MCP: builtin["claude"].MCP}, Command: "cat", DefaultStatus: status.Idle},
			// Parks the terminal cursor below its footer and paints the
			// composer's caret itself, so the arrow step reads the
			// placeholder instead of the cursor cell.
			"command-code": {
				Adapter:             config.Adapter{MCP: builtin["command-code"].MCP},
				Command:             "cat",
				DefaultStatus:       status.Idle,
				ActivityCutoff:      "(?m)^❯",
				ComposerPlaceholder: "Ask your question...",
			},
			"claude-hooked": {
				Adapter:        config.Adapter{StatusHooks: builtin["claude"].StatusHooks},
				Command:        `sh -c 'exec cat' --`,
				DefaultStatus:  status.Idle,
				ActivityCutoff: "(?m)^❯",
				TurnEnd:        `^[✻✳✶✽✢·✦✧+*] \S+ for \d.*$`,
				BusyLine:       `^[✻✳✶✽✢·✦✧+*] Waiting for \d+ background agents? to finish`,
				LimitLine:      `(?m)You've hit your .+limit`,
				DialogQuestion: `(?m)^ ((?:Do you want)[^?\n]*\?)`,
				Rules: []config.Rule{
					{State: status.Waiting, Pattern: "Enter to confirm"},
					{State: status.Errored, Pattern: `(?im)^\s*error:`},
				},
			},
			// Shows every control character it is sent as ^X, with the tty
			// flow and line-editing keys turned off so ctrl+q and ctrl+r
			// reach it as bytes rather than as XON or a reprint.
			"control-echo": {
				Command:       "sh -c 'stty -ixon -iexten; exec cat -v'",
				DefaultStatus: status.Idle,
			},
			// Its tests type "› ask anything" rows into it to stand for an
			// empty composer showing its hint.
			"quietchat": {
				Command:          "cat",
				DefaultStatus:    status.Idle,
				ActivityCutoff:   "(?m)^›",
				InputPlaceholder: "^ask anything$",
			},
			// Composes on a bare blank row between rules, marking the caret
			// cell with a reverse-video space, the way pi does;
			// input_prefix declares that markerless line.
			"pi-tool": {
				Command:        "cat",
				DefaultStatus:  status.Idle,
				ActivityCutoff: `(?ms)\A.*^─{8,}[ \t]*$`,
				InputPrefix:    "^",
			},
			// Draws a fresh prompt for every line it reads, so the prompt
			// stays on the pane however long an inbox envelope is. Left to
			// `cat`, a long envelope scrolls it off and TypingHold never
			// clears.
			"ready-tool": {
				Command:        `sh -c 'printf "❯ "; while IFS= read -r line; do printf "\n❯ "; done'`,
				DefaultStatus:  status.Idle,
				ActivityCutoff: "(?m)^❯",
			},
			"send-tool": {
				Command:        `sh -c 'printf "❯ "; while IFS= read -r line; do printf "\n❯ "; done'`,
				PromptMode:     "send",
				DefaultStatus:  status.Idle,
				ActivityCutoff: "(?m)^❯",
			},
			// Collapses a paste into a placeholder the way Claude Code does
			// and takes a second Enter to submit it, so the first one is
			// swallowed the way a busy composer swallows it. tmux writes a
			// paste a line at a time, so only a carriage return read after
			// the closing bracket counts as an Enter.
			"collapsing-tool": {
				Command: `sh -c 'stty raw -echo; printf "\033[?2004h❯ "; p=0; n=0; ` +
					`while :; do c=$(dd bs=65536 count=1 2>/dev/null | od -An -v -c | tr -d " \n"); ` +
					`case "$c" in *201~*) p=1; printf "[Pasted text #1 +6 lines]";; "\\r") [ $p = 1 ] && n=$((n+1));; esac; ` +
					`[ $n = 2 ] && { printf "\r\n❯ "; p=0; n=0; }; done'`,
				DefaultStatus:  status.Idle,
				ActivityCutoff: "(?m)^❯",
			},
			// Takes the first Enter after a paste but keeps the placeholder
			// in its composer for a second and a half, redrawing a spinner
			// row below it, before it draws a fresh prompt. Every later
			// Enter is marked "!extra" beside the placeholder.
			"slow-submit-tool": {
				Command: `sh -c 'stty raw -echo; printf "\033[?2004h❯ "; p=0; ` +
					`while :; do c=$(dd bs=65536 count=1 2>/dev/null | od -An -v -c | tr -d " \n"); ` +
					`case "$c" in *201~*) p=1; printf "[Pasted text #1 +6 lines]";; ` +
					`"\\r") if [ $p = 1 ]; then p=2; ( for i in 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15; do ` +
					`printf "\0337\r\n✻ %s\0338" $i; sleep 0.1; done; printf "\r\n\r\n❯ " ) & ` +
					`elif [ $p = 2 ]; then printf " !extra"; fi;; esac; done'`,
				DefaultStatus:  status.Idle,
				ActivityCutoff: "(?m)^❯",
			},
			// Collapses a paste into a placeholder and never submits it.
			"stuck-tool": {
				Command: `sh -c 'stty raw -echo; printf "❯ "; dd bs=65536 count=1 >/dev/null 2>&1; ` +
					`printf "[Pasted text #1 +6 lines]"; cat >/dev/null'`,
				DefaultStatus:  status.Idle,
				ActivityCutoff: "(?m)^❯",
			},
			// Like gemini and hermes, takes the first Enter after a paste as a line break above its frame.
			"guarded-tool": {
				Command: `sh -c 'stty raw -echo; f="\0337\r\n────────\0338"; printf "\033[?2004h❯ $f"; p=0; ` +
					`while :; do c=$(dd bs=65536 count=1 2>/dev/null | od -An -v -c | tr -d " \n"); ` +
					`case "$c" in *201~*) p=1; printf "[Pasted text #1 +6 lines]";; ` +
					`"\\r") if [ $p = 1 ]; then p=2; printf "\r\n\033[2K$f"; elif [ $p = 2 ]; then p=0; printf "\r\n\033[2K❯ $f"; fi;; esac; done'`,
				DefaultStatus:  status.Idle,
				ActivityCutoff: "(?m)^❯",
			},
			// Draws its input line at once and takes the prompt it launched
			// with a couple of seconds later, the way an agent finishes
			// booting; the take has to outlast a whole poll pass.
			"slow-take-tool": {
				Command:        `sh -c 'printf "❯ "; sleep 2; printf "\n❯ %s\n❯ " "$0"; while IFS= read -r line; do printf "\n❯ "; done'`,
				DefaultStatus:  status.Idle,
				ActivityCutoff: "(?m)^❯",
			},
			// Stands in for the agent CLIs, which turn on mouse tracking and
			// scroll themselves instead of leaving history for tmux.
			"mouse-tool": {
				Command:       `sh -c 'printf "\033[?1003h\033[?1006h" && exec cat'`,
				DefaultStatus: status.Idle,
			},
			// Same claim on the mouse without asking for SGR, which is the
			// one case the reports have to fall back to the original
			// encoding.
			"x10-tool": {
				Command:       `sh -c 'printf "\033[?1003h" && exec cat'`,
				DefaultStatus: status.Idle,
			},
			"claude-statusline": fakeClaude(t, "statusline", 2),
			"claude-plain":      fakeClaude(t, "plain", 2),
			"claude-stranded":   fakeClaude(t, "statusline", 0),
			// A slow check outlasts the submit check's two empty reads, and a
			// fast one puts the paste back before them.
			"claude-slow-hook": fakeClaudeHooked(t, 2),
			"claude-fast-hook": fakeClaudeHooked(t, 0),
		},
		// The terminal tab, carrying no command, the way the binary ships it.
		Tools: map[string]config.Tool{
			"terminal": {
				DefaultStatus: status.Idle,
				InputPrefix:   `(?m)^\s*(?:(?:\S+\s+){0,3}[❯>$#›»→%➜]|PS [^\n>]*>)\s`,
			},
		},
	}
	for _, frames := range composerFrames(t) {
		for _, start := range []string{"composer-empty", "composer-draft-start"} {
			cfg.CLIs[frames.replay(start)] = replayComposer(t, frames, start)
		}
	}
	for _, start := range []string{"composer-empty-no-color", "composer-draft-start-no-color"} {
		cfg.CLIs[claudeNoColor.replay(start)] = replayComposer(t, claudeNoColor, start)
	}
	// Windows has no cat or sh: the tools run the test binary's stand-ins.
	if runtime.GOOS == "windows" {
		for _, name := range testfixture.Tools() {
			tool, ok := cfg.CLIs[name]
			if !ok {
				continue
			}
			tool.Command = testfixture.Command(name)
			cfg.CLIs[name] = tool
		}
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	testenv.Must(t, err)
	driver, err := tmux.NewWithSocket(testSocket)
	testenv.Must(t, err)
	engine, err := status.NewEngine(cfg)
	testenv.Must(t, err)
	hooks := hooks.NewManager(t.TempDir())
	gitDriver, _ := git.New()
	h := &harness{cfg: cfg, store: st, dbPath: dbPath, tmux: driver, hooks: hooks, gitDrv: gitDriver}
	h.poller = New(Dependencies{Store: st, TMux: driver, Engine: engine, Hooks: hooks, Git: gitDriver}, OptionsFromConfig(cfg))
	// Every managed session on the test server goes, including one whose
	// row the test deleted: Windows will not remove a temp dir that is a
	// live pane's working directory, and tests never run in parallel.
	t.Cleanup(func() {
		sessions, _ := st.ListSessions(true)
		for _, s := range sessions {
			driver.Kill(s.ID)
		}
		panes, _ := driver.Panes()
		for id := range panes {
			driver.Kill(id)
		}
		h.poller.captureWait.Wait()
		st.Close()
	})
	return h
}
func builtinCLIs(t *testing.T) map[string]config.CLI {
	t.Helper()
	cfg, err := clis.Default()
	testenv.Must(t, err)
	return cfg.CLIs
}
func reportThroughHooks(t *testing.T, h *harness, toolName string) {
	t.Helper()
	tool := h.poller.clis[toolName]
	tool.StatusHooks = builtinCLIs(t)["claude"].StatusHooks
	h.poller.clis[toolName] = tool
}
func (h *harness) refreshCmd() func() any {
	return func() any { h.poller.SetInput(h.showArchived, ""); return testPollMessage(h.poller.Step()) }
}
func (h *harness) applyCmd(t *testing.T, cmd func() any) {
	t.Helper()
	if cmd == nil {
		cmd = h.refreshCmd()
	}
	switch m := cmd().(type) {
	case errMsg:
		t.Fatal(m.err)
	case Snapshot:
		h.sessions = m.Sessions
		h.queuedMessages = m.QueuedMessages
	}
}
func (h *harness) sessionRows() []store.Session { return h.sessions }
func (h *harness) spawnSession(toolName, name, dir, group, prompt string, autoNamed, worktree bool) error {
	tool := h.cfg.CLIs[toolName]
	id := uuid.NewString()[:8]
	repo, branch := "", ""
	if worktree {
		var err error
		repo, err = h.gitDrv.RepoRoot(dir)
		if err != nil {
			return err
		}
		dir, branch, err = h.gitDrv.AddWorktree(repo, name, "")
		if err != nil {
			return err
		}
	}
	plan := launch.Assemble(tool, prompt, autoNamed, false)
	command, env, _, err := launch.Environment(h.hooks, toolName, tool, plan.Command, id, dir, time.Time{}, nil)
	if err != nil {
		return err
	}
	if err := h.tmux.Create(id, dir, command, env, 160, 30); err != nil {
		return err
	}
	now := time.Now()
	sess := store.Session{ID: id, Name: name, Tool: toolName, Cwd: dir, Group: group, Status: status.Starting, CreatedAt: now, LastStatusAt: now, TmuxSocket: h.tmux.SocketPath(), AgentSessionID: plan.AgentSessionID, WorktreeRepo: repo, WorktreeBranch: branch, PendingInputs: plan.PendingInputs, LaunchPrompt: plan.LaunchPrompt}
	if err := h.store.CreateSession(sess); err != nil {
		return err
	}
	h.sessions = append(h.sessions, sess)
	return nil
}
func createSession(t *testing.T, h *harness, name, dir, group string) {
	t.Helper()
	testenv.Must(t, h.spawnSession("claude", name, dir, group, "", false, false))
	h.applyCmd(t, nil)
}
func createSessionOn(t *testing.T, h *harness, name, tool, dir string) {
	t.Helper()
	testenv.Must(t, h.spawnSession(tool, name, dir, "", "", false, false))
	h.applyCmd(t, nil)
}
func createWorktreeSession(t *testing.T, h *harness, name, repo string) store.Session {
	t.Helper()
	testenv.Must(t, h.spawnSession("claude", name, repo, "", "", false, true))
	h.applyCmd(t, nil)
	for _, s := range h.sessions {
		if s.Name == name {
			return s
		}
	}
	t.Fatal("missing session")
	return store.Session{}
}
func seedRepo(t *testing.T) string {
	t.Helper()
	testenv.RequireGit(t)
	dir := filepath.Join(t.TempDir(), "repo")
	testenv.Must(t, os.MkdirAll(dir, 0o755))
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "seed.txt"), []byte("x"), 0o644))
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "test@test"},
		{"config", "user.name", "test"},
		{"add", "."},
		{"commit", "-m", "seed"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

// waitForPaneChild waits for a pane to run a named program, a step past
// the pane holding an agent: a shell counts as busy from the moment it
// forks, before the child has exec'd the program it was asked for.
func waitForPaneChild(t *testing.T, m *harness, sessID, name string) {
	t.Helper()
	var children []string
	if !testenv.WaitFor(10*time.Second, func() bool {
		if pid, err := m.tmux.PanePID(sessID); err == nil {
			children = sysstat.Trees([]int{pid})[pid].Children
			for _, child := range children {
				if filepath.Base(child) == name {
					return true
				}
			}
		}
		return false
	}) {
		t.Fatalf("pane never ran %s; children = %v", name, children)
	}
}

func assertPaneStayedOnSpawnPath(t *testing.T, m *harness, id, want string) {
	t.Helper()
	got, err := m.tmux.PaneCurrentPath(id)
	if err != nil {
		t.Fatalf("pane path: %v", err)
	}
	wantRes, err := filepath.EvalSymlinks(want)
	if err != nil {
		t.Fatalf("resolve spawn path %q: %v", want, err)
	}
	gotRes, err := filepath.EvalSymlinks(got)
	if err != nil {
		t.Fatalf("resolve pane cwd %q: %v", got, err)
	}
	if gotRes != wantRes {
		t.Fatalf("pane cwd = %q, want spawn path %q", got, want)
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

func sessionHasPendingInput(t *testing.T, m *harness, id, want string) bool {
	t.Helper()
	for _, input := range sessionPendingInputs(t, m, id) {
		if input == want || strings.Contains(input, want) {
			return true
		}
	}
	return false
}

func sessionPendingInputs(t *testing.T, h *harness, id string) []string {
	t.Helper()
	s, err := h.store.Get(id)
	testenv.Must(t, err)
	return s.PendingInputs
}

func writeName(t *testing.T, m *harness, id, name string) string {
	t.Helper()
	path := m.hooks.NameFile(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("hooks dir: %v", err)
	}
	request, err := hooks.NewRequestID()
	if err != nil {
		t.Fatalf("request id: %v", err)
	}
	if err := os.WriteFile(path, []byte(hooks.NameRequest(request, name)), 0o644); err != nil {
		t.Fatalf("write name file: %v", err)
	}
	return request
}

func waitForPane(t *testing.T, m *harness, id, marker string) {
	t.Helper()
	if err := m.tmux.SendText(id, marker); err != nil {
		t.Fatalf("send text: %v", err)
	}
	var pane string
	if !testenv.WaitFor(5*time.Second, func() bool {
		var err error
		pane, err = m.tmux.CapturePane(id)
		return err == nil && strings.Contains(pane, marker)
	}) {
		t.Fatalf("pane never showed %q, last capture: %q", marker, pane)
	}
}

// settledPane waits for the pane to hold every marker and stop changing.
// The markers come from the tty echo of what was pasted; the fixture tools
// consume their input and print only a fresh prompt.
func settledPane(t *testing.T, m *harness, sessionID string, markers ...string) string {
	t.Helper()
	// Two waits, not one. A paste still landing resets the quiet run, so
	// requiring the markers and the quiet in the same capture can burn
	// the whole deadline on a loaded runner: first wait for every marker
	// to have rendered, then for the pane to stop changing.
	var previous string
	if !testenv.WaitFor(60*time.Second, func() bool {
		pane, err := m.tmux.CapturePane(sessionID)
		testenv.Must(t, err)
		previous = pane
		return containsAll(pane, markers)
	}) {
		t.Fatalf("pane never showed %v:\n%s", markers, previous)
	}
	// The quiet run gets its own budget: markers rendering can eat most
	// of the first deadline on a loaded runner, and the few captures the
	// settle needs should not have to fit in whatever is left.
	settleDeadline := time.Now().Add(20 * time.Second)
	repeats := 0
	for time.Now().Before(settleDeadline) {
		pane, err := m.tmux.CapturePane(sessionID)
		testenv.Must(t, err)
		if pane == previous {
			repeats++
		} else {
			repeats = 0
		}
		previous = pane
		if repeats >= 3 {
			if !containsAll(previous, markers) {
				t.Fatalf("pane settled without %v:\n%s", markers, previous)
			}
			return previous
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("pane never settled holding %v:\n%s", markers, previous)
	return ""
}

// The envelope wraps at the pane width, and tmux wraps without inserting
// anything, so the unwrapped text is the joined rows.
func containsAll(pane string, markers []string) bool {
	flat := strings.ReplaceAll(ansi.Strip(pane), "\n", "")
	for _, marker := range markers {
		if !strings.Contains(flat, marker) {
			return false
		}
	}
	return true
}

type notifyRecorder struct {
	mu    sync.Mutex
	calls []notify.Event
}

func (r *notifyRecorder) fn() func(notify.Event) {
	return func(event notify.Event) {
		r.mu.Lock()
		r.calls = append(r.calls, event)
		r.mu.Unlock()
	}
}

func (r *notifyRecorder) all() []notify.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]notify.Event(nil), r.calls...)
}

// settle gives a delivery that should NOT happen a window to arrive before
// asserting the recorder stayed empty.
func settle() {
	time.Sleep(100 * time.Millisecond)
}

// fakeClaude replays frames captured from Claude Code 2.1.332 under the
// built-in claude pane rules. submit is the Enter after a paste that submits
// it, 0 for none; every other Enter leaves the paste in the composer with
// the caret at its start.
func fakeClaude(t *testing.T, layout string, submit int) config.CLI {
	t.Helper()
	return claudeStandIn(t, "2.1.332", fmt.Sprintf("%s %d", layout, submit))
}

// fakeClaudeHooked replays frames captured from Claude Code 2.1.335 behind a
// UserPromptSubmit hook of the user's that checks a prompt for delay
// seconds and blocks one carrying the word BLOCKME, and reports status
// through the hooks the manager generates for the session, as Claude Code
// does.
func fakeClaudeHooked(t *testing.T, delay int) config.CLI {
	t.Helper()
	tool := claudeStandIn(t, "2.1.335", fmt.Sprint(delay))
	tool.StatusHooks = builtinCLIs(t)["claude"].StatusHooks
	return tool
}

// claudeStandIn runs a release's fake-claude.sh under the built-in claude
// pane rules.
func claudeStandIn(t *testing.T, release, args string) config.CLI {
	t.Helper()
	frames, err := filepath.Abs(composerDir("claude", release))
	testenv.Must(t, err)
	command := fmt.Sprintf("sh %s %s %s", tmux.ShellQuote(filepath.Join(frames, "fake-claude.sh")), tmux.ShellQuote(frames), args)
	return paneRules(builtinCLIs(t)["claude"], command)
}

// paneRules is a built-in tool's pane rules under a stand-in command. The
// whole tool would bring its hooks, session id flags and MCP launch
// arguments, which no stand-in takes.
func paneRules(tool config.CLI, command string) config.CLI {
	return config.CLI{
		Adapter:          config.Adapter{Screen: tool.Screen},
		Command:          command,
		DefaultStatus:    tool.DefaultStatus,
		ActivityCutoff:   tool.ActivityCutoff,
		InputPrefix:      tool.InputPrefix,
		TurnEnd:          tool.TurnEnd,
		ChromeLine:       tool.ChromeLine,
		ChromeBlock:      tool.ChromeBlock,
		BlockedLine:      tool.BlockedLine,
		TrailingNote:     tool.TrailingNote,
		DialogFooter:     tool.DialogFooter,
		DialogQuestion:   tool.DialogQuestion,
		BusyLine:         tool.BusyLine,
		BusyFooter:       tool.BusyFooter,
		LimitLine:        tool.LimitLine,
		MessageStart:     tool.MessageStart,
		ToolResult:       tool.ToolResult,
		UserEcho:         tool.UserEcho,
		InputPlaceholder: tool.InputPlaceholder,
		Rules:            tool.Rules,
	}
}

// composerFrame names the composer frames captured from one release of a
// built-in tool, under clis/<tool>/testdata/composer/<version>.
type composerFrame struct {
	tool, version string
}

func composerDir(tool, version string) string {
	return filepath.Join("..", "..", "clis", tool, "testdata", "composer", version)
}

func composerFrames(t *testing.T) []composerFrame {
	t.Helper()
	captured, err := filepath.Glob(filepath.Join(composerDir("*", "*"), "carets"))
	testenv.Must(t, err)
	if len(captured) < 7 {
		t.Fatalf("composers to replay = %q, want the seven captured so far", captured)
	}
	frames := make([]composerFrame, len(captured))
	for i, carets := range captured {
		release := filepath.Dir(carets)
		frames[i] = composerFrame{tool: filepath.Base(filepath.Join(release, "..", "..", "..")), version: filepath.Base(release)}
	}
	return frames
}

// claudeNoColor holds Claude Code's composer as it draws it under NO_COLOR,
// beside the colored frames.
var claudeNoColor = composerFrame{"claude", "2.1.335"}

// replay is the test tool that starts on one of these frames.
func (f composerFrame) replay(start string) string {
	return f.tool + "-" + f.version + "-" + start
}

// lastLine is the last text a captured frame shows.
func (f composerFrame) lastLine(t *testing.T, frame string) string {
	t.Helper()
	drawn, err := os.ReadFile(filepath.Join(composerDir(f.tool, f.version), frame+".txt"))
	testenv.Must(t, err)
	lines := strings.Split(strings.TrimSpace(ansi.Strip(string(drawn))), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

// replayComposer replays a tool's captured composer under its built-in pane
// rules, starting on the frame start.
func replayComposer(t *testing.T, frames composerFrame, start string) config.CLI {
	t.Helper()
	dir, err := filepath.Abs(composerDir(frames.tool, frames.version))
	testenv.Must(t, err)
	script, err := filepath.Abs(filepath.Join("testdata", "replay-composer.sh"))
	testenv.Must(t, err)
	return paneRules(builtinCLIs(t)[frames.tool], fmt.Sprintf("sh %s %s %s", tmux.ShellQuote(script), tmux.ShellQuote(dir), start))
}

func TestReplayComposerReadsAByteStream(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	dd, err := exec.LookPath("dd")
	testenv.Must(t, err)
	for _, size := range []int{65536, 1} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			dir := t.TempDir()
			command := "#!/bin/sh\nexec " + tmux.ShellQuote(dd) + " bs=" + strconv.Itoa(size) + " count=1\n"
			testenv.Must(t, os.WriteFile(filepath.Join(dir, "dd"), []byte(command), 0o755))
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "sh", "testdata/replay-composer.sh", composerDir("pi", "1.8.0"), "composer-empty")
			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
			cmd.Stdin = strings.NewReader("\x1b[200~hello\rworld\x1b[201~\r\r")
			var output, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &output, &stderr
			cmd.WaitDelay = time.Second
			if err := cmd.Run(); err != nil {
				t.Fatalf("replay: %v\n%s\n%s", err, stderr.String(), output.String())
			}
			frames := strings.Split(output.String(), "\x1b[2J\x1b[H")
			if len(frames) != 4 || !strings.Contains(frames[2], capturedDraft) || strings.Contains(frames[3], capturedDraft) {
				t.Fatalf("want empty, pasted, submitted frames, got:\n%s", output.String())
			}
		})
	}
}
