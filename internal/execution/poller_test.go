package execution

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/clis"
	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/testfixture"
	"github.com/YoanWai/agent-manager/internal/tmux"
	"github.com/charmbracelet/x/ansi"
)

func newTestPollerWithSession(t *testing.T) (*Runner, store.Session) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	sess := store.Session{ID: "sess-1", Name: "one", Tool: "codex", Cwd: t.TempDir(), Group: "g", Status: "idle"}
	testenv.Must(t, st.CreateSession(sess))
	got, err := st.Get(sess.ID)
	testenv.Must(t, err)

	hookManager := hooks.NewManager(t.TempDir())
	p := &Runner{store: st, hooks: hookManager}
	return p, got
}

func TestPollerAppliesPendingReviewRepo(t *testing.T) {
	p, sess := newTestPollerWithSession(t)
	path := p.hooks.ReviewRepoFile(sess.ID)
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	testenv.Must(t, os.WriteFile(path, []byte("/repos/alpha"), 0o644))
	testenv.Must(t, p.applyPendingReviewRepo(&sess))
	got, err := p.store.ReviewRepo(sess.ID)
	testenv.Must(t, err)
	if got != "/repos/alpha" {
		t.Fatalf("stored review repo = %q, want /repos/alpha", got)
	}
	if _, found := p.hooks.ReadReviewRepo(sess.ID); found {
		t.Fatal("mailbox should be consumed")
	}
}

func TestPollerAppliesPendingReviewBase(t *testing.T) {
	p, sess := newTestPollerWithSession(t)
	path := p.hooks.ReviewBaseFile(sess.ID)
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	testenv.Must(t, os.WriteFile(path, []byte("/repos/alpha\nmain\n"), 0o644))
	testenv.Must(t, p.applyPendingReviewBase(&sess))
	got, err := p.store.ReviewBase(sess.ID, "/repos/alpha")
	testenv.Must(t, err)
	if got != "main" {
		t.Fatalf("stored review base = %q, want main", got)
	}
	if _, _, found := p.hooks.ReadReviewBase(sess.ID); found {
		t.Fatal("mailbox should be consumed")
	}
}

// An empty ref line clears the stored base, and the mailbox is still consumed.
func TestPollerAppliesReviewBaseClear(t *testing.T) {
	p, sess := newTestPollerWithSession(t)
	testenv.Must(t, p.store.SetReviewBase(sess.ID, "/repos/alpha", "main"))
	path := p.hooks.ReviewBaseFile(sess.ID)
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	testenv.Must(t, os.WriteFile(path, []byte("/repos/alpha\n"), 0o644))
	testenv.Must(t, p.applyPendingReviewBase(&sess))
	got, err := p.store.ReviewBase(sess.ID, "/repos/alpha")
	testenv.Must(t, err)
	if got != "" {
		t.Fatalf("review base after clear = %q, want empty", got)
	}
	if _, _, found := p.hooks.ReadReviewBase(sess.ID); found {
		t.Fatal("mailbox should be consumed")
	}
}

func TestPendingRenameForADeletedSessionDoesNotFailThePoll(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "doomed", t.TempDir(), "")
	sess := m.sessionRows()[0]

	// The manager deleted the row while this poll pass still held it.
	if err := m.store.Delete(sess.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	request := writeName(t, m, sess.ID, "renamed")

	if err := m.poller.applyPendingRename(&sess); err != nil {
		t.Fatalf("rename of a deleted session should not fail the pass: %v", err)
	}
	if _, _, found := m.hooks.ReadName(sess.ID); found {
		t.Fatal("the name file should be consumed instead of retried every poll")
	}
	// The agent that asked hears that the row went away rather than a
	// success for a session that no longer exists.
	verdict, found, err := m.hooks.ReadNameResult(sess.ID, request)
	if err != nil || !found || verdict.Refusal == nil || !strings.Contains(verdict.Refusal.Error(), "session no longer exists") {
		t.Fatalf("result = %+v, %v, %v; want the refusal", verdict, found, err)
	}
}

// A group renamed by another writer after this pass listed the sessions,
// such as rename-group over SSH, is the group the renamed pane's label shows.
func TestPendingRenameLabelsThePaneWithTheGroupAsStoredNow(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "worker", t.TempDir(), "web")
	sess := m.sessionRows()[0]
	if err := m.store.RenameGroup("web", "api"); err != nil {
		t.Fatalf("rename group: %v", err)
	}
	writeName(t, m, sess.ID, "renamed")

	if err := m.poller.applyPendingRename(&sess); err != nil {
		t.Fatalf("rename: %v", err)
	}
	out, err := exec.Command(tmux.Binary, tmux.SocketArgs(m.tmux.SocketName(), "show-options", "-v", "-t", "am_"+sess.ID, "status-left")...).CombinedOutput()
	if err != nil {
		t.Fatalf("status-left: %v: %s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != sessioncmd.SessionLabel("api", "renamed") {
		t.Fatalf("status-left = %q, want the group as stored now", got)
	}
}

// A rename-session that landed after this pass listed the sessions moved
// the branch; the agent's own rename starts from the branch that one left.
func TestPendingRenameStartsFromTheBranchAsStoredNow(t *testing.T) {
	m := buildModel(t)
	spawned := createWorktreeSession(t, m, "first", seedRepo(t))
	if _, err := sessioncmd.ApplyName(m.gitDrv, m.store, spawned.ID, "second"); err != nil {
		t.Fatalf("rename meanwhile: %v", err)
	}
	writeName(t, m, spawned.ID, "third")

	sess := spawned
	if err := m.poller.applyPendingRename(&sess); err != nil {
		t.Fatalf("rename: %v", err)
	}
	stored, err := m.store.Get(spawned.ID)
	if err != nil || stored.Name != "third" || stored.WorktreeBranch != "am/third" || sess.WorktreeBranch != "am/third" {
		t.Fatalf("stored %+v, pass copy branch %q (%v); want both on am/third", stored, sess.WorktreeBranch, err)
	}
	if head := testenv.GitOutput(t, spawned.Cwd, "rev-parse", "--abbrev-ref", "HEAD"); head != "am/third" {
		t.Fatalf("HEAD = %q, want am/third", head)
	}
}

// The agent asking for the name this pass read, after a rename-session gave
// the row another, still gets that name: the verdict says what is stored.
func TestPendingRenameToTheNameThePassReadStillApplies(t *testing.T) {
	m := buildModel(t)
	spawned := createWorktreeSession(t, m, "first", seedRepo(t))
	if _, err := sessioncmd.ApplyName(m.gitDrv, m.store, spawned.ID, "second"); err != nil {
		t.Fatalf("rename meanwhile: %v", err)
	}
	request := writeName(t, m, spawned.ID, "first")

	sess := spawned
	if err := m.poller.applyPendingRename(&sess); err != nil {
		t.Fatalf("rename: %v", err)
	}
	stored, err := m.store.Get(spawned.ID)
	if err != nil || stored.Name != "first" || stored.WorktreeBranch != "am/first" {
		t.Fatalf("stored %+v (%v), want first on am/first", stored, err)
	}
	verdict, found, err := m.hooks.ReadNameResult(spawned.ID, request)
	if err != nil || !found || verdict.Refusal != nil || verdict.Applied != "first" {
		t.Fatalf("result = %+v, %v, %v; want first applied", verdict, found, err)
	}
}

func TestPendingRenameKeepsTheWorktreeDirectory(t *testing.T) {
	m := buildModel(t)
	repo := seedRepo(t)
	spawned := createWorktreeSession(t, m, "claude-7a72", repo)
	writeName(t, m, spawned.ID, "audit the poller")

	sess := spawned
	if err := m.poller.applyPendingRename(&sess); err != nil {
		t.Fatalf("rename: %v", err)
	}

	if sess.Cwd != spawned.Cwd || sess.WorktreeBranch != "am/audit-the-poller" {
		t.Fatalf("session did not keep its path and follow the branch: %+v", sess)
	}
	if sess.Name != "audit the poller" {
		t.Fatalf("name = %q", sess.Name)
	}
	stored, err := m.store.Get(spawned.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.Cwd != spawned.Cwd || stored.WorktreeBranch != "am/audit-the-poller" || stored.Name != "audit the poller" {
		t.Fatalf("store did not keep the path and follow the name: %+v", stored)
	}
	if _, err := os.Stat(spawned.Cwd); err != nil {
		t.Fatalf("worktree directory moved: %v", err)
	}
	if _, _, found := m.hooks.ReadName(spawned.ID); found {
		t.Fatal("the name file should be consumed")
	}
	assertPaneStayedOnSpawnPath(t, m, spawned.ID, spawned.Cwd)
}

func TestPendingRenameLetsAgentKeepWorking(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	repo := seedRepo(t)
	spawned := createWorktreeSession(t, m, "claude-7a72", repo)

	tmp := t.TempDir()
	goFile := filepath.Join(tmp, "go")
	outFile := filepath.Join(tmp, "out")
	logFile := filepath.Join(spawned.Cwd, "agent.log")
	cmd := exec.Command("sh", "-c", `exec 3>>agent.log
while [ ! -f "$1" ]; do
  git status --porcelain >&3 || exit 1
  git rev-parse --abbrev-ref HEAD >&3 || exit 1
  sleep 0.05
done
echo still-working > wip.txt
git add wip.txt
git commit --author="test <test@test>" -m "agent kept working" >/dev/null
git rev-parse --abbrev-ref HEAD > "$2"
pwd >> "$2"`, "agent", goFile, outFile)
	cmd.Dir = spawned.Cwd
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	waited := make(chan error, 1)
	go func() { waited <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	if !testenv.WaitFor(2*time.Second, func() bool {
		_, err := os.Stat(logFile)
		return err == nil
	}) {
		t.Fatal("agent loop never started")
	}

	writeName(t, m, spawned.ID, "audit the poller")
	sess := spawned
	if err := m.poller.applyPendingRename(&sess); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if err := os.WriteFile(goFile, []byte("x"), 0o644); err != nil {
		t.Fatalf("release process: %v", err)
	}
	select {
	case err := <-waited:
		if err != nil {
			t.Fatalf("agent after rename: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not finish after rename")
	}

	if _, err := os.Stat(filepath.Join(spawned.Cwd, "wip.txt")); err != nil {
		t.Fatalf("spawn-time path lost the agent's write: %v", err)
	}
	assertPaneStayedOnSpawnPath(t, m, spawned.ID, spawned.Cwd)
	head, err := exec.Command("git", "-C", spawned.Cwd, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(head)) != "am/audit-the-poller" {
		t.Fatalf("spawn-time path HEAD = %q err=%v", strings.TrimSpace(string(head)), err)
	}
}

func TestPendingRenameOnATakenWorktreeNameStopsAfterOneReport(t *testing.T) {
	m := buildModel(t)
	repo := seedRepo(t)
	spawned := createWorktreeSession(t, m, "mover", repo)
	createWorktreeSession(t, m, "taken", repo)
	request := writeName(t, m, spawned.ID, "taken")

	sess := spawned
	if err := m.poller.applyPendingRename(&sess); err == nil {
		t.Fatal("a taken worktree name should report why")
	}
	if _, _, found := m.hooks.ReadName(spawned.ID); found {
		t.Fatal("the name file must be consumed so later polls are not stuck on it")
	}
	stored, err := m.store.Get(spawned.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.Name != "mover" || stored.Cwd != spawned.Cwd || stored.WorktreeBranch != spawned.WorktreeBranch {
		t.Fatalf("refused rename still moved something: %+v", stored)
	}
	verdict, found, err := m.hooks.ReadNameResult(spawned.ID, request)
	if err != nil || !found || verdict.Refusal == nil || verdict.Requested != "taken" || !strings.Contains(verdict.Refusal.Error(), "branch already exists") {
		t.Fatalf("the agent that asked must hear the refusal: %+v found=%v err=%v", verdict, found, err)
	}

	// The next poll runs clean, so one bad name does not stall the loop.
	if err := m.poller.applyPendingRename(&sess); err != nil {
		t.Fatalf("second pass: %v", err)
	}
}

func TestPendingRenameReportsTheAppliedName(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "claude-7a72", t.TempDir(), "")
	sess := m.sessionRows()[0]
	request := writeName(t, m, sess.ID, "audit   the poller")

	if err := m.poller.applyPendingRename(&sess); err != nil {
		t.Fatalf("rename: %v", err)
	}
	verdict, found, err := m.hooks.ReadNameResult(sess.ID, request)
	if err != nil || !found || verdict.Refusal != nil || verdict.Applied != "audit the poller" || verdict.Requested != "audit the poller" {
		t.Fatalf("result = %+v, %v, %v; want the asked and applied names", verdict, found, err)
	}
}

// A session whose agent has checked out another branch, or sits detached
// mid-rebase, still takes its new name: the am/ branch is left as it is,
// the way a hand-renamed one is.
func TestPendingRenameOnAWorktreeOffItsBranchTakesTheName(t *testing.T) {
	cases := []struct {
		label    string
		leave    []string
		wantHead string
	}{
		{"switched", []string{"switch", "-c", "pr-11442"}, "pr-11442"},
		{"detached", []string{"checkout", "--detach"}, "HEAD"},
	}
	for _, testCase := range cases {
		t.Run(testCase.label, func(t *testing.T) {
			m := buildModel(t)
			repo := seedRepo(t)
			spawned := createWorktreeSession(t, m, "pr-11442-rebase", repo)
			runGit(t, spawned.Cwd, testCase.leave...)
			before := testenv.GitOutput(t, spawned.Cwd, "rev-parse", "HEAD")
			request := writeName(t, m, spawned.ID, "SCT-11-cpu-perf")

			sess := spawned
			if err := m.poller.applyPendingRename(&sess); err != nil {
				t.Fatalf("rename: %v", err)
			}
			stored, err := m.store.Get(spawned.ID)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			if stored.Name != "SCT-11-cpu-perf" {
				t.Fatalf("name = %q, want the new name", stored.Name)
			}
			if stored.WorktreeBranch != spawned.WorktreeBranch || stored.Cwd != spawned.Cwd {
				t.Fatalf("a worktree off its branch must be left alone: %+v", stored)
			}
			if head := testenv.GitOutput(t, spawned.Cwd, "rev-parse", "--abbrev-ref", "HEAD"); head != testCase.wantHead {
				t.Fatalf("checkout = %q, want %q", head, testCase.wantHead)
			}
			if after := testenv.GitOutput(t, spawned.Cwd, "rev-parse", "HEAD"); after != before {
				t.Fatalf("the worktree moved from %q to %q", before, after)
			}
			verdict, found, err := m.hooks.ReadNameResult(spawned.ID, request)
			if err != nil || !found || verdict.Refusal != nil || verdict.Applied != "SCT-11-cpu-perf" || verdict.Requested != "SCT-11-cpu-perf" {
				t.Fatalf("result = %+v, %v, %v", verdict, found, err)
			}
		})
	}
}

// A verdict the manager cannot write keeps the rename claimed, so the
// agent waiting on it hears the answer on a later poll instead of timing
// out on a rename that was in fact applied.
func TestPendingRenameKeepsItsClaimUntilTheVerdictLands(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "claude-7a72", t.TempDir(), "")
	sess := m.sessionRows()[0]
	request := writeName(t, m, sess.ID, "audit the poller")
	// A directory in the verdict's place is what an unwritable result
	// looks like from here: the claim is still takeable, the answer is not.
	blocked := m.hooks.NameResultFile(sess.ID, request)
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatalf("block the result: %v", err)
	}

	if err := m.poller.applyPendingRename(&sess); err == nil {
		t.Fatal("a verdict that cannot be written should fail the pass")
	}
	stored, err := m.store.Get(sess.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if stored.Name != "audit the poller" {
		t.Fatalf("name = %q, want the rename applied", stored.Name)
	}

	if err := os.Remove(blocked); err != nil {
		t.Fatalf("unblock: %v", err)
	}
	if err := m.poller.applyPendingRename(&sess); err != nil {
		t.Fatalf("second pass: %v", err)
	}
	verdict, found, err := m.hooks.ReadNameResult(sess.ID, request)
	if err != nil || !found || verdict.Refusal != nil || verdict.Requested != "audit the poller" || verdict.Applied != "audit the poller" {
		t.Fatalf("result = %+v, %v, %v; want the answer the first pass could not write", verdict, found, err)
	}
	if _, _, found, _ := m.hooks.ClaimName(sess.ID); found {
		t.Fatal("the answered rename should no longer be claimed")
	}
}

func writeHookStatus(t *testing.T, m *harness, id, state string) {
	t.Helper()
	path := m.hooks.StatusFile(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir hooks dir: %v", err)
	}
	if err := os.WriteFile(path, []byte(state), 0o644); err != nil {
		t.Fatalf("write hook status: %v", err)
	}
}

func deriveStatus(t *testing.T, m *harness, sess store.Session, pane string, agentAlive bool) string {
	t.Helper()
	got, err := m.poller.derivePaneStatus(sess, pane, agentAlive, map[string]uint64{})
	if err != nil {
		t.Fatalf("derivePaneStatus: %v", err)
	}
	return got
}

func TestHookStatusDerivesFinishedAndIdleWhenAcked(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked01", Tool: "claude-hooked"}
	pane := "some output\n❯ \n"
	writeHookStatus(t, m, sess.ID, status.Finished)

	if got := deriveStatus(t, m, sess, pane, true); got != status.Finished {
		t.Fatalf("hook finished should derive finished, got %q", got)
	}

	sess.Acked = true
	if got := deriveStatus(t, m, sess, pane, true); got != status.Idle {
		t.Fatalf("acked hook finished should derive idle, got %q", got)
	}
}

func TestHookWorkingWinsOverUnmatchedPane(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked02", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Working)

	pane := "plain streaming text no rule matches\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Working {
		t.Fatalf("hook working should win, got %q", got)
	}
}

func TestHookFinishedUpgradesToWaitingOnQuestionTurn(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked03", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Finished)

	pane := "Do you want me to proceed?\n\n✻ Baked for 5s\n\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Waiting {
		t.Fatalf("question turn should upgrade hook finished to waiting, got %q", got)
	}
}

