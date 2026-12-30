package execution

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// A prompt echo that scrolled off the screen is recovered from the pane's
// history, for every session of the pass that lost one.
func TestPromptsScrolledOffAreRecoveredFromHistory(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	useScrollingTool(t, m)
	for _, name := range []string{"first", "second"} {
		dir := filepath.Join(t.TempDir(), name)
		testenv.Must(t, os.Mkdir(dir, 0o755))
		testenv.Must(t, m.spawnSession("scrolling-tool", name, dir, "", "", false, false))
	}
	for _, sess := range m.sessionRows() {
		if pane := settledPane(t, m, sess.ID, "60", "❯"); strings.Contains(pane, "prompt in") {
			t.Fatalf("the echo of %s is still on screen:\n%s", sess.Name, pane)
		}
	}
	result := m.poller.Step()
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	for _, sess := range m.sessionRows() {
		if got, want := result.Snapshot.PanePrompts[sess.ID], "prompt in "+sess.Name; got != want {
			t.Errorf("prompt of %s = %q, want %q read from history", sess.Name, got, want)
		}
	}
}

// The pass reads every pane at once, before it types into any of them, and
// a send can take seconds. A session reached after one is read again, so
// its row quotes what its pane shows now.
func TestAPaneReachedAfterASendIsReadAgain(t *testing.T) {
	m := buildModel(t)
	testenv.Must(t, m.spawnSession("ready-tool", "sender-abcd", t.TempDir(), "", "", true, false))
	testenv.Must(t, m.spawnSession("quietchat", "reached-later", t.TempDir(), "", "", false, false))
	sender, later := m.sessionRows()[0], m.sessionRows()[1]
	settledPane(t, m, sender.ID, "❯")

	const marker = "typed-after-the-send"
	typed := false
	prev := followDuringPoll
	t.Cleanup(func() { followDuringPoll = prev })
	followDuringPoll = func(p *Runner, row *store.Session, agentAlive, paneGone bool) error {
		if row.ID != later.ID || typed {
			return nil
		}
		current, err := m.store.Get(sender.ID)
		if err != nil {
			return err
		}
		if len(current.PendingInputs) == 0 {
			typed = true
			waitForPane(t, m, later.ID, marker)
		}
		return nil
	}

	// The wait is counted in passes, not seconds. A machine that stops this
	// process for longer than a deadline, clocks still running, would end
	// the wait with no pass made in it.
	const passes = 600
	for pass := 0; !typed; pass++ {
		if pass == passes {
			t.Fatalf("the pending input was not sent in %d passes", passes)
		}
		result := m.poller.Step()
		if result.Err != nil {
			t.Fatal(result.Err)
		}
		if rows := result.Snapshot.Sessions; rows[0].ID != sender.ID {
			t.Fatalf("pass order = %s first, want the sender %s", rows[0].ID, sender.ID)
		}
		if typed && !strings.Contains(result.Snapshot.PaneLines[later.ID], marker) {
			t.Fatalf("row quotes %q, want the line typed after the send", result.Snapshot.PaneLines[later.ID])
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A delivery ends in Enter, so it decides on the pane as it is when the row
// is reached: a line someone began after the pass started holds the message.
func TestAMessageWaitsOnALineTypedAfterThePassBegan(t *testing.T) {
	m := buildModel(t)
	sess := spawnedSession(t, m, "ready-tool")
	settledPane(t, m, sess.ID, "❯")
	for deadline := time.Now().Add(30 * time.Second); m.poller.Step().Snapshot.Sessions[0].Status != status.Finished; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session never came to rest")
		}
	}
	queueMessage(t, m, sess.ID, "rebase on main")

	prev := followDuringPoll
	t.Cleanup(func() { followDuringPoll = prev })
	followDuringPoll = func(p *Runner, row *store.Session, agentAlive, paneGone bool) error {
		if err := m.tmux.Paste(row.ID, "USERTEXT-in-progress"); err != nil {
			return err
		}
		settledPane(t, m, row.ID, "USERTEXT-in-progress")
		return nil
	}

	if result := m.poller.Step(); result.Err != nil {
		t.Fatal(result.Err)
	}
	if queued, _ := m.store.QueuedCount(sess.ID); queued != 1 {
		t.Fatal("a message was typed on top of a line begun during the pass")
	}
}

// A row read again for a delivery reads its history again too, so the prompt
// it shows is the one above the pane as it is now.
func TestARowReadAgainReadsItsHistoryAgain(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := buildModel(t)
	useScrollingTool(t, m)
	testenv.Must(t, m.spawnSession("scrolling-tool", "worker", t.TempDir(), "", "", false, false))
	sess := m.sessionRows()[0]
	settledPane(t, m, sess.ID, "60", "❯")
	queueMessage(t, m, sess.ID, "rebase on main")

	prev := followDuringPoll
	t.Cleanup(func() { followDuringPoll = prev })
	followDuringPoll = func(p *Runner, row *store.Session, agentAlive, paneGone bool) error {
		if err := m.tmux.Paste(row.ID, "next\n"); err != nil {
			return err
		}
		settledPane(t, m, row.ID, "120", "❯")
		return nil
	}

	result := m.poller.Step()
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if got, want := result.Snapshot.PanePrompts[sess.ID], "a later prompt"; got != want {
		t.Fatalf("prompt = %q, want %q read from the history above the pane as it is now", got, want)
	}
}

// useScrollingTool defines a tool whose prompt echo has scrolled off the
// screen by the time its pane settles, and which takes one more turn the
// same way once a line is typed into it.
func useScrollingTool(t *testing.T, m *harness) {
	t.Helper()
	m.cfg.CLIs["scrolling-tool"] = config.CLI{
		Command:        `sh -c 'printf "> prompt in %s\n" "$(basename "$PWD")"; seq 1 60; printf "❯ "; read turn; printf "> a later prompt\n"; seq 61 120; printf "❯ "; while IFS= read -r line; do printf "❯ "; done'`,
		DefaultStatus:  status.Idle,
		ActivityCutoff: "(?m)^❯",
		UserEcho:       "^> ",
	}
	engine, err := status.NewEngine(m.cfg)
	testenv.Must(t, err)
	m.poller.engine = engine
}

// An archive or a kill asked for after the turn acts on the rest this pass
// reports, so the row is read when it is reached: a turn begun since the pass
// started is not a rest.
func TestAnEndAfterTheTurnWaitsOnATurnBegunAfterThePassBegan(t *testing.T) {
	m := buildModel(t)
	sess := spawnedSession(t, m, "ready-tool")
	settledPane(t, m, sess.ID, "❯")
	for deadline := time.Now().Add(30 * time.Second); m.poller.Step().Snapshot.Sessions[0].Status != status.Finished; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session never came to rest")
		}
	}
	testenv.Must(t, m.store.RequestAfterTurn(sess.ID, store.AfterTurnArchive, time.Now()))
	grace := quietEndGrace
	quietEndGrace = 0
	t.Cleanup(func() { quietEndGrace = grace })

	prev := followDuringPoll
	t.Cleanup(func() { followDuringPoll = prev })
	followDuringPoll = func(p *Runner, row *store.Session, agentAlive, paneGone bool) error {
		const typed = "a-turn-begun-since"
		waitForPane(t, m, row.ID, typed)
		// The line is a turn once the tool has drawn its next prompt under it.
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
			pane, err := m.tmux.CapturePane(row.ID)
			if err != nil {
				return err
			}
			if _, after, _ := strings.Cut(pane, typed); strings.Contains(after, "❯") {
				return nil
			}
			if time.Now().After(deadline) {
				t.Fatalf("the tool never took the typed line:\n%s", pane)
			}
		}
	}

	result := m.poller.Step()
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if slices.Contains(result.Snapshot.TurnsEnded, sess.ID) {
		t.Fatalf("the turn was reported ended as %s, with a new one on screen", result.Snapshot.Sessions[0].Status)
	}
}

