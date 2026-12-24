package sessioncmd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestSessionsKillKeepsTheScreenAndReviveBringsItBack(t *testing.T) {
	h := newSessionHarness(t)
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "worker", Prompt: "hold the line"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "hold the line")

	killed, err := h.sessions.Kill(h.caller.ID, created.ID)
	if err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if killed.Running || killed.Status != status.Dead {
		t.Fatalf("killed session = %+v", killed)
	}
	if h.driver.Exists(created.ID) {
		t.Fatal("killed session still has a pane")
	}
	screen, err := h.sessions.Read(h.caller.ID, created.ID)
	if err != nil {
		t.Fatalf("Read after kill: %v", err)
	}
	if !strings.Contains(screen.Output, "hold the line") {
		t.Fatalf("a killed session should keep its last screen, got %q", screen.Output)
	}

	revived, err := h.sessions.Revive(h.caller.ID, created.ID)
	if err != nil {
		t.Fatalf("Revive: %v", err)
	}
	if !revived.Running || !h.driver.Exists(created.ID) {
		t.Fatalf("revived session = %+v", revived)
	}
	if _, err := h.sessions.Kill(h.caller.ID, h.caller.ID); err == nil || !strings.Contains(err.Error(), "kill_self") {
		t.Fatalf("killing itself = %v, want kill_self named", err)
	}
}

func TestSessionsArchiveHidesAndRestores(t *testing.T) {
	h := newSessionHarness(t)
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "worker"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	archived, err := h.sessions.Archive(h.caller.ID, created.ID, true)
	if err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if !archived.Archived || !archived.Running {
		t.Fatalf("archiving must not stop the pane: %+v", archived)
	}
	stored, err := h.store.Get(created.ID)
	if err != nil || !stored.Archived {
		t.Fatalf("stored archived = %+v err=%v", stored, err)
	}
	restored, err := h.sessions.Archive(h.caller.ID, created.ID, false)
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if restored.Archived {
		t.Fatalf("restored session = %+v", restored)
	}
	if _, err := h.sessions.Archive(h.caller.ID, h.caller.ID, true); err == nil || !strings.Contains(err.Error(), "archive_self") {
		t.Fatalf("archiving itself = %v, want archive_self named", err)
	}
}

func TestArchiveScopedChecksConfirmedIDsAndArchivesDirectTerminalsWithoutStoppingPanes(t *testing.T) {
	h := newSessionHarness(t)
	root, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "root"})
	testenv.Must(t, err)
	terminal, err := h.terminals.Create(root.ID, CreateTerminalOptions{})
	testenv.Must(t, err)
	if terminal.ParentID != root.ID {
		t.Fatalf("terminal = %+v, want it nested under %s", terminal, root.ID)
	}
	if _, err := h.sessions.ArchiveScoped("", root.ID, true, false, []string{root.ID, h.caller.ID}); err == nil || !strings.Contains(err.Error(), "sessions changed since confirmation") {
		t.Fatalf("same-count replacement error = %v", err)
	}
	late, err := h.terminals.Create(root.ID, CreateTerminalOptions{})
	testenv.Must(t, err)
	if _, err := h.sessions.ArchiveScoped("", root.ID, true, false, []string{root.ID, terminal.ID}); err == nil || !strings.Contains(err.Error(), "sessions changed since confirmation") {
		t.Fatalf("drifted set error = %v", err)
	}
	for _, id := range []string{root.ID, terminal.ID, late.ID} {
		row, err := h.store.Get(id)
		testenv.Must(t, err)
		if row.Archived || !h.driver.Exists(id) {
			t.Fatalf("refused archive changed %s: archived=%v running=%v", id, row.Archived, h.driver.Exists(id))
		}
	}
	archived, err := h.sessions.ArchiveScoped("", root.ID, true, false, []string{root.ID, terminal.ID, late.ID})
	testenv.Must(t, err)
	if !archived.Archived || !archived.Running {
		t.Fatalf("archive result = %+v", archived)
	}
	for _, id := range []string{root.ID, terminal.ID, late.ID} {
		row, err := h.store.Get(id)
		testenv.Must(t, err)
		if !row.Archived || row.Status == status.Dead || !h.driver.Exists(id) {
			t.Fatalf("archive of %s: archived=%v status=%q running=%v", id, row.Archived, row.Status, h.driver.Exists(id))
		}
	}
}