func TestHookFinishedUpgradesToErroredOnErrorLine(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked04", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Finished)

	pane := "error: something broke\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Errored {
		t.Fatalf("error line should upgrade hook finished to errored, got %q", got)
	}
}

func TestHookWorkingUpgradesToWaitingOnPaneMatch(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked05", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Working)

	pane := "Enter to confirm\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Waiting {
		t.Fatalf("waiting pane verdict should upgrade hook working, got %q", got)
	}
}

func TestHookWorkingReconcilesToFinishedOnEndedTurn(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked07", Tool: "claude-hooked", Status: status.Working}
	writeHookStatus(t, m, sess.ID, status.Working)

	pane := "here is the result\n\n✻ Baked for 5s\n\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Finished {
		t.Fatalf("stale working hook over an ended turn should reconcile to finished, got %q", got)
	}
}

func TestHookWorkingReconcilesPastClaudeUpdateBanner(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	reportThroughHooks(t, m, "claude")
	sess := store.Session{ID: "hooked-update", Tool: "claude", Status: status.Working}

	for _, notice := range []string{
		"✔ Update installed · Restart to update",
		strings.Repeat(" ", 70) + "✔ Update installed · /restart to apply",
		strings.Repeat(" ", 57) + "tmux focus-events off · add 'set -g focus-events on' to ~/.tmux.conf and reattach for focus tracking",
		"  tmux focus-events off · add 'set -g focus-events on' to ~/.tmux.conf and reattach for focus tracki…",
	} {
		for _, c := range []struct {
			hook, reply string
			want        string
		}{
			{status.Working, "done", status.Finished},
			{status.Finished, "  shall I go on?", status.Waiting},
			{status.Finished, "  I will go on.", status.Finished},
		} {
			writeHookStatus(t, m, sess.ID, c.hook)
			pane := c.reply + "\n\n✻ Sautéed for 9m 14s · done 15:43\n" + notice +
				"\n────\n❯\u00a0\n────\n  ⏵⏵ auto mode on (shift+tab to cycle)"
			if got := deriveStatus(t, m, sess, pane, true); got != c.want {
				t.Errorf("%q under %q = %q, want %q", notice, c.reply, got, c.want)
			}
		}
	}
}

// Claude fires Stop when the main agent stops responding, so a turn that
// leaves background agents running reports finished while they work. The
// pane still shows the wait, and that verdict has to win.
func TestHookErroredReconcilesToPaneVerdict(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked-err", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Errored)

	if got := deriveStatus(t, m, sess, "Enter to confirm\n❯ \n", true); got != status.Waiting {
		t.Fatalf("waiting pane should override hook errored, got %q", got)
	}
	if got := deriveStatus(t, m, sess,
		"⏺ Security agent done. 2 left.\n✻ Waiting for 2 background agents to finish\n❯ \n", true); got != status.Working {
		t.Fatalf("working pane should override hook errored, got %q", got)
	}
	if got := deriveStatus(t, m, sess, "here is the result\n\n✻ Baked for 5s\n\n❯ \n", true); got != status.Errored {
		t.Fatalf("finished pane should keep hook errored, got %q", got)
	}
}

func TestHookFinishedUpgradesToErroredOnUsageLimit(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked-limit", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Finished)

	pane := "  ⎿  You've hit your weekly limit · resets 1am (Asia/Jerusalem)\n\n" +
		"✻ Churned for 2h 0m 54s\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Errored {
		t.Fatalf("a usage limit should read as errored, got %q", got)
	}
}

func TestHookFinishedUpgradesToWorkingWhileBackgroundAgentsRun(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked08", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Finished)

	pane := "⏺ Security agent done. 2 left.\n✻ Waiting for 2 background agents to finish\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Working {
		t.Fatalf("background agents still running should upgrade hook finished to working, got %q", got)
	}

	sess.Acked = true
	if got := deriveStatus(t, m, sess, pane, true); got != status.Working {
		t.Fatalf("an acked session with background agents running should still read working, got %q", got)
	}
}

// A background shell can run long after the agent is done with it, so it
// never holds a session working once the turn that started it ends.
func TestHookFinishedStandsWhileBackgroundShellsRun(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked10", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Finished)

	pane := "⏺ ok\n✻ Worked for 3s · 1 shell still running\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Finished {
		t.Fatalf("a running background shell should leave hook finished standing, got %q", got)
	}
}

// The wait line disappears once the agents drain, and the completed turn
// below it must settle back to the hook's own verdict.
func TestHookFinishedStaysFinishedOnceBackgroundAgentsDrain(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked09", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Finished)

	pane := "⏺ all agents reported\n✻ Worked for 5s\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Finished {
		t.Fatalf("drained background agents should read finished, got %q", got)
	}
}

func TestStaleHookFileFallsBackToPaneRules(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "hooked06", Tool: "claude-hooked"}
	writeHookStatus(t, m, sess.ID, status.Working)

	pane := "shell prompt after a crash\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, false); got != status.Idle {
		t.Fatalf("dead agent should fall back to pane rules, got %q", got)
	}
	if _, ok := m.hooks.Read(sess.ID); ok {
		t.Fatal("stale hook status file should be removed")
	}
}

func seedRegionHash(t *testing.T, m *harness, sess store.Session, pane string) {
	t.Helper()
	region, ok := m.poller.engine.ActivityRegion(sess.Tool, m.poller.engine.Plain(sess.Tool, pane))
	if !ok {
		t.Fatal("pane should have an activity region")
	}
	m.poller.paneHashes = map[string]uint64{sess.ID: hashString(m.poller.engine.RegionContent(sess.Tool, region))}
}

func disableQuietEndGrace(t *testing.T) {
	t.Helper()
	prev := quietEndGrace
	quietEndGrace = 0
	t.Cleanup(func() { quietEndGrace = prev })
}

func disableStuckEndGrace(t *testing.T) {
	t.Helper()
	prev := stuckEndGrace
	stuckEndGrace = 0
	t.Cleanup(func() { stuckEndGrace = prev })
}

func defaultEngine(t *testing.T, m *harness) {
	t.Helper()
	cfg, err := clis.Default()
	if err != nil {
		t.Fatalf("default config: %v", err)
	}
	engine, err := status.NewEngine(cfg)
	if err != nil {
		t.Fatalf("status engine: %v", err)
	}
	m.poller.engine = engine
}

func TestQuietPaneAfterWorkingDerivesFinished(t *testing.T) {
	disableQuietEndGrace(t)
	m := buildModel(t)
	sess := store.Session{ID: "quiet01", Tool: "claude-hooked", Status: status.Working}
	pane := "final answer with no turn marker\n❯ \n"
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Finished {
		t.Fatalf("quiet pane after working should derive finished, got %q", got)
	}
}

func TestQuietCodexPaneQuotingInterruptHintDerivesFinished(t *testing.T) {
	disableQuietEndGrace(t)
	m := buildModel(t)
	defaultEngine(t, m)
	sess := store.Session{ID: "quiet-codex", Tool: "codex", Status: status.Working}
	pane := "Output:\n\ntool: mytool\nresult: working\npattern: esc to interrupt\ndefault: idle\n\n› Summarize recent commits\n"
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Finished {
		t.Fatalf("quiet Codex pane quoting its interrupt hint should derive finished, got %q", got)
	}
}

func TestQuietPaneHoldsWorkingUntilGrace(t *testing.T) {
	prev := quietEndGrace
	quietEndGrace = time.Hour
	t.Cleanup(func() { quietEndGrace = prev })
	m := buildModel(t)
	sess := store.Session{ID: "quiet-hold", Tool: "claude-hooked", Status: status.Working}
	pane := "final answer with no turn marker\n❯ \n"
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Working {
		t.Fatalf("first quiet poll within grace should stay working, got %q", got)
	}
}

func TestQuietPaneEndingOnQuestionDerivesWaiting(t *testing.T) {
	disableQuietEndGrace(t)
	m := buildModel(t)
	sess := store.Session{ID: "quiet02", Tool: "claude-hooked", Status: status.Working}
	pane := "Which of the two options do you prefer?\n❯ \n"
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Waiting {
		t.Fatalf("quiet pane ending on a question should derive waiting, got %q", got)
	}
}

func TestQuietPaneAfterIdleStaysIdle(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "quiet03", Tool: "claude-hooked", Status: status.Idle}
	pane := "old transcript text\n❯ \n"
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Idle {
		t.Fatalf("quiet pane after idle should stay idle, got %q", got)
	}
}

// An opencode turn that hangs keeps its footer spinning, which reads as
// working forever. Once the pane stops changing for the stuck grace the
// quiet-region path settles it from the region's own last content line.
func TestStuckOpencodeSpinnerSettlesFinished(t *testing.T) {
	disableStuckEndGrace(t)
	m := buildModel(t)
	defaultEngine(t, m)
	sess := store.Session{ID: "stuck-oc", Tool: "opencode", Status: status.Working}
	pane := "⠋ Thinking\n┃\n╹▀▀▀▀\n■■■⬝⬝⬝⬝⬝  esc interrupt\n"
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Finished {
		t.Fatalf("stuck spinner past the grace should settle finished, got %q", got)
	}
}