// The session id and tmux socket can outlive both a request and its run.
func TestOldRestCannotEndAReplacementRequest(t *testing.T) {
	disableQuietEndGrace(t)
	for _, restart := range []bool{false, true} {
		m := buildModel(t)
		sess := spawnedSession(t, m, "ready-tool")
		settledPane(t, m, sess.ID, "❯")
		pollSession(t, m, sess.ID, status.Finished)
		now := time.Now()
		testenv.Must(t, m.store.RequestAfterTurn(sess.ID, store.AfterTurnKill, now))
		prev := followDuringPoll
		t.Cleanup(func() { followDuringPoll = prev })
		followDuringPoll = func(p *Runner, row *store.Session, _, _ bool) error {
			followDuringPoll = prev
			if restart {
				testenv.Must(t, p.store.RestartAgent(row.ID, "next", now.Add(time.Second)))
			}
			return p.store.RequestAfterTurn(row.ID, store.AfterTurnArchive, now.Add(2*time.Second))
		}
		result := m.poller.Step()
		testenv.Must(t, result.Err)
		got, err := m.store.Get(sess.ID)
		testenv.Must(t, err)
		if got.AfterTurn != store.AfterTurnArchive || got.Status != status.Working || slices.Contains(result.Snapshot.TurnsEnded, sess.ID) {
			t.Errorf("restart=%v: stale rest left %s, request %q, ended %v", restart, got.Status, got.AfterTurn, result.Snapshot.TurnsEnded)
		}
	}
}