// An agent that exits leaves its window open on the shell it was launched
// from. Revive puts the tool back inside that pane instead of refusing the
// row as still running, which is what the manager's own revive key does.
func TestReviveRestartsTheAgentInsideItsLivePane(t *testing.T) {
	h := newSessionHarness(t)
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "worker", Prompt: "hold the line"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "hold the line")
	waitForAgentGone(t, h.driver, created.ID)

	revived, err := h.sessions.Revive(h.caller.ID, created.ID)
	if err != nil {
		t.Fatalf("Revive: %v", err)
	}
	if !revived.Running || revived.Status != status.Starting {
		t.Fatalf("revived session = %+v", revived)
	}
	screen := waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "resumed")
	if !strings.Contains(screen.Output, "hold the line") {
		t.Fatalf("an in-pane revive keeps what the pane already held, got %q", screen.Output)
	}
	if !h.driver.Exists(created.ID) {
		t.Fatal("revive should have left the window running")
	}
}

func TestRevivePickerRecoveryCoversBothPanePaths(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	tests := []struct {
		name string
		tool string
		kill bool
	}{
		{"create pane", "picker", true},
		{"surviving pane", "picker-exit", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newSessionHarness(t)
			codexHome := t.TempDir()
			t.Setenv("CODEX_HOME", codexHome)
			testenv.Must(t, os.MkdirAll(filepath.Join(codexHome, "sessions"), 0o755))
			created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "picker-worker", Tool: tc.tool})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			if tc.kill {
				if _, err := h.sessions.Kill(h.caller.ID, created.ID); err != nil {
					t.Fatalf("Kill: %v", err)
				}
			} else {
				waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "initial")
				waitForAgentGone(t, h.driver, created.ID)
			}

			if _, err := h.sessions.Revive(h.caller.ID, created.ID); err != nil {
				t.Fatalf("Revive: %v", err)
			}
			waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "/sessions")
			stored, err := h.store.Get(created.ID)
			testenv.Must(t, err)
			if stored.AgentLaunchedAt.IsZero() {
				t.Fatal("revive did not stamp its launch")
			}
			if stored.RelaunchSnapshot == nil || len(stored.RelaunchSnapshot) != 0 {
				t.Fatalf("relaunch snapshot = %v, want non-nil empty", stored.RelaunchSnapshot)
			}
		})
	}
}

func TestReviveRefusesWhileTheAgentIsStillRunning(t *testing.T) {
	// The resting tool's agent is printf followed by cat: under PowerShell
	// printf does not exist and cat is an in-process cmdlet, so the pane
	// shell never gains the child process that marks a running agent.
	testenv.SkipPOSIXShell(t)
	h := newSessionHarness(t)
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "chatty", Tool: "resting"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "❯")

	if _, err := h.sessions.Revive(h.caller.ID, created.ID); err == nil ||
		!strings.Contains(err.Error(), "still running") {
		t.Fatalf("reviving a session whose agent is up = %v", err)
	}
}