func TestStuckSpinnerHoldsWorkingUntilGrace(t *testing.T) {
	prev := stuckEndGrace
	stuckEndGrace = time.Hour
	t.Cleanup(func() { stuckEndGrace = prev })
	m := buildModel(t)
	defaultEngine(t, m)
	sess := store.Session{ID: "stuck-hold", Tool: "opencode", Status: status.Working}
	pane := "⠋ Thinking\n┃\n╹▀▀▀▀\n■■■⬝⬝⬝⬝⬝  esc interrupt\n"
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Working {
		t.Fatalf("matched spinner within the grace should stay working, got %q", got)
	}
}

// A rule-matched working verdict wins over a resting stored status: a
// session that already read finished or waiting but whose newest turn now
// matches a working rule is working again, on the first stable observation.
func TestMatchedWorkingWinsOverRestingStatus(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	pane := "⠋ Thinking\n┃\n╹▀▀▀▀\n■■■⬝⬝⬝⬝⬝  esc interrupt\n"
	for i, stored := range []string{status.Finished, status.Waiting} {
		sess := store.Session{ID: fmt.Sprintf("win-%d", i), Tool: "opencode", Status: stored}
		seedRegionHash(t, m, sess, pane)
		if got := deriveStatus(t, m, sess, pane, true); got != status.Working {
			t.Fatalf("stored %s with a matched working pane should read working, got %q", stored, got)
		}
	}
}

// A tool without turn_end matches its rules over the whole pane, so a pane
// can flip from unmatched to rule-matched working while the activity-region
// hash stays put (the change lives below the cutoff, as gemini's status line
// does). The stuck grace must start fresh rather than inherit the unmatched
// quiet timer.
func TestMatchedWorkingAfterQuietRestartsGrace(t *testing.T) {
	prevQuiet, prevStuck := quietEndGrace, stuckEndGrace
	quietEndGrace = time.Hour
	stuckEndGrace = time.Nanosecond
	t.Cleanup(func() {
		quietEndGrace = prevQuiet
		stuckEndGrace = prevStuck
	})
	m := buildModel(t)
	defaultEngine(t, m)
	sess := store.Session{ID: "flip-gemini", Tool: "gemini", Status: status.Working}
	quietPane := "completed output\n> \n"
	spinnerPane := "completed output\n> \nesc to cancel\n"
	seedRegionHash(t, m, sess, quietPane)
	if got := deriveStatus(t, m, sess, quietPane, true); got != status.Working {
		t.Fatalf("quiet unmatched pane within its grace should stay working, got %q", got)
	}
	if got := deriveStatus(t, m, sess, spinnerPane, true); got != status.Working {
		t.Fatalf("a fresh stuck grace should hold working, got %q", got)
	}
}

// pi anchors its activity region at the pane origin, so the region never
// changes and the spinner animates below it. The stuck grace restarts on
// any pane change, and only a pane frozen for the whole grace settles.
func TestSpinnerAnimatingBelowTheRegionStaysWorking(t *testing.T) {
	prev := stuckEndGrace
	stuckEndGrace = time.Minute
	t.Cleanup(func() { stuckEndGrace = prev })
	m := buildModel(t)
	defaultEngine(t, m)
	sess := store.Session{ID: "anim-pi", Tool: "pi", Status: status.Working}
	footer := "\n──────────────────────────────\n~/dev/project (main)\n↑116 ↓26k $2.862 (sub) 6.2%/1.0M (auto)\n"
	still := "── ⠋ Working ─────────────────" + footer
	moved := "── ⠹ Working ─────────────────" + footer
	seedRegionHash(t, m, sess, still)
	expired := quietTimer{since: time.Now().Add(-2 * time.Minute), stuck: true, pane: hashString(still)}
	m.poller.quietSince[sess.ID] = expired
	if got := deriveStatus(t, m, sess, moved, true); got != status.Working {
		t.Fatalf("a spinner frame change past the grace should restart it and stay working, got %q", got)
	}
	m.poller.quietSince[sess.ID] = expired
	if got := deriveStatus(t, m, sess, still, true); got != status.Finished {
		t.Fatalf("a pane frozen for the whole grace should settle finished, got %q", got)
	}
}

func setStuckEndGrace(t *testing.T, grace time.Duration) {
	t.Helper()
	prev := stuckEndGrace
	stuckEndGrace = grace
	t.Cleanup(func() { stuckEndGrace = prev })
}

func expireQuietTimer(t *testing.T, m *harness, sess store.Session) {
	t.Helper()
	timer, ok := m.poller.quietSince[sess.ID]
	if !ok {
		t.Fatal("the stuck grace should be running")
	}
	timer.since = timer.since.Add(-2 * stuckEndGrace)
	m.poller.quietSince[sess.ID] = timer
}

func turnEndedState(t *testing.T, m *harness, tool, pane string) string {
	t.Helper()
	region, ok := m.poller.engine.ActivityRegion(tool, m.poller.engine.Plain(tool, pane))
	if !ok {
		t.Fatalf("%s pane should have an activity region", tool)
	}
	return m.poller.engine.TurnEndedState(tool, region)
}

// Copilot's scrollbar runs down the last column of every transcript row, so
// a question it ends a turn on only reads as one once the column is gone.
func TestCopilotQuestionUnderScrollbarEndsWaiting(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	disableQuietEndGrace(t)
	data, err := os.ReadFile(filepath.Join("..", "..", "clis", "copilot", "testdata", "panes", "1.0.114", "question.txt"))
	testenv.Must(t, err)
	pane := string(data)
	sess := store.Session{ID: "copilot1", Tool: "copilot", Status: status.Working}
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Waiting {
		t.Fatalf("a settled turn ending on a question = %q, want waiting", got)
	}
}

// A cut codex status row hides its timer, so only the shimmer's colours move.
func TestCodexCutOffRowShimmerStaysWorkingPastStuckGrace(t *testing.T) {
	setStuckEndGrace(t, time.Minute)
	m := buildModel(t)
	defaultEngine(t, m)
	turn := "› fix the flaky scheduler test\n\n• Running make test-all\n  └ === RUN   TestIntegration\n\n"
	composer := "\n› Ask Codex to do anything\n\n  GPT-5.6-Sol default · ~/src/scheduler\n"
	frames := []string{
		turn + "\x1b[1m• \x1b[22m\x1b[38;5;255mWork\x1b[38;5;245ming\x1b[39m (13m 05s • es…\n" + composer,
		turn + "\x1b[1m• \x1b[22m\x1b[38;5;245mWork\x1b[38;5;255ming\x1b[39m (13m 05s • es…\n" + composer,
	}
	if ansi.Strip(frames[0]) != ansi.Strip(frames[1]) {
		t.Fatal("the shimmer frames should differ only in colour")
	}

	shimmering := store.Session{ID: "codex-shimmer", Tool: "codex", Status: status.Working}
	seedRegionHash(t, m, shimmering, frames[0])
	if got := deriveStatus(t, m, shimmering, frames[0], true); got != status.Working {
		t.Fatalf("a matched cut status row should read working, got %q", got)
	}
	for poll := 1; poll <= 4; poll++ {
		expireQuietTimer(t, m, shimmering)
		if got := deriveStatus(t, m, shimmering, frames[poll%2], true); got != status.Working {
			t.Fatalf("poll %d: a shimmering status row past the stuck grace should stay working, got %q", poll, got)
		}
	}

	frozen := store.Session{ID: "codex-frozen", Tool: "codex", Status: status.Working}
	seedRegionHash(t, m, frozen, frames[0])
	if got := deriveStatus(t, m, frozen, frames[0], true); got != status.Working {
		t.Fatalf("a matched cut status row should read working, got %q", got)
	}
	expireQuietTimer(t, m, frozen)
	want := turnEndedState(t, m, "codex", frames[0])
	if got := deriveStatus(t, m, frozen, frames[0], true); got != want {
		t.Fatalf("a status row frozen in text and colour past the stuck grace should end the turn as %q, got %q", want, got)
	}
}

func declaresWorking(tool config.CLI) bool {
	if tool.BusyLine != "" {
		return true
	}
	for _, rule := range tool.Rules {
		if rule.State == status.Working {
			return true
		}
	}
	return false
}

func TestStuckGraceAcrossBuiltinTools(t *testing.T) {
	setStuckEndGrace(t, time.Minute)
	cfg, err := clis.Default()
	if err != nil {
		t.Fatalf("default config: %v", err)
	}
	workingPanes := map[string]string{
		"claude":   "❯ list the files\n\n✻ Thinking… (3s · esc to interrupt)\n\n❯ \n",
		"opencode": "⠋ Thinking\n┃\n╹▀▀▀▀\n■■■⬝⬝⬝⬝⬝  esc interrupt\n",
		"codex":    "› fix the flaky scheduler test\n\n• Running make test-all\n\n• Working (13m 05s • es…\n\n› Ask Codex to do anything\n\n  GPT-5.6-Sol default · ~/src/scheduler\n",
		"muse":     "❯ hello\n◇ Thinking (12s · esc to interrupt)\n── Voice input (⌥ + v to start) ────────────\n❯\n────────────────\n  echo · /work · Auto-review\n",
		"grok": "    ⠴ Waiting for response… 1.8s                            1.8s ⇣15.4k [stop]\n" +
			"  ╭────────────────────────────╮\n  │ ❯                        │\n  ╰──────────── Grok 4.5 (high) ─╯\n  Shift+Tab:mode  │  Ctrl+x:shortcuts\n",
		"gemini":       "completed output\n> \nesc to cancel\n",
		"antigravity":  "> list the files\n\n⠋ Generating\n\n> \n",
		"hermes":       "  ◇ cogitating...  (  4.2s)\n  ⚕ hermes-4 │ ctx -- │ ⏱ 4s\n────────────────────────\n⚕ ❯ msg=interrupt · /queue · /bg · /steer · Ctrl+C cancel\n",
		"pi":           "── ⠋ Working ─────────────────\n──────────────────────────────\n~/dev/project (main)\n↑116 ↓26k $2.862 (sub) 6.2%/1.0M (auto)\n",
		"omp":          "please go slow\n\n  ⠋ Working…   Hello from the fake model\n ⠋ 4s > Local Model > ~/project\n╰─\n",
		"command-code": " ✧ Thinking… esc to interrupt • 3s\n❯ \n",
		"cursor":       "  Reply with the single word pong.\n\n ⠘⠆ Working\n\n  → Plan, search, build anything\n\n  Auto\n  ~/project\n",
		"kiro":         "  › Run the shell command: ls\n◦ Thinking... (esc to cancel)\n────────────────\nDefault · auto · ◔ 1%    ~/project\n›  Kiro is working · 1s · Type to steer · Ctrl+S to queue\n",
		"copilot":      " ❯ Run the shell command `date`.                    14:20\n\n ~/project [⎇ main]                    Session: 0 AIC used\n────────────────\n❯\n────────────────\n ◉ Working ctrl+c interrupt                    Copilot Fusion → mai-code-2-flash\n",
	}
	shimmer := func(pane string, frame int) string {
		return fmt.Sprintf("\x1b[38;5;%dm", 245+frame) + pane + "\x1b[39m"
	}
	for name, tool := range cfg.CLIs {
		t.Run(name, func(t *testing.T) {
			pane, ok := workingPanes[name]
			if !ok {
				if declaresWorking(tool) {
					t.Fatalf("%s declares a working rule; add a pane it matches", name)
				}
				t.Skipf("%s declares no working rule, so no pane reaches the stuck grace", name)
			}
			m := buildModel(t)
			defaultEngine(t, m)
			if got, matched := m.poller.engine.Match(name, pane); !matched || got != status.Working {
				t.Fatalf("sample pane should match working, got %q matched=%v", got, matched)
			}

			frozen := store.Session{ID: "frozen-" + name, Tool: name, Status: status.Working}
			seedRegionHash(t, m, frozen, pane)
			if got := deriveStatus(t, m, frozen, shimmer(pane, 0), true); got != status.Working {
				t.Fatalf("a matched working pane within the grace should stay working, got %q", got)
			}
			expireQuietTimer(t, m, frozen)
			want := turnEndedState(t, m, name, pane)
			if got := deriveStatus(t, m, frozen, shimmer(pane, 0), true); got != want {
				t.Fatalf("a pane frozen in text and colour past the grace should end the turn as %q, got %q", want, got)
			}

			shimmering := store.Session{ID: "shimmer-" + name, Tool: name, Status: status.Working}
			seedRegionHash(t, m, shimmering, pane)
			if got := deriveStatus(t, m, shimmering, shimmer(pane, 0), true); got != status.Working {
				t.Fatalf("a matched working pane within the grace should stay working, got %q", got)
			}
			for poll := 1; poll <= 4; poll++ {
				expireQuietTimer(t, m, shimmering)
				if got := deriveStatus(t, m, shimmering, shimmer(pane, poll%2), true); got != status.Working {
					t.Fatalf("poll %d: a pane changing only colour past the grace should stay working, got %q", poll, got)
				}
			}
		})
	}
}

// A live agent animates its pane every poll or two; a changing region must
// keep a rule-matched working verdict working no matter how long it runs.
func TestAnimatedMatchedWorkingStaysWorking(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	sess := store.Session{ID: "anim-oc", Tool: "opencode", Status: status.Working}
	still := "⠋ listing files\n┃\n╹▀▀▀▀\n■■■⬝⬝⬝⬝⬝  esc interrupt\n"
	moved := "⠙ listing files\n┃\n╹▀▀▀▀\n⬝■■■⬝⬝⬝⬝  esc interrupt\n"
	seedRegionHash(t, m, sess, still)
	if got := deriveStatus(t, m, sess, moved, true); got != status.Working {
		t.Fatalf("an animating matched-working pane should stay working, got %q", got)
	}
}