func TestAStaleEndCannotClearANewerRequest(t *testing.T) {
	p, sess := newTestPollerWithSession(t)
	now := time.Now()
	testenv.Must(t, p.store.RequestAfterTurn(sess.ID, store.AfterTurnKill, now))
	testenv.Must(t, p.store.RestartAgent(sess.ID, "next", now.Add(time.Second)))
	listed, err := p.store.Get(sess.ID)
	testenv.Must(t, err)
	testenv.Must(t, p.store.RequestAfterTurn(sess.ID, store.AfterTurnArchive, now.Add(2*time.Second)))
	if due, err := p.afterTurnDue(listed, status.Idle); err != nil || due {
		t.Fatalf("the old end is due: %v, %v", due, err)
	}
	got, err := p.store.Get(sess.ID)
	testenv.Must(t, err)
	if got.AfterTurn != store.AfterTurnArchive {
		t.Fatalf("the stale pass left %q, want the new archive request", got.AfterTurn)
	}
}

// A message queued for a session that asked to end after its turn would
// start another turn and put the end off, so the end acts on the rest and
// the message stays queued, where its sender sees it held.
func TestAnEndAfterTheTurnComesBeforeAQueuedMessage(t *testing.T) {
	disableQuietEndGrace(t)
	m := buildModel(t)
	sess := spawnedSession(t, m, "ready-tool")
	settledPane(t, m, sess.ID, "❯")
	for deadline := time.Now().Add(30 * time.Second); m.poller.Step().Snapshot.Sessions[0].Status != status.Finished; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the session never came to rest")
		}
	}
	queueMessage(t, m, sess.ID, "rebase on main")

	// The request arrives after the poller listed the session but before
	// it claims the message. Only the next pass sees the request.
	prev := followDuringPoll
	t.Cleanup(func() { followDuringPoll = prev })
	followDuringPoll = func(p *Runner, row *store.Session, agentAlive, paneGone bool) error {
		followDuringPoll = prev
		return p.store.RequestAfterTurn(row.ID, store.AfterTurnArchive, time.Now())
	}
	testenv.Must(t, m.poller.Step().Err)
	if msg, queued, err := m.store.HeadMessage(sess.ID); err != nil || !queued || !msg.ClaimedAt.IsZero() {
		t.Fatalf("the stale pass took the message: %+v, queued=%v, err=%v", msg, queued, err)
	}
	result := m.poller.Step()
	if result.Err != nil {
		t.Fatal(result.Err)
	}
	if !slices.Contains(result.Snapshot.TurnsEnded, sess.ID) {
		t.Fatalf("the end was put off; the session reads %s", result.Snapshot.Sessions[0].Status)
	}
	if queued, err := m.store.QueuedCount(sess.ID); err != nil || queued != 1 {
		t.Fatalf("queued = %d, err = %v; the message started a turn the session asked not to have", queued, err)
	}
}