// The request arrives mid-turn, while the stored status can still be the
// last turn's rest; the row reads working with it, so only a rest the poll
// derives after this call can count as the turn ending.
func TestASessionAsksToEndItselfOnceItsTurnEnds(t *testing.T) {
	h := newSessionHarness(t)
	if err := h.store.UpdateStatus(h.caller.ID, status.Finished); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	asked, err := h.sessions.EndAfterTurn(h.caller.ID, store.AfterTurnArchive)
	if err != nil {
		t.Fatalf("EndAfterTurn: %v", err)
	}
	if asked.Pending != store.AfterTurnArchive || asked.Replaced != "" {
		t.Fatalf("asked = %+v", asked)
	}
	stored, err := h.store.Get(h.caller.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored.AfterTurn != store.AfterTurnArchive || stored.AfterTurnAt.IsZero() || stored.Status != status.Working {
		t.Fatalf("stored = after %q at %v, status %q", stored.AfterTurn, stored.AfterTurnAt, stored.Status)
	}

	switched, err := h.sessions.EndAfterTurn(h.caller.ID, store.AfterTurnKill)
	if err != nil || switched.Pending != store.AfterTurnKill || switched.Replaced != store.AfterTurnArchive {
		t.Fatalf("switching to a kill = %+v, %v", switched, err)
	}

	canceled, err := h.sessions.CancelAfterTurn(h.caller.ID)
	if err != nil || canceled.Canceled != store.AfterTurnKill || canceled.Pending != "" {
		t.Fatalf("cancel = %+v, %v", canceled, err)
	}
	if stored, err := h.store.Get(h.caller.ID); err != nil || stored.AfterTurn != "" || !stored.AfterTurnAt.IsZero() {
		t.Fatalf("after cancel the row holds %q at %v, err %v", stored.AfterTurn, stored.AfterTurnAt, err)
	}
	if again, err := h.sessions.CancelAfterTurn(h.caller.ID); err != nil || again.Canceled != "" {
		t.Fatalf("canceling nothing = %+v, %v", again, err)
	}
	if FormatAfterTurn(AfterTurn{ManagerAwake: true}) != "no archive or kill was pending" {
		t.Fatalf("nothing pending reads %q", FormatAfterTurn(AfterTurn{ManagerAwake: true}))
	}
}

func TestATerminalHasNoTurnToEndItselfAfter(t *testing.T) {
	h := newSessionHarness(t)
	terminal, err := h.terminals.Create(h.caller.ID, CreateTerminalOptions{})
	if err != nil {
		t.Fatalf("create terminal: %v", err)
	}
	if _, err := h.sessions.EndAfterTurn(terminal.ID, store.AfterTurnKill); err == nil || !strings.Contains(err.Error(), "terminal") {
		t.Fatalf("a terminal asking to be killed after its turn = %v", err)
	}
	if _, err := h.sessions.EndAfterTurn("", store.AfterTurnArchive); err == nil || !strings.Contains(err.Error(), "not inside an Agent Manager session") {
		t.Fatalf("no caller = %v, want the missing caller named", err)
	}
}

// The agent switched conversation after it launched; revive brings back the
// one it reported, and tells the new agent the launch its row is stamped with.
func TestReviveResumesTheConversationTheAgentReported(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	h := newSessionHarness(t)
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "switcher", Tool: "reporter"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "launched launch=0")
	if result, err := h.store.ReportAgentSessionID(created.ID, "reporter", "conv-switched", 0); err != nil || result != store.ReportAdopted {
		t.Fatalf("report: %v %v", result, err)
	}
	if _, err := h.sessions.Kill(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if _, err := h.sessions.Revive(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Revive: %v", err)
	}
	stored, err := h.store.Get(created.ID)
	testenv.Must(t, err)
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, fmt.Sprintf("resumed conv-switched launch=%d", store.LaunchStamp(stored.AgentLaunchedAt)))
}

// Muse names its conversation only in a file it holds open while it runs,
// and no manager screen may be open to have read it before the kill.
func TestKillFollowsTheConversationTheAgentHolds(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	h := newSessionHarness(t)
	held := filepath.Join(t.TempDir(), "muse", "sessions", "conv-held.json")
	testenv.Must(t, os.MkdirAll(filepath.Dir(held), 0o755))
	h.sessions.loadConfig = testConfigLoader(t, sessionConfig+`
[tools.holder]
command = "sh -c 'exec 3>`+held+`; echo holding; exec cat'"
resume_by_id_command = "echo resumed {id}"
session_report = "muse"
default_status = "idle"
`)
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "holder", Tool: "holder"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "holding")
	if _, err := h.sessions.Kill(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if got := storedConversation(t, h.store, created.ID); got != "conv-held" {
		t.Fatalf("after the kill the row is on %q, want conv-held", got)
	}
	if _, err := h.sessions.Revive(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Revive: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "resumed conv-held")
}