func TestQuietFinishedPersistsAndAckMapsToIdle(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "quiet04", Tool: "claude-hooked", Status: status.Finished}
	pane := "final answer with no turn marker\n❯ \n"
	seedRegionHash(t, m, sess, pane)
	if got := deriveStatus(t, m, sess, pane, true); got != status.Finished {
		t.Fatalf("inferred finished should persist while the pane stays quiet, got %q", got)
	}
	sess.Acked = true
	if got := deriveStatus(t, m, sess, pane, true); got != status.Idle {
		t.Fatalf("acked inferred finished should derive idle, got %q", got)
	}
}

func TestChangedRegionStillDerivesWorking(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "quiet05", Tool: "claude-hooked", Status: status.Working}
	seedRegionHash(t, m, sess, "earlier streaming text\n❯ \n")
	if got := deriveStatus(t, m, sess, "earlier streaming text plus more\n❯ \n", true); got != status.Working {
		t.Fatalf("changed region should derive working, got %q", got)
	}
}

// A post-resize rebaseline (no prior hash) must keep finished instead of
// inventing working from reflowed content or collapsing to idle.
func TestRebaselineKeepsFinishedWithoutFlashingWorking(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "reflow01", Tool: "claude-hooked", Status: status.Finished}
	before := "final answer line that wraps differently after resize\n❯ \n"
	after := "final answer line that wraps\ndifferently after resize\n❯ \n"
	seedRegionHash(t, m, sess, before)
	// Without clearing, a reflow looks like streaming work.
	if got := deriveStatus(t, m, sess, after, true); got != status.Working {
		t.Fatalf("reflow with a prior hash should look like working (precondition), got %q", got)
	}
	seedRegionHash(t, m, sess, before)
	m.poller.ReflowSessions([]string{sess.ID}, func() {})
	if got := deriveStatus(t, m, sess, after, true); got != status.Finished {
		t.Fatalf("rebaseline after resize must keep finished, got %q", got)
	}
}

func TestRebaselineKeepsWaitingAndWorking(t *testing.T) {
	m := buildModel(t)
	pane := "Which option do you prefer?\n❯ \n"
	for _, st := range []string{status.Waiting, status.Working} {
		sess := store.Session{ID: "reflow-" + st, Tool: "claude-hooked", Status: st}
		if got := deriveStatus(t, m, sess, pane, true); got != st {
			t.Fatalf("unseen baseline with status %q: got %q", st, got)
		}
	}
}

func TestRebaselineIdleStaysIdle(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "reflow-idle", Tool: "claude-hooked", Status: status.Idle}
	pane := "old transcript text\n❯ \n"
	if got := deriveStatus(t, m, sess, pane, true); got != status.Idle {
		t.Fatalf("unseen baseline idle should stay idle, got %q", got)
	}
}

func TestLiveQuietTurnResolvesFinished(t *testing.T) {
	m := buildModel(t)
	testenv.Must(t, m.spawnSession("quietchat", "quiet-live", t.TempDir(), "", "", false, false))
	m.applyCmd(t, nil)
	sess := m.sessionRows()[0]

	send := func(text string) {
		t.Helper()
		if err := m.tmux.SendText(sess.ID, text); err != nil {
			t.Fatalf("send %q: %v", text, err)
		}
	}
	waitStatus := func(want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			m.applyCmd(t, m.refreshCmd())
			got, err := m.store.Get(sess.ID)
			if err != nil {
				t.Fatalf("get: %v", err)
			}
			if got.Status == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("status = %q, want %q", got.Status, want)
			}
			time.Sleep(100 * time.Millisecond)
		}
	}

	send("first answer chunk")
	send("› ask anything")
	m.applyCmd(t, m.refreshCmd())

	send("more streaming output")
	send("› ask anything")
	waitStatus(status.Working)
	waitStatus(status.Finished)
}

func TestRefreshAppliesPendingRename(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "placeholder", t.TempDir(), "")
	sess := m.sessionRows()[0]

	writeName(t, m, sess.ID, "fix auth bug\n")
	m.applyCmd(t, m.refreshCmd())

	got, err := m.store.Get(sess.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != "fix auth bug" {
		t.Fatalf("name = %q, want the agent-chosen name", got.Name)
	}
	if _, err := os.Stat(m.hooks.NameFile(sess.ID)); !os.IsNotExist(err) {
		t.Fatal("applied name file should be consumed")
	}
}

func TestRefreshConsumesGarbageNameFile(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "keeper", t.TempDir(), "")
	sess := m.sessionRows()[0]

	writeName(t, m, sess.ID, "   \n")
	m.applyCmd(t, m.refreshCmd())

	got, err := m.store.Get(sess.ID)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if got.Name != "keeper" {
		t.Fatalf("whitespace name must not rename, got %q", got.Name)
	}
	if _, err := os.Stat(m.hooks.NameFile(sess.ID)); !os.IsNotExist(err) {
		t.Fatal("garbage name file should still be consumed")
	}
}

func writeCodexRollout(t *testing.T, path, sessionID, cwd string, modTime time.Time) {
	t.Helper()
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	// Marshalled, not spliced: a Windows path's backslashes are JSON escapes.
	quotedCwd, err := json.Marshal(cwd)
	testenv.Must(t, err)
	line := `{"type":"session_meta","payload":{"session_id":"` + sessionID + `","cwd":` + string(quotedCwd) + `}}` + "\n"
	testenv.Must(t, os.WriteFile(path, []byte(line), 0o644))
	testenv.Must(t, os.Chtimes(path, modTime, modTime))
}

// Two codex sessions share a directory, A launched a fraction of a second
// before B, both within the same wall-clock second. The poller receives
// them in store order (B first), not launch order. Sub-second launch times
// must survive the store round-trip so capture binds each to its own
// conversation instead of swapping them.
func TestCaptureAgentSessionIDsAssignsInLaunchOrder(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	// A whole second, so A and B share it and only nanoseconds separate them.
	base := time.Now().Truncate(time.Second).Add(-time.Minute)
	aLaunch := base.Add(100 * time.Millisecond)
	bLaunch := base.Add(600 * time.Millisecond)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-A.jsonl"), "A-id", cwd, aLaunch)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-B.jsonl"), "B-id", cwd, bLaunch)

	testenv.Must(t, st.CreateSession(store.Session{ID: "sess-A", Name: "a", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: aLaunch}))
	testenv.Must(t, st.CreateSession(store.Session{ID: "sess-B", Name: "b", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: bLaunch}))
	sessA, err := st.Get("sess-A")
	testenv.Must(t, err)
	sessB, err := st.Get("sess-B")
	testenv.Must(t, err)

	sessions := []store.Session{sessB, sessA} // store order, not launch order
	p := &Runner{store: st, clis: builtinCLIs(t)}
	panes := map[string]tmux.Pane{"sess-A": {PID: 123}, "sess-B": {PID: 456}}
	captured, err := p.captureAgentSessionIDs(sessions, panes, p.holdGeneration())
	testenv.Must(t, err)
	if captured != 2 {
		t.Fatalf("captured %d, want 2", captured)
	}

	gotA, err := st.Get("sess-A")
	testenv.Must(t, err)
	if gotA.AgentSessionID != "A-id" {
		t.Fatalf("session A captured %q, want A-id", gotA.AgentSessionID)
	}
	gotB, err := st.Get("sess-B")
	testenv.Must(t, err)
	if gotB.AgentSessionID != "B-id" {
		t.Fatalf("session B captured %q, want B-id", gotB.AgentSessionID)
	}
}

// A pass can run on a snapshot read before the previous pass's bind landed.
// A's refused rebind must still keep A's conversation from B.
func TestCaptureAgentSessionIDsKeepsABoundConversationFromAStaleSnapshot(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	base := time.Now().Add(-time.Minute)
	aLaunch := base.Add(100 * time.Millisecond)
	bLaunch := base.Add(600 * time.Millisecond)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-A.jsonl"), "A-id", cwd, aLaunch)

	for _, sess := range []store.Session{
		{ID: "sess-A", Name: "a", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: aLaunch},
		{ID: "sess-B", Name: "b", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: bLaunch},
	} {
		testenv.Must(t, st.CreateSession(sess))
	}
	sessA, err := st.Get("sess-A")
	testenv.Must(t, err)
	sessB, err := st.Get("sess-B")
	testenv.Must(t, err)

	stale := []store.Session{sessA, sessB}
	p := &Runner{store: st, clis: builtinCLIs(t)}
	panes := map[string]tmux.Pane{"sess-A": {PID: 123}, "sess-B": {PID: 456}}
	if _, err := p.captureAgentSessionIDs(stale, panes, p.holdGeneration()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.captureAgentSessionIDs(stale, panes, p.holdGeneration()); err != nil {
		t.Fatal(err)
	}

	gotA, err := st.Get("sess-A")
	testenv.Must(t, err)
	if gotA.AgentSessionID != "A-id" {
		t.Fatalf("session A captured %q, want A-id", gotA.AgentSessionID)
	}
	gotB, err := st.Get("sess-B")
	testenv.Must(t, err)
	if gotB.AgentSessionID != "" {
		t.Fatalf("session B captured %q, want nothing until its own conversation appears", gotB.AgentSessionID)
	}
}

func TestCaptureAgentSessionIDsSkipsASessionDeletedDuringThePass(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	launch := time.Now().Add(-time.Minute)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-A.jsonl"), "A-id", cwd, launch)
	testenv.Must(t, st.CreateSession(store.Session{ID: "sess-A", Name: "a", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: launch}))
	sess, err := st.Get("sess-A")
	testenv.Must(t, err)
	testenv.Must(t, st.Delete("sess-A"))

	p := &Runner{store: st, clis: builtinCLIs(t)}
	captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess-A": {PID: 123}}, p.holdGeneration())
	if err != nil || captured != 0 {
		t.Fatalf("captured %d, err %v; want 0 and no error", captured, err)
	}
}

// A bound then restarted after the snapshot keeps its retired conversation
// from B, the way the snapshot's own retired ids do.
func TestCaptureAgentSessionIDsKeepsAConversationRetiredDuringThePass(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	base := time.Now().Add(-time.Minute)
	aLaunch := base.Add(100 * time.Millisecond)
	bLaunch := base.Add(600 * time.Millisecond)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-A.jsonl"), "A-id", cwd, base.Add(time.Second))

	for _, sess := range []store.Session{
		{ID: "sess-A", Name: "a", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: aLaunch},
		{ID: "sess-B", Name: "b", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: bLaunch},
	} {
		testenv.Must(t, st.CreateSession(sess))
	}
	sessA, err := st.Get("sess-A")
	testenv.Must(t, err)
	sessB, err := st.Get("sess-B")
	testenv.Must(t, err)
	if _, err := st.BindAgentSessionID("sess-A", "A-id", time.Time{}); err != nil {
		t.Fatal(err)
	}
	testenv.Must(t, st.RestartAgent("sess-A", "", time.Now()))

	stale := []store.Session{sessA, sessB}
	p := &Runner{store: st, clis: builtinCLIs(t)}
	panes := map[string]tmux.Pane{"sess-A": {PID: 123}, "sess-B": {PID: 456}}
	if _, err := p.captureAgentSessionIDs(stale, panes, p.holdGeneration()); err != nil {
		t.Fatal(err)
	}

	gotB, err := st.Get("sess-B")
	testenv.Must(t, err)
	if gotB.AgentSessionID != "" {
		t.Fatalf("session B captured %q, want nothing: that conversation is A's retired one", gotB.AgentSessionID)
	}
}

// A restarted codex session still has its old rollout sitting in the same
// directory, written moments before the restart and so inside the capture
// window. Capture must bind the fresh conversation, not walk the session
// straight back into the context the restart dropped.
func TestCaptureAgentSessionIDsSkipsARetiredConversation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	created := time.Now().Add(-time.Hour)
	restarted := time.Now().Add(-time.Second)
	// The retired rollout's last write lands two seconds before the restart,
	// inside the clock slack a plain capture window would allow.
	oldMtime := restarted.Add(-2 * time.Second)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-old.jsonl"), "old-id", cwd, oldMtime)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-new.jsonl"), "new-id", cwd, restarted.Add(time.Second))

	testenv.Must(t, st.CreateSession(store.Session{ID: "sess", Name: "s", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: created, AgentSessionID: "old-id"}))
	testenv.Must(t, st.RestartAgent("sess", "", restarted))
	// The pre-launch snapshot holds what the store had before the restart;
	// the fresh rollout is unseen, so it qualifies.
	testenv.Must(t, st.SetRelaunchSnapshot("sess", map[string]int64{"old-id": oldMtime.UnixNano()}))
	sess, err := st.Get("sess")
	testenv.Must(t, err)

	p := &Runner{store: st, clis: builtinCLIs(t), recaptureSeen: map[string]recaptureSighting{}}
	// First sighting stores the candidate without binding.
	if captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration()); err != nil || captured != 0 {
		t.Fatalf("first pass captured %d err=%v, want 0 without a bind", captured, err)
	}
	// The second consecutive pass agrees and binds.
	if captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration()); err != nil || captured != 1 {
		t.Fatalf("second pass captured %d err=%v, want 1", captured, err)
	}
	got, err := st.Get("sess")
	testenv.Must(t, err)
	if got.AgentSessionID != "new-id" {
		t.Fatalf("captured %q, want new-id", got.AgentSessionID)
	}
	if len(got.RelaunchSnapshot) != 0 {
		t.Fatalf("a bound conversation must clear the snapshot, still holds %v", got.RelaunchSnapshot)
	}
}