type launchRecorder struct{ launches []agentsession.Launch }

func (r *launchRecorder) Capture(launch agentsession.Launch, _ time.Time, _ map[string]bool, _ string) (string, bool) {
	r.launches = append(r.launches, launch)
	return "", false
}

func (r *launchRecorder) Snapshot(launch agentsession.Launch) (map[string]int64, error) {
	r.launches = append(r.launches, launch)
	return map[string]int64{}, nil
}

func (r *launchRecorder) Recapture(launch agentsession.Launch, _ map[string]int64, _ map[string]bool) (string, bool) {
	r.launches = append(r.launches, launch)
	return "", false
}

func TestConversationLookupsUseTheSessionsLaunch(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })

	recorder := &launchRecorder{}
	cli := config.CLI{Adapter: config.Adapter{Conversations: recorder}}
	p := &Runner{store: st, clis: map[string]config.CLI{"agent": cli}, recaptureSeen: map[string]recaptureSighting{}}
	want := agentsession.Launch{Cwd: t.TempDir(), Profile: "work", Env: agentsession.Env{"AGENT_HOME": "/moved"}}
	_, err = st.SetEnvVars("second", want.Env)
	testenv.Must(t, err)
	testenv.Must(t, st.CreateSession(store.Session{ID: "sess", Name: "s", Tool: "agent", Cwd: want.Cwd, Status: "idle", CreatedAt: time.Now(), Environment: "second", Choice: config.Choice{Profile: want.Profile}}))
	pass := func() store.Session {
		t.Helper()
		sess, err := st.Get("sess")
		testenv.Must(t, err)
		if _, err := p.captureAgentSessionIDs([]store.Session{sess}, map[string]tmux.Pane{"sess": {PID: 42}}, p.holdGeneration()); err != nil {
			t.Fatal(err)
		}
		return sess
	}

	first := pass()
	testenv.Must(t, sessioncmd.SnapshotRelaunch(st, first, cli, ""))
	pass()
	if len(recorder.launches) != 3 {
		t.Fatalf("lookups = %+v, want capture, snapshot and recapture", recorder.launches)
	}
	for _, got := range recorder.launches {
		if got.Cwd != want.Cwd || got.Profile != want.Profile || got.Env.Get("AGENT_HOME") != "/moved" {
			t.Errorf("lookup under %+v, want %+v", got, want)
		}
	}

	_, err = st.DeleteEnvProfile("second")
	testenv.Must(t, err)
	pass()
	if len(recorder.launches) != 3 {
		t.Fatalf("looked under %+v once the environment was gone", recorder.launches[3:])
	}
}

// A session under a second account keeps its transcript in that account's
// folder, which only the session's environment names.
func TestTranscriptIsReadFromTheSessionsEnvironment(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })
	profile, err := st.SetEnvVars("second", map[string]string{"CLAUDE_CONFIG_DIR": t.TempDir()})
	testenv.Must(t, err)
	builtin := builtinCLIs(t)
	sess := store.Session{ID: "s", Tool: "claude", Cwd: t.TempDir(), AgentSessionID: "abc", Environment: profile.Name}
	path, err := builtin["claude"].Transcript.Path(agentsession.Launch{Cwd: sess.Cwd, Env: profile.Vars}, sess.AgentSessionID)
	testenv.Must(t, err)
	testenv.WriteFile(t, path, `{"type":"assistant","message":{"content":[{"type":"text","text":"from the second account"}]}}`+"\n", time.Now())

	p := &Runner{store: st, transcripts: map[string]transcriptTailCache{}, clis: builtin}
	if _, reply := p.transcriptTail(sess, sess.Cwd); reply != "from the second account" {
		t.Fatalf("reply = %q, want the one in the second account's folder", reply)
	}
}