// Grok's log keeps the last conversation each process was on after it has
// quit, which a revive reads when no manager screen followed the switch.
func TestReviveReadsTheConversationAQuitAgentLogged(t *testing.T) {
	skipUntracked(t)
	h := newSessionHarness(t)
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	h.sessions.loadConfig = testConfigLoader(t, sessionConfig+`
[tools.grokker]
command = "echo started"
resume_by_id_command = "echo resumed {id}"
session_report = "grok"
default_status = "idle"
`)
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "grokker", Tool: "grokker"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "started")
	waitForAgentGone(t, h.driver, created.ID)
	agentFile := hooks.NewManager(h.sessions.configDir).AgentFile(created.ID)
	agent, found, err := conversation.ReadAgent(agentFile)
	if err != nil || !found || !agent.Ended {
		t.Fatalf("agent record = %+v, %v, %v", agent, found, err)
	}
	stored, err := h.store.Get(created.ID)
	testenv.Must(t, err)
	// The record's mtime comes from the kernel's coarse clock, which can trail a launch this short.
	ended := stored.CreatedAt.Add(time.Second)
	testenv.Must(t, os.Chtimes(agentFile, ended, ended))
	logLine := fmt.Sprintf(`{"ts":%q,"pid":%d,"sid":"conv-logged","msg":"session.create.done"}`+"\n", ended.Add(-time.Millisecond).Format(time.RFC3339Nano), agent.PID)
	testenv.Must(t, os.MkdirAll(filepath.Join(grokHome, "logs"), 0o755))
	testenv.Must(t, os.WriteFile(filepath.Join(grokHome, "logs", "unified.jsonl"), []byte(logLine), 0o644))
	if _, err := h.sessions.Revive(h.caller.ID, created.ID); err != nil {
		t.Fatalf("Revive: %v", err)
	}
	waitForSessionOutput(t, h.sessions, h.caller.ID, created.ID, "resumed conv-logged")
}

func TestSessionsReviveRefusesArchivedSession(t *testing.T) {
	h := newSessionHarness(t)
	created, err := h.sessions.Create("", CreateSessionOptions{Name: "archived"})
	testenv.Must(t, err)
	if _, err := h.sessions.Kill("", created.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := h.sessions.Archive("", created.ID, true); err != nil {
		t.Fatal(err)
	}
	before, err := h.store.Get(created.ID)
	testenv.Must(t, err)
	if _, err := h.sessions.Revive("", created.ID); err == nil || !strings.Contains(err.Error(), "archived; restore") {
		t.Fatalf("revive error = %v", err)
	}
	after, err := h.store.Get(created.ID)
	testenv.Must(t, err)
	if !after.Archived || !after.AgentLaunchedAt.Equal(before.AgentLaunchedAt) || h.driver.Exists(created.ID) {
		t.Fatalf("archived revive changed state: %+v", after)
	}
}

func TestSessionsDeleteRemovesACleanWorktreeWithItsBranch(t *testing.T) {
	h := newSessionHarness(t)
	repo := newGitRepo(t)
	wanted := true
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "done-worker", Directory: repo, Worktree: &wanted})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	deleted, err := h.sessions.Delete(h.caller.ID, created.ID)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if deleted.ID != created.ID || deleted.Notice != "" {
		t.Fatalf("deleted = %+v", deleted)
	}
	if _, err := h.store.Get(created.ID); err == nil {
		t.Fatal("deleted session still has a row")
	}
	if h.driver.Exists(created.ID) {
		t.Fatal("deleted session still has a pane")
	}
	if _, err := os.Stat(created.Directory); !os.IsNotExist(err) {
		t.Fatalf("worktree still on disk: %v", err)
	}
	branch := exec.Command("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+created.Branch)
	branch.Dir = repo
	if branch.Run() == nil {
		t.Fatalf("branch %s should be deleted", created.Branch)
	}
}

func TestSessionsDeleteKeepsAWorktreeWithUnsavedWork(t *testing.T) {
	h := newSessionHarness(t)
	repo := newGitRepo(t)
	wanted := true
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "busy-worker", Directory: repo, Worktree: &wanted})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	testenv.Must(t, os.WriteFile(filepath.Join(created.Directory, "work.txt"), []byte("draft"), 0o644))
	deleted, err := h.sessions.Delete(h.caller.ID, created.ID)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if want := "worktree kept (has work): " + created.Directory; deleted.Notice != want {
		t.Fatalf("notice = %q, want %q", deleted.Notice, want)
	}
	if _, err := h.store.Get(created.ID); err == nil {
		t.Fatal("deleted session still has a row")
	}
	if h.driver.Exists(created.ID) {
		t.Fatal("deleted session still has a pane")
	}
	if _, err := os.Stat(filepath.Join(created.Directory, "work.txt")); err != nil {
		t.Fatalf("the unsaved work must stay: %v", err)
	}
	branch := exec.Command("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+created.Branch)
	branch.Dir = repo
	if err := branch.Run(); err != nil {
		t.Fatalf("branch %s of a kept worktree must stay: %v", created.Branch, err)
	}
}