// Capture reads a tool's session store from a snapshot and can take minutes,
// so a restart can land while a pass is still looking. The answer it comes
// back with names the conversation the restart dropped, and writing it would
// walk the row straight back into the context the user just left.
func TestCaptureAgentSessionIDsDropsAnAnswerARestartOutran(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()
	created := time.Now().Add(-time.Hour)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-old.jsonl"), "old-id", cwd, created)

	testenv.Must(t, st.CreateSession(store.Session{ID: "sess", Name: "s", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: created}))
	// The pass reads the session before the restart: no id yet, so it is a
	// capture candidate and the old rollout is the answer it will find.
	snapshot, err := st.Get("sess")
	testenv.Must(t, err)
	testenv.Must(t, st.RestartAgent("sess", "", time.Now()))

	p := &Runner{store: st, clis: builtinCLIs(t)}
	captured, err := p.captureAgentSessionIDs([]store.Session{snapshot}, map[string]tmux.Pane{"sess": {PID: 7}}, p.holdGeneration())
	testenv.Must(t, err)
	if captured != 0 {
		t.Fatalf("captured %d, want the stale answer dropped", captured)
	}
	got, err := st.Get("sess")
	testenv.Must(t, err)
	if got.AgentSessionID != "" {
		t.Fatalf("restarted session bound to %q, want it left for the next pass", got.AgentSessionID)
	}
}

// A revived session resumes whatever conversation its picker opened, so the
// relaunch cannot use the earliest-write tie-break: several conversations
// touched after it means several candidates, and binding one anyway would
// gamble on the wrong context.
func TestCaptureAgentSessionIDsRefusesAnAmbiguousResume(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	created := time.Now().Add(-time.Hour)
	relaunched := time.Now().Add(-time.Second)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-1.jsonl"), "id-1", cwd, relaunched.Add(time.Second))
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-2.jsonl"), "id-2", cwd, relaunched.Add(2*time.Second))

	testenv.Must(t, st.CreateSession(store.Session{ID: "sess", Name: "s", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: created}))
	testenv.Must(t, st.SetAgentLaunchedAt("sess", relaunched))
	// The snapshot holds an empty pre-launch state, so both conversations
	// written after it qualify and neither may win.
	testenv.Must(t, st.SetRelaunchSnapshot("sess", map[string]int64{}))
	sess, err := st.Get("sess")
	testenv.Must(t, err)

	p := &Runner{store: st, clis: builtinCLIs(t), recaptureSeen: map[string]recaptureSighting{}}
	captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration())
	testenv.Must(t, err)
	if captured != 0 {
		t.Fatalf("captured %d, want the ambiguous resume refused", captured)
	}
	got, err := st.Get("sess")
	testenv.Must(t, err)
	if got.AgentSessionID != "" {
		t.Fatalf("session bound to %q, want it left for the next pass", got.AgentSessionID)
	}
}

// With a single conversation whose activity outran the pre-launch snapshot
// the resumed session has exactly one answer, and two agreeing passes bind.
func TestCaptureAgentSessionIDsBindsTheSingleResumedConversation(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	created := time.Now().Add(-time.Hour)
	relaunched := time.Now().Add(-time.Second)
	// The conversation sits untouched through the pre-launch snapshot, then
	// turns again after the relaunch: the snapshot's value is what the
	// resumed write must outrun.
	preMtime := relaunched.Add(-time.Hour)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-1.jsonl"), "resumed-id", cwd, preMtime)

	testenv.Must(t, st.CreateSession(store.Session{ID: "sess", Name: "s", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: created}))
	testenv.Must(t, st.SetAgentLaunchedAt("sess", relaunched))
	testenv.Must(t, st.SetRelaunchSnapshot("sess", map[string]int64{"resumed-id": preMtime.UnixNano()}))
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-1.jsonl"), "resumed-id", cwd, relaunched.Add(time.Second))
	sess, err := st.Get("sess")
	testenv.Must(t, err)

	p := &Runner{store: st, clis: builtinCLIs(t), recaptureSeen: map[string]recaptureSighting{}}
	if captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration()); err != nil || captured != 0 {
		t.Fatalf("first pass captured %d err=%v, want 0 without a bind", captured, err)
	}
	if captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration()); err != nil || captured != 1 {
		t.Fatalf("second pass captured %d err=%v, want 1", captured, err)
	}
	got, err := st.Get("sess")
	testenv.Must(t, err)
	if got.AgentSessionID != "resumed-id" {
		t.Fatalf("captured %q, want resumed-id", got.AgentSessionID)
	}
}

// Two picker relaunches in one store and directory have indistinguishable
// activity. A choice made in the second pane must not bind to the first row.
func TestCaptureAgentSessionIDsRefusesSharedRelaunchScope(t *testing.T) {
	p, first := newTestPollerWithSession(t)
	p.clis = builtinCLIs(t)
	p.recaptureSeen = map[string]recaptureSighting{}
	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)

	firstLaunch := time.Now().Add(-time.Second)
	secondLaunch := firstLaunch.Add(time.Millisecond)
	testenv.Must(t, p.store.SetAgentLaunchedAt(first.ID, firstLaunch))
	testenv.Must(t, p.store.SetRelaunchSnapshot(first.ID, map[string]int64{}))
	second := store.Session{ID: "sess-2", Name: "two", Tool: "codex", Cwd: first.Cwd, Group: "g", Status: "idle"}
	testenv.Must(t, p.store.CreateSession(second))
	testenv.Must(t, p.store.SetAgentLaunchedAt(second.ID, secondLaunch))
	testenv.Must(t, p.store.SetRelaunchSnapshot(second.ID, map[string]int64{}))
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-selected.jsonl"), "selected-in-second", first.Cwd, secondLaunch.Add(time.Second))

	first, err := p.store.Get(first.ID)
	testenv.Must(t, err)
	second, err = p.store.Get(second.ID)
	testenv.Must(t, err)
	panes := map[string]tmux.Pane{first.ID: {PID: 41}, second.ID: {PID: 42}}
	for pass := 0; pass < 2; pass++ {
		if captured, err := p.captureAgentSessionIDs([]store.Session{first, second}, panes, p.holdGeneration()); err != nil || captured != 0 {
			t.Fatalf("pass %d captured %d err=%v, want no bind", pass+1, captured, err)
		}
	}
	for _, id := range []string{first.ID, second.ID} {
		got, err := p.store.Get(id)
		testenv.Must(t, err)
		if got.AgentSessionID != "" {
			t.Fatalf("session %s bound %q, want no id", id, got.AgentSessionID)
		}
	}
}

// The relaunch snapshot lands before the launch timestamp, and a poll in
// that window must not fall back to normal capture: the snapshot already
// marks the relaunch, so a conversation merely predating it stays refused.
func TestCaptureAgentSessionIDsRefusesCaptureInTheStampingWindow(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	created := time.Now().Add(-time.Hour)
	// Written a second before the row's birth: inside the slack a plain
	// capture window admits, so the stale path would bind it.
	oldMtime := created.Add(-time.Second)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-old.jsonl"), "old-id", cwd, oldMtime)

	testenv.Must(t, st.CreateSession(store.Session{ID: "sess", Name: "s", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: created}))
	// The snapshot is persisted but the launch timestamp is not yet: the
	// pane-creation window the poll can observe.
	testenv.Must(t, st.SetRelaunchSnapshot("sess", map[string]int64{"old-id": oldMtime.UnixNano()}))
	sess, err := st.Get("sess")
	testenv.Must(t, err)

	p := &Runner{store: st, clis: builtinCLIs(t), recaptureSeen: map[string]recaptureSighting{}}
	if captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration()); err != nil || captured != 0 {
		t.Fatalf("captured %d err=%v, want the stamping window refused", captured, err)
	}
	got, err := st.Get("sess")
	testenv.Must(t, err)
	if got.AgentSessionID != "" {
		t.Fatalf("session bound %q, want no id before the launch stamp", got.AgentSessionID)
	}
}

func TestStableRecaptureDoesNotReuseASightingFromAnOlderLaunch(t *testing.T) {
	p := &Runner{recaptureSeen: map[string]recaptureSighting{}}
	firstLaunch := time.Now()
	if p.stableRecapture("sess", firstLaunch, "candidate") {
		t.Fatal("first sighting should not bind")
	}
	if p.stableRecapture("sess", firstLaunch.Add(time.Second), "candidate") {
		t.Fatal("a new launch must start its own stability check")
	}
}

// A sighting is only the first of two agreeing passes: when the next pass
// finds ambiguity instead, the sighting is dropped rather than letting the
// earlier candidate slide through on a stale vote.
func TestCaptureAgentSessionIDsClearsTheSightingWhenAmbiguityFollows(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	created := time.Now().Add(-time.Hour)
	relaunched := time.Now().Add(-time.Second)
	preMtime := relaunched.Add(-time.Hour)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-1.jsonl"), "id-1", cwd, preMtime)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-2.jsonl"), "id-2", cwd, preMtime)

	testenv.Must(t, st.CreateSession(store.Session{ID: "sess", Name: "s", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: created}))
	testenv.Must(t, st.SetAgentLaunchedAt("sess", relaunched))
	testenv.Must(t, st.SetRelaunchSnapshot("sess", map[string]int64{"id-1": preMtime.UnixNano(), "id-2": preMtime.UnixNano()}))
	sess, err := st.Get("sess")
	testenv.Must(t, err)

	p := &Runner{store: st, clis: builtinCLIs(t), recaptureSeen: map[string]recaptureSighting{}}
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-1.jsonl"), "id-1", cwd, relaunched.Add(time.Second))
	if captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration()); err != nil || captured != 0 {
		t.Fatalf("first pass captured %d err=%v, want 0 without a bind", captured, err)
	}
	if p.recaptureSeen["sess"].agentID != "id-1" {
		t.Fatalf("first pass must store the id-1 sighting, got %+v", p.recaptureSeen["sess"])
	}
	// The second conversation turns too: the pass now sees two candidates
	// and must drop the stored sighting instead of honoring it.
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-2.jsonl"), "id-2", cwd, relaunched.Add(2*time.Second))
	if captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration()); err != nil || captured != 0 {
		t.Fatalf("ambiguous pass captured %d err=%v, want 0", captured, err)
	}
	if _, still := p.recaptureSeen["sess"]; still {
		t.Fatal("an ambiguous pass must clear the stored sighting")
	}
	got, err := st.Get("sess")
	testenv.Must(t, err)
	if got.AgentSessionID != "" {
		t.Fatalf("session bound to %q, want it left for the next pass", got.AgentSessionID)
	}
}

// A relaunched session with no pre-launch snapshot predates snapshot
// capture, and recapture must refuse rather than guess from a bare cutoff.
func TestCaptureAgentSessionIDsRefusesARelaunchWithoutASnapshot(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	created := time.Now().Add(-time.Hour)
	relaunched := time.Now().Add(-time.Second)
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-1.jsonl"), "some-id", cwd, relaunched.Add(time.Second))

	testenv.Must(t, st.CreateSession(store.Session{ID: "sess", Name: "s", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: created}))
	testenv.Must(t, st.SetAgentLaunchedAt("sess", relaunched))
	sess, err := st.Get("sess")
	testenv.Must(t, err)

	p := &Runner{store: st, clis: builtinCLIs(t), recaptureSeen: map[string]recaptureSighting{}}
	if captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration()); err != nil || captured != 0 {
		t.Fatalf("captured %d err=%v, want 0 without a snapshot", captured, err)
	}
	got, err := st.Get("sess")
	testenv.Must(t, err)
	if got.AgentSessionID != "" {
		t.Fatalf("session bound to %q, want it refused", got.AgentSessionID)
	}
}

// A spawn keeps the normal capture path: the exact-one guard answers resumed
// sessions only, so an old conversation whose rollout was touched after the
// launch still binds by earliest write, unchanged.
func TestCaptureAgentSessionIDsKeepsTheEarliestWriteForASpawn(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	codexHome := t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	cwd := t.TempDir()

	launch := time.Now().Add(-time.Second)
	// The old conversation's rollout was touched just after the launch, a
	// fresh one a moment later: the spawn binds the earliest write, which is
	// the old conversation here.
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-old.jsonl"), "old-id", cwd, launch.Add(time.Second))
	writeCodexRollout(t, filepath.Join(codexHome, "sessions", "rollout-new.jsonl"), "new-id", cwd, launch.Add(2*time.Second))

	testenv.Must(t, st.CreateSession(store.Session{ID: "sess", Name: "s", Tool: "codex", Cwd: cwd, Group: "g", Status: "idle", CreatedAt: launch}))
	sess, err := st.Get("sess")
	testenv.Must(t, err)

	p := &Runner{store: st, clis: builtinCLIs(t)}
	captured, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration())
	testenv.Must(t, err)
	if captured != 1 {
		t.Fatalf("captured %d, want 1", captured)
	}
	got, err := st.Get("sess")
	testenv.Must(t, err)
	if got.AgentSessionID != "old-id" {
		t.Fatalf("captured %q, want old-id", got.AgentSessionID)
	}
}

// The heartbeat is what tells a sender whether a manager is home, and it
// rides every poll pass. Stamping it on each one is a write transaction
// every couple of seconds for as long as the manager stays open, so it is
// allowed to age instead: its reader treats a stamp as fresh for far longer
// than one poll.
func TestThePollLeavesTheHeartbeatAloneBetweenStamps(t *testing.T) {
	m := buildModel(t)
	m.applyCmd(t, m.refreshCmd())
	first, err := m.store.Setting(store.PollerHeartbeatKey)
	testenv.Must(t, err)
	if first == "" {
		t.Fatal("the first poll left no heartbeat, so no sender can tell a manager is running")
	}

	m.applyCmd(t, m.refreshCmd())
	second, err := m.store.Setting(store.PollerHeartbeatKey)
	testenv.Must(t, err)
	if second != first {
		t.Fatalf("the poll behind it rewrote the heartbeat: %q then %q", first, second)
	}

	m.poller.heartbeatAt = time.Now().Add(-store.PollerHeartbeatPeriod - time.Second)
	m.applyCmd(t, m.refreshCmd())
	third, err := m.store.Setting(store.PollerHeartbeatKey)
	testenv.Must(t, err)
	if third == first {
		t.Fatal("an aged heartbeat was never restamped, so a running manager reads as closed")
	}
}

