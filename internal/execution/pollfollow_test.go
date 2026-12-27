package execution

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// followingPoller is a poller over one muse row whose launch recorded this
// test process as its agent.
func followingPoller(t *testing.T, launch int64) (*Runner, store.Session) {
	t.Helper()
	p, sess := newTestPollerWithSession(t)
	p.clis = map[string]config.CLI{"codex": builtinCLIs(t)["muse"]}
	testenv.Must(t, os.MkdirAll(p.hooks.Dir(), 0o755))
	record := fmt.Sprintf("%d %d /dev/ttys001\n", os.Getpid(), launch)
	testenv.Must(t, os.WriteFile(p.hooks.AgentFile(sess.ID), []byte(record), 0o644))
	held := filepath.Join(t.TempDir(), "muse", "sessions", "01a1183b-cbc5.json")
	testenv.Must(t, os.MkdirAll(filepath.Dir(held), 0o755))
	file, err := os.Create(held)
	testenv.Must(t, err)
	t.Cleanup(func() { file.Close() })
	return p, sess
}

func TestPollerFollowsTheConversationTheAgentHolds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows lists no process's open files")
	}
	p, sess := followingPoller(t, 0)
	testenv.Must(t, p.followConversation(&sess, true, false))
	stored, err := p.store.Get(sess.ID)
	testenv.Must(t, err)
	if sess.AgentSessionID != "01a1183b-cbc5" || stored.AgentSessionID != "01a1183b-cbc5" {
		t.Fatalf("row = %q, stored %q; want the held conversation", sess.AgentSessionID, stored.AgentSessionID)
	}
}

// A record from a launch the row has since moved past names an agent that
// no longer speaks for it.
func TestPollerIgnoresAnAgentFromAnotherLaunch(t *testing.T) {
	p, sess := followingPoller(t, store.LaunchStamp(time.Unix(1700000000, 0)))
	testenv.Must(t, p.followConversation(&sess, true, false))
	if stored, err := p.store.Get(sess.ID); err != nil || stored.AgentSessionID != "" {
		t.Fatalf("stored = %q, %v; want the row left alone", stored.AgentSessionID, err)
	}
}

// A row whose agent record cannot be read must not stop the pass for every
// other row, and a failure that lasts is reported once.
func TestPollerSkipsARowWhoseConversationCannotBeRead(t *testing.T) {
	m := buildModel(t)
	m.poller.clis = map[string]config.CLI{"claude": builtinCLIs(t)["hermes"]}
	socket := m.tmux.SocketPath()
	for _, id := range []string{"broken01", "healthy1"} {
		testenv.Must(t, m.store.CreateSession(store.Session{ID: id, Name: id, Tool: "claude", Cwd: t.TempDir(), Status: status.Idle, TmuxSocket: socket}))
	}
	testenv.Must(t, os.MkdirAll(m.hooks.Dir(), 0o755))
	testenv.Must(t, os.WriteFile(m.hooks.AgentFile("broken01"), []byte("not a record\n"), 0o644))
	result := m.poller.Step()
	if result.Err != nil {
		t.Fatalf("the pass stopped at the broken row: %v", result.Err)
	}
	if !strings.Contains(result.Snapshot.FollowWarning, "broken01") {
		t.Fatalf("FollowWarning = %q, want the broken row named", result.Snapshot.FollowWarning)
	}
	for _, id := range []string{"broken01", "healthy1"} {
		if sess, err := m.store.Get(id); err != nil || sess.Status != status.Dead {
			t.Fatalf("%s = %q, %v; want the pass to mark it dead", id, sess.Status, err)
		}
	}
	if again := m.poller.Step(); again.Err != nil || again.Snapshot.FollowWarning != "" {
		t.Fatalf("second pass = %v, %q; want the same failure left unreported", again.Err, again.Snapshot.FollowWarning)
	}
}

// Grok's log outlives the agent, so a switch made while no manager was
// watching still moves a row whose pane has since died.
func TestPollerFollowsADeadAgentsSwitchFromGroksLog(t *testing.T) {
	p, sess := newTestPollerWithSession(t)
	p.clis = map[string]config.CLI{"codex": builtinCLIs(t)["grok"]}
	testenv.Must(t, os.MkdirAll(p.hooks.Dir(), 0o755))
	const quitPID = 999999
	record := fmt.Sprintf("%d %d /dev/ttys001\n", quitPID, store.LaunchStamp(sess.AgentLaunchedAt))
	testenv.Must(t, os.WriteFile(p.hooks.AgentFile(sess.ID), []byte(record), 0o644))
	grokHome := t.TempDir()
	t.Setenv("GROK_HOME", grokHome)
	testenv.Must(t, os.MkdirAll(filepath.Join(grokHome, "logs"), 0o755))
	loggedAt := time.Now().Format(time.RFC3339Nano)
	log := fmt.Sprintf("{\"ts\":%q,\"pid\":%d,\"sid\":\"019a1c2d-0000-7000-8000-000000000001\"}\n{\"ts\":%q,\"pid\":%d,\"sid\":\"019a1c2d-0000-7000-8000-000000000002\"}\n", loggedAt, quitPID, loggedAt, quitPID)
	testenv.Must(t, os.WriteFile(filepath.Join(grokHome, "logs", "unified.jsonl"), []byte(log), 0o644))
	testenv.Must(t, p.followConversation(&sess, false, true))
	stored, err := p.store.Get(sess.ID)
	testenv.Must(t, err)
	if stored.AgentSessionID != "019a1c2d-0000-7000-8000-000000000002" {
		t.Fatalf("stored %q, want the conversation grok last logged for the agent", stored.AgentSessionID)
	}
}