// A worktree another session still works in is that session's too, so the
// delete leaves it and its branch, and says why.
func TestSessionsDeleteKeepsAWorktreeAnotherSessionUses(t *testing.T) {
	h := newSessionHarness(t)
	repo := newGitRepo(t)
	wanted := true
	owner, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "first-worker", Directory: repo, Worktree: &wanted})
	if err != nil {
		t.Fatalf("Create owner: %v", err)
	}
	if _, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "successor", Directory: owner.Directory}); err != nil {
		t.Fatalf("Create successor: %v", err)
	}
	deleted, err := h.sessions.Delete(h.caller.ID, owner.ID)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if want := "worktree kept (used by another session): " + owner.Directory; deleted.Notice != want {
		t.Fatalf("notice = %q, want %q", deleted.Notice, want)
	}
	if _, err := h.store.Get(owner.ID); err == nil {
		t.Fatal("deleted session still has a row")
	}
	if _, err := os.Stat(owner.Directory); err != nil {
		t.Fatalf("a shared worktree must stay: %v", err)
	}
	branch := exec.Command("git", "rev-parse", "--verify", "--quiet", "refs/heads/"+owner.Branch)
	branch.Dir = repo
	if err := branch.Run(); err != nil {
		t.Fatalf("branch %s of a shared worktree must stay: %v", owner.Branch, err)
	}
}

// newWorkerWithTerminal spawns an agent with a terminal nested under it.
func newWorkerWithTerminal(t *testing.T, h *sessionHarness) (Session, Terminal) {
	t.Helper()
	worker, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "parent-worker"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	terminal, err := h.terminals.Create(worker.ID, CreateTerminalOptions{})
	if err != nil {
		t.Fatalf("terminal Create: %v", err)
	}
	if terminal.ParentID != worker.ID {
		t.Fatalf("terminal = %+v, want it nested under %s", terminal, worker.ID)
	}
	return worker, terminal
}

func TestSessionsDeleteRemovesTheTerminalsUnderIt(t *testing.T) {
	h := newSessionHarness(t)
	worker, terminal := newWorkerWithTerminal(t, h)
	deleted, err := h.sessions.Delete(h.caller.ID, worker.ID)
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if deleted.ID != worker.ID || deleted.Name != worker.Name {
		t.Fatalf("deleted = %+v, want %s", deleted, worker.Name)
	}
	for _, id := range []string{worker.ID, terminal.ID} {
		if _, err := h.store.Get(id); err == nil {
			t.Fatalf("%s still has a row", id)
		}
		if h.driver.Exists(id) {
			t.Fatalf("%s still has a pane", id)
		}
	}
}

// A terminal deleting the session it hangs under would end itself with it.
func TestSessionsDeleteRefusesATerminalItsParent(t *testing.T) {
	h := newSessionHarness(t)
	worker, terminal := newWorkerWithTerminal(t, h)
	if _, err := h.sessions.Delete(terminal.ID, worker.ID); err == nil || !strings.Contains(err.Error(), "cannot delete itself") {
		t.Fatalf("a terminal deleting its parent = %v, want a self refusal", err)
	}
	for _, id := range []string{worker.ID, terminal.ID} {
		if _, err := h.store.Get(id); err != nil {
			t.Fatalf("a refused delete must keep %s: %v", id, err)
		}
		if !h.driver.Exists(id) {
			t.Fatalf("a refused delete must leave %s running", id)
		}
	}
}

func TestSessionsDeleteRefusesItsOwnCaller(t *testing.T) {
	h := newSessionHarness(t)
	if _, err := h.sessions.Delete(h.caller.ID, h.caller.ID); err == nil || !strings.Contains(err.Error(), "kill_self") {
		t.Fatalf("deleting itself = %v, want kill_self named", err)
	}
	if !h.driver.Exists(h.caller.ID) {
		t.Fatal("a refused self-delete must leave the caller running")
	}
}