// Taking the launch prompt clears the composer, so a directive delivered
// before then is discarded and has to wait for the prompt to reach output.
func TestPendingInputWaitsForTheLaunchPrompt(t *testing.T) {
	m := buildModel(t)
	if err := m.spawnSession("slow-take-tool", "slow-take-tool-abcd", t.TempDir(), "", "/compact", true, false); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	m.applyCmd(t, m.refreshCmd())
	sess := m.sessionRows()[0]

	// The input line is drawn from the first frame, so without the wait the
	// directive would be gone by now.
	for tries := 0; tries < 3; tries++ {
		if !sessionHasPendingInput(t, m, sess.ID, launch.DeferredRenameDirective) {
			pane, _ := m.tmux.CapturePane(sess.ID)
			t.Fatalf("directive sent before the prompt was taken; pane:\n%s", pane)
		}
		time.Sleep(50 * time.Millisecond)
		m.applyCmd(t, m.refreshCmd())
	}

	deadline := time.Now().Add(5 * time.Second)
	for sessionHasPendingInput(t, m, sess.ID, launch.DeferredRenameDirective) {
		if time.Now().After(deadline) {
			pane, _ := m.tmux.CapturePane(sess.ID)
			t.Fatalf("directive never sent after the prompt was taken; pane:\n%s", pane)
		}
		time.Sleep(100 * time.Millisecond)
		m.applyCmd(t, m.refreshCmd())
	}
	pane, err := m.tmux.CapturePane(sess.ID)
	if err != nil {
		t.Fatalf("capture: %v", err)
	}
	if !strings.Contains(pane, "agent-manager rename") {
		t.Fatalf("pane should hold the directive, got:\n%s", pane)
	}
}

func TestPendingInputWaitsForBetweenTurn(t *testing.T) {
	for _, signal := range []string{"rule", "busy line"} {
		t.Run(signal, func(t *testing.T) {
			m := buildModel(t)
			tool := m.cfg.CLIs["ready-tool"]
			tool.Command = `sh -c 'printf "\033[2J\033[H❯ /compact\n⠋ working\n❯ "; IFS= read -r line; printf "\033[2J\033[H❯ /compact\n❯ "; while IFS= read -r line; do printf "\n❯ "; done'`
			if runtime.GOOS == "windows" {
				tool.Command = testfixture.ModeCommand(`prompt-loop --first '\033[2J\033[H❯ /compact\n⠋ working\n❯ ' --then '\033[2J\033[H❯ /compact\n❯ '`)
			}
			if signal == "rule" {
				tool.Rules = []config.Rule{{State: status.Working, Pattern: "⠋ working"}}
			} else {
				tool.BusyLine = "^⠋ working$"
			}
			m.cfg.CLIs["ready-tool"] = tool
			engine, err := status.NewEngine(m.cfg)
			testenv.Must(t, err)
			m.poller.engine = engine
			testenv.Must(t, m.spawnSession("ready-tool", "ready-tool-abcd", t.TempDir(), "", "/compact", true, false))
			sess := m.sessionRows()[0]
			pane := settledPane(t, m, sess.ID, "⠋ working", "❯ /compact")
			region, ready := engine.ActivityRegion(sess.Tool, ansi.Strip(pane))
			if !ready || !launchPromptTaken(sess, region) {
				t.Fatal("fixture must have a cutoff and an already-taken launch prompt")
			}
			for range 3 {
				m.applyCmd(t, m.refreshCmd())
				current, err := m.store.Get(sess.ID)
				testenv.Must(t, err)
				if current.Status != status.Working {
					t.Fatalf("refresh status = %q, want working", current.Status)
				}
				if len(current.PendingInputs) == 0 || current.PendingInputClaimed {
					t.Fatal("refresh claimed or delivered pending input during a live turn")
				}
			}
			testenv.Must(t, m.tmux.SendKeys(sess.ID, "Enter"))
			deadline := time.Now().Add(5 * time.Second)
			for sessionHasPendingInput(t, m, sess.ID, launch.DeferredRenameDirective) {
				if time.Now().After(deadline) {
					t.Fatal("pending input never delivered after the pane became idle")
				}
				time.Sleep(50 * time.Millisecond)
				m.applyCmd(t, m.refreshCmd())
			}
			settledPane(t, m, sess.ID, "agent-manager rename")
		})
	}
}

func TestPendingInputWaitsForTypedText(t *testing.T) {
	m := buildModel(t)
	testenv.Must(t, m.spawnSession("ready-tool", "ready-tool-abcd", t.TempDir(), "", "", true, false))
	sess, err := m.store.Get(m.sessionRows()[0].ID)
	testenv.Must(t, err)
	settledPane(t, m, sess.ID, "❯")
	testenv.Must(t, m.tmux.Paste(sess.ID, "USERTEXT-in-progress"))
	pane := settledPane(t, m, sess.ID, "USERTEXT-in-progress")
	if sent, err := m.poller.maybeSendPendingInput(sess, pane, true); err != nil || sent {
		t.Fatalf("pending input sent onto a draft: sent=%v err=%v", sent, err)
	}
	current, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	if len(current.PendingInputs) == 0 || current.PendingInputClaimed {
		t.Fatal("typed text must leave pending input unclaimed")
	}
	testenv.Must(t, m.tmux.SendKeys(sess.ID, "C-u"))
	deadline := time.Now().Add(5 * time.Second)
	for sessionHasPendingInput(t, m, sess.ID, launch.DeferredRenameDirective) {
		if time.Now().After(deadline) {
			t.Fatal("pending input never delivered after clearing the draft")
		}
		time.Sleep(50 * time.Millisecond)
		m.applyCmd(t, m.refreshCmd())
	}
	settledPane(t, m, sess.ID, "agent-manager rename")
}

func TestPendingInputLandsOnAnErroredPane(t *testing.T) {
	m := buildModel(t)
	tool := m.cfg.CLIs["ready-tool"]
	tool.Command = `sh -c 'printf "error: boom\n❯ "; while IFS= read -r line; do printf "\n❯ "; done'`
	if runtime.GOOS == "windows" {
		tool.Command = testfixture.ModeCommand(`prompt-loop --first 'error: boom\n❯ '`)
	}
	tool.Rules = []config.Rule{{State: status.Errored, Pattern: "error: boom"}}
	m.cfg.CLIs["ready-tool"] = tool
	engine, err := status.NewEngine(m.cfg)
	testenv.Must(t, err)
	m.poller.engine = engine
	testenv.Must(t, m.spawnSession("ready-tool", "ready-tool-abcd", t.TempDir(), "", "", true, false))
	sess := m.sessionRows()[0]
	settledPane(t, m, sess.ID, "error: boom", "❯")
	m.applyCmd(t, m.refreshCmd())
	current, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	if current.Status != status.Errored {
		t.Fatalf("refresh status = %q, want errored", current.Status)
	}
	deadline := time.Now().Add(5 * time.Second)
	for sessionHasPendingInput(t, m, sess.ID, launch.DeferredRenameDirective) {
		if time.Now().After(deadline) {
			t.Fatal("pending input never delivered to a resting errored pane")
		}
		time.Sleep(50 * time.Millisecond)
		m.applyCmd(t, m.refreshCmd())
	}
	settledPane(t, m, sess.ID, "agent-manager rename")
}

func launchReadyTool(t *testing.T, m *harness, prompt string, at time.Time) store.Session {
	t.Helper()
	sess := store.Session{
		ID: "launch01", Name: "agent", Tool: "ready-tool", Cwd: t.TempDir(),
		Status: status.Starting, CreatedAt: at, LaunchPrompt: prompt, TmuxSocket: m.tmux.SocketPath(),
	}
	testenv.Must(t, m.tmux.Create(sess.ID, sess.Cwd, m.cfg.CLIs[sess.Tool].Command, nil, 160, 30))
	testenv.Must(t, m.store.CreateSession(sess))
	return sess
}

// An agent paints its empty composer seconds before it takes the prompt it was
// launched with, and that frame reads idle.
func TestLaunchWithAPromptStaysStartingUntilItsTurn(t *testing.T) {
	cases := map[string]struct {
		prompt  string
		age     time.Duration
		revived bool
		want    string
	}{
		"prompt not taken yet":     {prompt: "fix the bug", want: status.Starting},
		"no prompt":                {want: status.Idle},
		"prompt never taken":       {prompt: "fix the bug", age: startingGrace + time.Second, want: status.Idle},
		"revived after its prompt": {prompt: "fix the bug", revived: true, want: status.Idle},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			m := buildModel(t)
			sess := launchReadyTool(t, m, test.prompt, time.Now().Add(-test.age))
			if test.revived {
				testenv.Must(t, m.store.SetAgentLaunchedAt(sess.ID, time.Now()))
			}
			settledPane(t, m, sess.ID, "❯")
			for range 2 {
				m.applyCmd(t, m.refreshCmd())
				current, err := m.store.Get(sess.ID)
				testenv.Must(t, err)
				if current.Status != test.want {
					t.Fatalf("status = %q, want %q", current.Status, test.want)
				}
			}
		})
	}
}

// launchShowing launches ready-tool on a prompt with screen already drawn.
func launchShowing(t *testing.T, marker, screen string) (*harness, store.Session) {
	t.Helper()
	m := buildModel(t)
	tool := m.cfg.CLIs["ready-tool"]
	tool.Command = `sh -c 'printf "` + screen + `"; while IFS= read -r line; do :; done'`
	if runtime.GOOS == "windows" {
		tool.Command = testfixture.ModeCommand(`prompt-loop --first '` + screen + `'`)
	}
	tool.UserEcho, tool.MessageStart = "^> ", marker
	m.cfg.CLIs["ready-tool"] = tool
	engine, err := status.NewEngine(m.cfg)
	testenv.Must(t, err)
	m.poller.engine = engine
	sess := launchReadyTool(t, m, "fix the bug", time.Now())
	settledPane(t, m, sess.ID, "❯")
	return m, sess
}

func TestLaunchPromptEchoedUnderASplashIsStillStarting(t *testing.T) {
	m, sess := launchShowing(t, `^\* `, `Welcome to the tool\n> fix the bug\n❯ `)
	for range 2 {
		m.applyCmd(t, m.refreshCmd())
		current, err := m.store.Get(sess.ID)
		testenv.Must(t, err)
		if current.Status != status.Starting {
			t.Fatalf("status = %q with no reply yet, want starting", current.Status)
		}
	}
}

func TestLaunchTurnThatEndedBeforeTheFirstPollFinishes(t *testing.T) {
	long := strings.Repeat(`and more\n`, 40)
	for name, test := range map[string]struct{ marker, screen string }{
		"marked reply":               {`^\* `, `> fix the bug\n* done\n❯ `},
		"unmarked reply":             {"", `> fix the bug\n* done\n❯ `},
		"prompt scrolled off screen": {`^\* `, `> fix the bug\n* done\n` + long + `❯ `},
	} {
		t.Run(name, func(t *testing.T) {
			m, sess := launchShowing(t, test.marker, test.screen)
			deadline := time.Now().Add(10 * time.Second)
			for {
				m.applyCmd(t, m.refreshCmd())
				current, err := m.store.Get(sess.ID)
				testenv.Must(t, err)
				if current.Status == status.Finished {
					return
				}
				if current.Status != status.Working {
					t.Fatalf("status = %q with the reply on screen, want working until it settles", current.Status)
				}
				if time.Now().After(deadline) {
					t.Fatal("the turn never settled to finished")
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
}

// Pi and Oh My Pi rest on finished, before their first turn as well as after.
func TestLaunchRestingOnFinishedWaitsForItsPrompt(t *testing.T) {
	m := buildModel(t)
	tool := m.cfg.CLIs["ready-tool"]
	tool.DefaultStatus = status.Finished
	tool.ActivityCutoff = `(?ms)\A.*^❯`
	m.cfg.CLIs["ready-tool"] = tool
	engine, err := status.NewEngine(m.cfg)
	testenv.Must(t, err)
	m.poller.engine = engine
	prompted := store.Session{Tool: "ready-tool", LaunchPrompt: "fix the bug"}
	resumed := store.Session{Tool: "ready-tool", LastPrompt: "say where we left off"}
	queued := store.Session{Tool: "ready-tool", PendingInputs: []string{"fix the bug"}}
	for _, test := range []struct {
		name, pane, want string
		sess             store.Session
	}{
		{"splash", "Welcome\n❯ ", status.Starting, prompted},
		{"prompt taken", "fix the bug\ndone\n❯ ", status.Working, prompted},
		{"resumed reply", "fix the bug\ndone\n❯ ", status.Starting, resumed},
		{"prompt still queued", "fix the bug\ndone\n❯ ", status.Starting, queued},
	} {
		if got := m.poller.holdLaunch(test.sess, test.pane, "", status.Finished, false); got != test.want {
			t.Errorf("%s: status = %q, want %q", test.name, got, test.want)
		}
	}
}

// Cursor marks neither its prompts nor its replies.
func TestLaunchOnAToolWithoutMarkersGoesByItsPrompt(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{Tool: "ready-tool", LaunchPrompt: "fix the bug"}
	for pane, want := range map[string]string{
		"Welcome\n❯ ":                    status.Starting,
		"Welcome\n❯ fix the bug":         status.Starting,
		"Welcome\nfix the bug\ndone\n❯ ": status.Working,
	} {
		if got := m.poller.holdLaunch(sess, pane, "", status.Idle, false); got != want {
			t.Errorf("pane %q: status = %q, want %q", pane, got, want)
		}
	}
	sess.LaunchPrompt, sess.LastPrompt = "", "say where we left off"
	if got := m.poller.holdLaunch(sess, "fix the bug\ndone\n❯ ", "", status.Idle, false); got != status.Starting {
		t.Errorf("resumed reply: status = %q, want starting", got)
	}
	if got := m.poller.holdLaunch(sess, "long reply\n❯ ", "say where we left off", status.Idle, false); got != status.Working {
		t.Errorf("prompt scrolled away: status = %q, want working", got)
	}
	if got := m.poller.holdLaunch(sess, "say where we left off\ndone\n❯ ", "", status.Idle, true); got != status.Starting {
		t.Errorf("same prompt typed again: status = %q, want starting", got)
	}
}

func TestResumedReplyIsNotTheTypedPromptsTurn(t *testing.T) {
	m, sess := launchShowing(t, `^\* `, `> fix the bug\n* done\n❯ `)
	sess.PendingInputs, sess.LaunchPrompt = []string{"say where we left off"}, ""
	testenv.Must(t, m.store.Delete(sess.ID))
	testenv.Must(t, m.store.CreateSession(sess))
	m.applyCmd(t, m.refreshCmd())
	current, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	if current.Status != status.Starting {
		t.Fatalf("status = %q on the resumed conversation's reply, want starting", current.Status)
	}
}

func TestTypedLaunchPromptGoesFromStartingToWorking(t *testing.T) {
	m := buildModel(t)
	testenv.Must(t, m.spawnSession("send-tool", "send-tool-abcd", t.TempDir(), "", "fix the bug", false, false))
	sess := m.sessionRows()[0]
	deadline := time.Now().Add(5 * time.Second)
	for {
		m.applyCmd(t, m.refreshCmd())
		current, err := m.store.Get(sess.ID)
		testenv.Must(t, err)
		if current.Status == status.Working {
			break
		}
		if current.Status != status.Starting {
			t.Fatalf("status = %q before the turn began, want starting", current.Status)
		}
		if time.Now().After(deadline) {
			t.Fatal("the typed prompt never read as working")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if pending := sessionPendingInputs(t, m, sess.ID); len(pending) != 0 {
		t.Fatalf("working with the prompt still untyped: %q", pending)
	}
}

// A prompt that never reaches the pane, because it scrolled out or the agent
// never drew it, must not hold pending input past the grace.
func TestLaunchPromptTakenGivesUpAfterTheGrace(t *testing.T) {
	fresh := store.Session{LaunchPrompt: "/compact plan the sprint", CreatedAt: time.Now()}
	if launchPromptTaken(fresh, "no prompt here") {
		t.Fatal("pending input released before the prompt showed")
	}
	if !launchPromptTaken(fresh, "❯ /compact plan the sprint\nworking") {
		t.Fatal("prompt in the region should release pending input")
	}
	stale := store.Session{LaunchPrompt: fresh.LaunchPrompt, CreatedAt: time.Now().Add(-launchPromptGrace - time.Second)}
	if !launchPromptTaken(stale, "no prompt here") {
		t.Fatal("pending input still held after the grace")
	}
}

// guestPoller is a second manager reading the same store while talking to
// a tmux server of its own: the shape that stamped dead over every live
// session, so their own manager alerted the user on every flip back.
func guestPoller(t *testing.T, st *store.Store) *Runner {
	t.Helper()
	driver, err := tmux.NewWithSocket("amguest" + strconv.FormatInt(time.Now().UnixNano(), 36))
	if err != nil {
		t.Fatalf("tmux: %v", err)
	}
	return &Runner{store: st, inboxOwner: sessioncmd.NewInboxOwner(st), tmux: driver, hooks: hooks.NewManager(t.TempDir()), interval: time.Second}
}

func TestGuestManagerLeavesAnotherServersSessionsAlone(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "watched", t.TempDir(), "")
	sess := m.sessionRows()[0]
	testPollMessage(m.poller.Step())
	before, err := m.store.Get(sess.ID)
	testenv.Must(t, err)

	guest := guestPoller(t, m.store)
	if msg, failed := testPollMessage(guest.Step()).(errMsg); failed {
		t.Fatalf("the guest poll has to run for this to prove anything: %v", msg.err)
	}

	after, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	if after.Status != before.Status {
		t.Fatalf("guest manager rewrote status %q as %q", before.Status, after.Status)
	}
	if after.TmuxSocket != before.TmuxSocket {
		t.Fatalf("guest manager claimed the session: %q, want %q", after.TmuxSocket, before.TmuxSocket)
	}

	// The spam came from the owner reading the guest's dead stamp as a
	// transition on the next poll.
	rec := &notifyRecorder{}
	m.poller.notifyFn = rec.fn()
	testPollMessage(m.poller.Step())
	settle()
	if calls := rec.all(); len(calls) != 0 {
		t.Fatalf("a poll beside a second manager should not alert, got %v", calls)
	}
}

func TestManagerStillMarksItsOwnSessionsDead(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "doomed-own", t.TempDir(), "")
	sess := m.sessionRows()[0]
	testPollMessage(m.poller.Step())
	testenv.Must(t, m.tmux.Kill(sess.ID))
	testPollMessage(m.poller.Step())

	got, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	if got.Status != status.Dead {
		t.Fatalf("status = %q, want dead once the pane on this server is gone", got.Status)
	}
}

func TestManagerClaimsUnstampedSessionsOnItsServer(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "unstamped", t.TempDir(), "")
	sess := m.sessionRows()[0]
	testenv.Must(t, m.store.SetTmuxSocket(sess.ID, ""))
	testPollMessage(m.poller.Step())

	got, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	if got.TmuxSocket != m.tmux.SocketPath() {
		t.Fatalf("socket = %q, want this manager's %q", got.TmuxSocket, m.tmux.SocketPath())
	}
}

// Rows that predate the column have no server to compare against, so they
// belong to whichever manager holds the heartbeat.
func TestUnstampedSessionsFollowTheLeadingManager(t *testing.T) {
	m := buildModel(t)
	sess := store.Session{ID: "legacy-1", Name: "legacy", Tool: "claude", Cwd: t.TempDir(), Status: status.Working}
	testenv.Must(t, m.store.CreateSession(sess))
	testenv.Must(t, m.store.SetTmuxSocket(sess.ID, ""))
	testenv.Must(t, m.store.SetSetting(store.PollerSocketKey, "/tmp/another-manager/agentmgr"))
	stampHeartbeat(t, m.store, time.Now())
	m.poller.heartbeatAt = time.Time{}
	testPollMessage(m.poller.Step())

	got, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	if got.Status != status.Working {
		t.Fatalf("status = %q, want the leading manager's %q left alone", got.Status, status.Working)
	}

	// The claim runs on the heartbeat's cadence, so age this manager's own
	// stamp as well to reach the poll that takes the store over.
	stampHeartbeat(t, m.store, time.Now().Add(-2*store.PollerHeartbeatStale))
	m.poller.heartbeatAt = time.Time{}
	testPollMessage(m.poller.Step())

	got, err = m.store.Get(sess.ID)
	testenv.Must(t, err)
	if got.Status != status.Dead {
		t.Fatalf("status = %q, want dead once no other manager is home", got.Status)
	}
}

func stampHeartbeat(t *testing.T, st *store.Store, at time.Time) {
	t.Helper()
	testenv.Must(t, st.SetSetting(store.PollerHeartbeatKey, strconv.FormatInt(at.UnixNano(), 10)))
}

// Claiming a row is also the moment to write its status: until the claim
// the row was anyone's, so a manager that cannot see this pane may have
// stamped it since this pass read the list. The write goes out even when
// the derived status matches what this pass listed.
func TestClaimingASessionWritesItsStatus(t *testing.T) {
	m := buildModel(t)
	createSession(t, m, "claimed-back", t.TempDir(), "")
	sess := m.sessionRows()[0]
	testPollMessage(m.poller.Step())

	// Back to how a row that predates the column looks, with its pane still
	// running here.
	testenv.Must(t, m.store.SetTmuxSocket(sess.ID, ""))
	before, err := m.store.Get(sess.ID)
	testenv.Must(t, err)

	testPollMessage(m.poller.Step())

	after, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	if after.TmuxSocket != m.tmux.SocketPath() {
		t.Fatalf("socket = %q, want the claim on %q", after.TmuxSocket, m.tmux.SocketPath())
	}
	if !after.LastStatusAt.After(before.LastStatusAt) {
		t.Fatalf("status was not rewritten on the claiming pass: %s then %s",
			before.LastStatusAt, after.LastStatusAt)
	}
	if after.Status == status.Dead {
		t.Fatal("a session whose pane runs here must not be left dead")
	}
}

func TestLastMeaningfulPaneLineSkipsChrome(t *testing.T) {
	pane := "❯ Add a limiter\n\n\x1b[38;5;240m● Running tests\x1b[0m\n╰────────╯\n   ✶ \n\n"
	if got := lastMeaningfulPaneLine(pane); got != "● Running tests" {
		t.Fatalf("last meaningful line = %q", got)
	}
	if got := lastMeaningfulPaneLine("\n╭──╮\n│  │\n╰──╯\n"); got != "" {
		t.Fatalf("a pane of borders should yield nothing, got %q", got)
	}
}

func TestAFrameRedrawIsNotWork(t *testing.T) {
	m := buildModel(t)
	defaultEngine(t, m)
	sess := store.Session{ID: "agy-boot", Tool: "antigravity", Status: status.Idle}
	rule := strings.Repeat("─", 120)
	pane := func(account string) string {
		return "\n      ▄▀▀▄        Antigravity CLI 1.2.14\n     ▀▀▀▀▀▀       " + account +
			"\n    ▀▀▀▀▀▀▀▀      Gemini 3.8 Flash (High)\n   ▄▀▀    ▀▀▄     /tmp/agy/proj6\n  ▄▀▀      ▀▀▄\n\n" +
			rule + "\n>\n" + rule + "\n? for shortcuts                    Gemini 3.8 Flash · high\n\n\n"
	}
	seedRegionHash(t, m, sess, pane("dev@example.com"))
	if got := deriveStatus(t, m, sess, pane("dev@example.com (Google AI Plus)"), true); got != status.Idle {
		t.Fatalf("the header filling in read as %q", got)
	}
}

func TestClaudeTailFollowsTheLiveTranscript(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	builtin := builtinCLIs(t)
	launchDir, liveDir := t.TempDir(), t.TempDir()
	stamp := time.Now().Add(-time.Hour)
	write := func(cwd, reply string) string {
		t.Helper()
		path, err := builtin["claude"].Transcript.Path(agentsession.Launch{Cwd: cwd}, "abc")
		testenv.Must(t, err)
		testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		line := `{"type":"assistant","message":{"content":[{"type":"text","text":"` + reply + `"}]}}` + "\n"
		testenv.Must(t, os.WriteFile(path, []byte(line), 0o644))
		testenv.Must(t, os.Chtimes(path, stamp, stamp))
		return path
	}
	sess := store.Session{ID: "s", Tool: "claude", Cwd: launchDir, AgentSessionID: "abc"}
	p := &Runner{transcripts: map[string]transcriptTailCache{}, clis: builtin}

	write(launchDir, "launch reply")
	if _, reply := p.transcriptTail(sess, liveDir); reply != "launch reply" {
		t.Fatalf("reply = %q, want the launch transcript while the live one is absent", reply)
	}
	livePath := write(liveDir, "moved reply!")
	if _, reply := p.transcriptTail(sess, liveDir); reply != "moved reply!" {
		t.Fatalf("reply = %q, want the live transcript over a cached one of the same size and time", reply)
	}

	if runtime.GOOS == "windows" {
		t.Skip("chmod cannot deny reads on Windows")
	}
	liveProject := filepath.Dir(livePath)
	testenv.Must(t, os.Chmod(liveProject, 0o000))
	t.Cleanup(func() { os.Chmod(liveProject, 0o755) })
	if _, reply := p.transcriptTail(sess, liveDir); reply != "" {
		t.Fatalf("reply = %q, want nothing while the live transcript cannot be read", reply)
	}
}

// piSessionDir is the directory name pi and omp use, matching piCwdKey.
func piSessionDir(cwd string) string {
	resolved := strings.TrimPrefix(cwd, "/")
	resolved = strings.TrimPrefix(resolved, `\`)
	encoded := strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(resolved)
	return "--" + encoded + "--"
}

// pi and omp echo no prompt the pane can tell from a reply, so the row's
// prompt comes from their session file, filed under the resolved working
// directory with its separators turned to dashes. A file holds whatever
// was pasted into it, escapes included, and none of that reaches the row.
func TestTranscriptTailReadsPiAndOmpSessionFiles(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	piRoot, ompAgentDir := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", piRoot)
	t.Setenv("PI_CODING_AGENT_DIR", ompAgentDir)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	testenv.Must(t, err)
	lines := `{"type":"session","version":3,"id":"abc","cwd":"` + cwd + `"}
{"type":"message","message":{"role":"user","content":[{"type":"text","text":"` + launch.RenameDirective + `\n\nfirst task"}]}}
{"type":"message","message":{"role":"assistant","content":[{"type":"text","text":"done with the first"}]}}
{"type":"message","message":{"role":"user","content":[{"type":"text","text":"typed \u001b[31mstraight\u001b[0m into\u0007 the\u009b pane"}]}}
{"type":"message","message":{"role":"assistant","content":[{"type":"thinking","thinking":"hm"},{"type":"text","text":"the second\u001b]0;x\u0007\nreply"}]}}
`
	p := &Runner{transcripts: map[string]transcriptTailCache{}, clis: builtinCLIs(t)}
	for _, tc := range []struct{ tool, root string }{
		{"pi", piRoot},
		{"omp", filepath.Join(ompAgentDir, "sessions")},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			dir := filepath.Join(tc.root, piSessionDir(cwd))
			testenv.Must(t, os.MkdirAll(dir, 0o755))
			testenv.Must(t, os.WriteFile(filepath.Join(dir, "2026-10-11T13-29-11-397Z_abc.jsonl"), []byte(lines), 0o644))
			sess := store.Session{ID: tc.tool, Tool: tc.tool, Cwd: cwd, AgentSessionID: "abc"}
			prompt, reply := p.transcriptTail(sess, cwd)
			if prompt != "typed straight into the pane" || reply != "the second reply" {
				t.Fatalf("tail = %q / %q", prompt, reply)
			}
			if prompt, _ := p.transcriptTail(store.Session{ID: tc.tool + "-new", Tool: tc.tool, Cwd: cwd, AgentSessionID: "zzz"}, cwd); prompt != "" {
				t.Fatalf("a session with no file yet read %q", prompt)
			}
		})
	}
}

// Only a rest read after the request ends the turn that asked; a pass that
// still reads it working leaves the request standing.
func TestAnEndAfterTheTurnWaitsForTheSessionToRest(t *testing.T) {
	p, sess := newTestPollerWithSession(t)
	testenv.Must(t, p.store.RequestAfterTurn(sess.ID, store.AfterTurnKill, time.Now()))
	sess, err := p.store.Get(sess.ID)
	testenv.Must(t, err)
	if due, err := p.afterTurnDue(sess, status.Working); err != nil || due {
		t.Fatalf("working: due=%v err=%v", due, err)
	}
	for _, rest := range status.Resting {
		if due, err := p.afterTurnDue(sess, rest); err != nil || !due {
			t.Fatalf("%s: due=%v err=%v", rest, due, err)
		}
	}
	if got, _ := p.store.Get(sess.ID); got.AfterTurn != store.AfterTurnKill {
		t.Fatalf("reporting the end cleared the request before the manager acted: %q", got.AfterTurn)
	}
}

type recordingInboxOwner struct {
	calls int
	err   error
}

func (owner *recordingInboxOwner) MaintainInbox() error {
	owner.calls++
	return owner.err
}

func TestPollerRoutesInboxMaintenanceAtExistingCadence(t *testing.T) {
	m := buildModel(t)
	owner := &recordingInboxOwner{}
	m.poller.inboxOwner = owner
	for _, tick := range []int{0, 1, inboxPruneEvery} {
		m.poller.tick = tick
		if msg, failed := testPollMessage(m.poller.Step()).(errMsg); failed {
			t.Fatal(msg.err)
		}
	}
	if owner.calls != 2 {
		t.Fatalf("maintenance calls = %d, want 2", owner.calls)
	}
}

func TestPollerOwnerFailureDoesNotPruneLocally(t *testing.T) {
	m := buildModel(t)
	old := time.Now().Add(-48 * time.Hour)
	id, err := m.store.Enqueue(store.InboxMessage{SessionID: "beef", SenderID: "cafe", Body: "expired", Fingerprint: "expired", SentAt: old}, store.DefaultInboxLimits)
	testenv.Must(t, err)
	if claimed, err := m.store.ClaimMessage(id, old); err != nil || !claimed {
		t.Fatalf("claim: %v, claimed=%v", err, claimed)
	}
	testenv.Must(t, m.store.MarkDelivered(id, old))
	want := errors.New("owner unavailable")
	m.poller.inboxOwner = &recordingInboxOwner{err: want}
	msg, failed := testPollMessage(m.poller.Step()).(errMsg)
	if !failed || !errors.Is(msg.err, want) {
		t.Fatalf("refresh = %+v", msg)
	}
	if _, err := m.store.Message(id, "cafe"); err != nil {
		t.Fatalf("local fallback pruned message: %v", err)
	}
}

func TestStoppedReflowReportsUnexecutedWork(t *testing.T) {
	runner := &Runner{stopped: true}
	ran := false
	if err := runner.ReflowSessions(nil, func() { ran = true }); err == nil {
		t.Fatal("stopped reflow reported success")
	}
	if ran {
		t.Fatal("stopped runner executed work")
	}
}

func TestPollerKeepsStatsSamplingOnWallClock(t *testing.T) {
	m := buildModel(t)
	// A fresh runner has never sampled, so the first pass does.
	first := m.poller.Step()
	if first.Err != nil {
		t.Fatal(first.Err)
	}
	if !first.Snapshot.SnapOK {
		t.Fatal("a pass with no sample yet should sample the machine gauges")
	}
	// Passes inside the spacing - the poked refreshes an effect completion
	// issues, landing seconds after the last sample - must not resample;
	// pass parity would sample every second one of them.
	m.poller.statsSampledAt = time.Now().Add(-statsSampleEvery + time.Second)
	freshPoke := m.poller.Step()
	if freshPoke.Err != nil {
		t.Fatal(freshPoke.Err)
	}
	if freshPoke.Snapshot.SnapOK {
		t.Fatal("a pass inside the spacing must not advance the stats cadence")
	}
	// A pass after the spacing - with the wake-jitter slack - samples and
	// stamps, so the next pass inside the spacing does not.
	m.poller.statsSampledAt = time.Now().Add(-statsSampleEvery)
	due := m.poller.Step()
	if due.Err != nil {
		t.Fatal(due.Err)
	}
	if !due.Snapshot.SnapOK {
		t.Fatal("a due pass should sample the machine gauges")
	}
	withinSpacing := m.poller.Step()
	if withinSpacing.Err != nil {
		t.Fatal(withinSpacing.Err)
	}
	if withinSpacing.Snapshot.SnapOK {
		t.Fatal("the pass after a sample must not resample")
	}
	// A pass that fails after deciding to sample - ClaimPoller is the first
	// store call - must leave the sample due, so the retrying pass takes it
	// instead of skipping a fresh one.
	m.poller.statsSampledAt = time.Now().Add(-statsSampleEvery)
	m.poller.heartbeatAt = time.Now().Add(-store.PollerHeartbeatPeriod - time.Second)
	testenv.Must(t, m.store.Close())
	if failed := m.poller.Step(); failed.Err == nil {
		t.Fatal("a closed store should fail the pass")
	}
	if !m.poller.statsSampledAt.Before(time.Now().Add(-statsSampleEvery + statsSampleSlack + time.Second)) {
		t.Fatal("a failed pass consumed the due sample")
	}
	fresh, err := store.Open(m.dbPath)
	testenv.Must(t, err)
	defer fresh.Close()
	m.poller.store = fresh
	retry := m.poller.Step()
	if retry.Err != nil {
		t.Fatal(retry.Err)
	}
	if !retry.Snapshot.SnapOK {
		t.Fatal("the pass after a failed one should take the still-due sample")
	}
}

func TestEmptyReflowStillExecutesGroupWork(t *testing.T) {
	runner := &Runner{}
	ran := false
	testenv.Must(t, runner.ReflowSessions(nil, func() { ran = true }))
	if !ran {
		t.Fatal("empty group work was skipped")
	}
}

func TestBlockedSubscriberDoesNotNestQuietDeliveryErr(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	runner := New(Dependencies{}, Options{Interval: time.Hour})
	started := make(chan struct{})
	steps := make(chan Result)
	results := runner.run(ctx, func() Result {
		select {
		case started <- struct{}{}:
		case <-ctx.Done():
			return Result{}
		}
		select {
		case result := <-steps:
			return result
		case <-ctx.Done():
			return Result{}
		}
	})
	defer func() {
		cancel()
		for range results {
		}
	}()
	orig := errors.New("delivery failed once")
	for _, result := range []Result{
		{Snapshot: Snapshot{Agents: AgentStats{Count: 1}, DeliveryErr: orig}},
		{Snapshot: Snapshot{Agents: AgentStats{Count: 2}}},
		{Snapshot: Snapshot{Agents: AgentStats{Count: 3}}},
		{Snapshot: Snapshot{Agents: AgentStats{Count: 4}}},
	} {
		select {
		case <-started:
		case <-time.After(time.Second):
			t.Fatal("runtime stopped stepping")
		}
		steps <- result
		runner.RequestRefresh()
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("runtime stopped stepping")
	}
	result := <-results
	if result.Snapshot.Agents.Count != 4 {
		t.Fatalf("snapshot count = %d, want newest snapshot (4)", result.Snapshot.Agents.Count)
	}
	if result.Snapshot.DeliveryErr != orig {
		t.Fatalf("DeliveryErr = %#v, want original unwrapped error %#v", result.Snapshot.DeliveryErr, orig)
	}
}

func TestDeliveryFailureContinuesWithoutStaleReadAhead(t *testing.T) {
	m := buildModel(t)
	if err := m.spawnSession("collapsing-tool", "bravo", t.TempDir(), "", "", false, false); err != nil {
		t.Fatalf("spawn bravo: %v", err)
	}
	bravo, err := m.store.Get(m.sessionRows()[0].ID)
	testenv.Must(t, err)
	settledPane(t, m, bravo.ID, "❯")
	for _, pending := range bravo.PendingInputs {
		_, err = m.store.ClaimPendingInput(bravo.ID, pending)
		testenv.Must(t, err)
		_, err = m.store.ConsumeClaimedPendingInput(bravo.ID, pending)
		testenv.Must(t, err)
	}
	msgID := queueMessage(t, m, bravo.ID, "stale task")
	claimed, err := m.store.ClaimMessage(msgID, time.Now().Add(-inboxClaimGrace-time.Second))
	testenv.Must(t, err)
	if !claimed {
		t.Fatal("failed to claim test message")
	}
	if err := m.spawnSession("quietchat", "charlie", t.TempDir(), "", "", false, false); err != nil {
		t.Fatalf("spawn charlie: %v", err)
	}
	var charlie store.Session
	for _, s := range m.sessionRows() {
		if s.ID != bravo.ID {
			charlie = s
			break
		}
	}
	if charlie.ID == "" {
		t.Fatal("charlie session not found")
	}
	// Clear charlie's default pending inputs so fresh capture depends solely on
	// bravo's failed delivery invalidating readAhead.
	for _, pending := range charlie.PendingInputs {
		_, err = m.store.ClaimPendingInput(charlie.ID, pending)
		testenv.Must(t, err)
		_, err = m.store.ConsumeClaimedPendingInput(charlie.ID, pending)
		testenv.Must(t, err)
	}
	const marker = "typed-after-delivery-failure"
	prev := followDuringPoll
	t.Cleanup(func() { followDuringPoll = prev })
	followDuringPoll = func(p *Runner, row *store.Session, agentAlive, paneGone bool) error {
		if row.ID == charlie.ID {
			waitForPane(t, m, charlie.ID, marker)
		}
		return nil
	}

	result := m.poller.Step()
	if result.Err != nil {
		t.Fatalf("Step returned fatal err: %v", result.Err)
	}
	if len(result.Snapshot.Sessions) < 2 || result.Snapshot.Sessions[0].ID != bravo.ID {
		t.Fatalf("pass order = %+v, want bravo (%s) before charlie (%s)", result.Snapshot.Sessions, bravo.ID, charlie.ID)
	}
	if result.Snapshot.DeliveryErr == nil || !strings.Contains(result.Snapshot.DeliveryErr.Error(), "dropped an unconfirmed message") {
		t.Fatalf("DeliveryErr = %v, want dropped unconfirmed message error", result.Snapshot.DeliveryErr)
	}
	if !strings.Contains(result.Snapshot.PaneLines[charlie.ID], marker) {
		t.Fatalf("charlie PaneLines = %q, want fresh capture containing %q after bravo delivery failure", result.Snapshot.PaneLines[charlie.ID], marker)
	}
}

func TestSuccessfulInboxDeliveryInvalidatesAfterTurnObservation(t *testing.T) {
	m := buildModel(t)
	if err := m.spawnSession("collapsing-tool", "worker", t.TempDir(), "", "", false, false); err != nil {
		t.Fatalf("spawn worker: %v", err)
	}
	worker, err := m.store.Get(m.sessionRows()[0].ID)
	testenv.Must(t, err)
	settledPane(t, m, worker.ID, "❯")
	for _, pending := range worker.PendingInputs {
		_, err = m.store.ClaimPendingInput(worker.ID, pending)
		testenv.Must(t, err)
		_, err = m.store.ConsumeClaimedPendingInput(worker.ID, pending)
		testenv.Must(t, err)
	}
	grace := quietEndGrace
	quietEndGrace = 0
	t.Cleanup(func() { quietEndGrace = grace })
	if initRes := m.poller.Step(); initRes.Err != nil {
		t.Fatalf("initial Step: %v", initRes.Err)
	}
	testenv.Must(t, m.store.RequestAfterTurn(worker.ID, store.AfterTurnArchive, time.Now()))
	queueMessage(t, m, worker.ID, "keep working")

	result := m.poller.Step()
	if result.Err != nil {
		t.Fatalf("Step returned fatal err: %v", result.Err)
	}
	if result.Snapshot.DeliveryErr != nil {
		t.Fatalf("DeliveryErr = %v, want nil", result.Snapshot.DeliveryErr)
	}
	queued, err := m.store.QueuedCount(worker.ID)
	testenv.Must(t, err)
	if queued != 0 {
		t.Fatalf("queued messages = %d, want 0 after delivery", queued)
	}
	stored, err := m.store.Get(worker.ID)
	testenv.Must(t, err)
	if stored.Status != status.Working || result.Snapshot.Sessions[0].Status != status.Working {
		t.Fatalf("status = stored %q / snapshot %q, want working", stored.Status, result.Snapshot.Sessions[0].Status)
	}
	if slices.Contains(result.Snapshot.TurnsEnded, worker.ID) {
		t.Fatalf("TurnsEnded = %v, want successful inbox delivery to suppress after-turn end", result.Snapshot.TurnsEnded)
	}
}
