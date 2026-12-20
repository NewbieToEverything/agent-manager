package execution

import (
	"database/sql"
	"fmt"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/git"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/launch"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/tmux"

	"github.com/google/uuid"
)

type twoManagers struct {
	store   *store.Store
	driver  *tmux.Driver
	cfg     config.Config
	engine  *status.Engine
	hooks   *hooks.Manager
	gitDrv  *git.Driver
	dbPath  string
	runnerA *Runner
	runnerB *Runner
}

func pair(t *testing.T, sameSocket bool) *twoManagers {
	t.Helper()
	cfg := config.Config{
		Tools: map[string]config.Tool{
			"ready-tool": {
				Command:        `sh -c 'printf "❯ "; while IFS= read -r line; do printf "\n❯ "; done'`,
				DefaultStatus:  status.Idle,
				ActivityCutoff: "(?m)^❯",
			},
		},
	}
	dbPath := filepath.Join(t.TempDir(), "state.db")
	st, err := store.Open(dbPath)
	testenv.Must(t, err)
	driver, err := tmux.NewWithSocket(testSocket)
	testenv.Must(t, err)
	engine, err := status.NewEngine(cfg)
	testenv.Must(t, err)
	hooksM := hooks.NewManager(t.TempDir())
	gitDrv, _ := git.New()
	p := &twoManagers{store: st, driver: driver, cfg: cfg, engine: engine, hooks: hooksM, gitDrv: gitDrv, dbPath: dbPath}
	p.runnerA = New(Dependencies{Store: st, TMux: driver, Engine: engine, Hooks: hooksM, Git: gitDrv}, OptionsFromConfig(cfg))
	if sameSocket {
		p.runnerB = New(Dependencies{Store: st, TMux: driver, Engine: engine, Hooks: hooksM, Git: gitDrv}, OptionsFromConfig(cfg))
	} else {
		other, err := tmux.NewWithSocket("amexectest-b")
		testenv.Must(t, err)
		p.runnerB = New(Dependencies{Store: st, TMux: other, Engine: engine, Hooks: hooksM, Git: gitDrv}, OptionsFromConfig(cfg))
	}
	t.Cleanup(func() {
		for _, sess := range listAll(t, st) {
			driver.Kill(sess.ID)
		}
		st.Close()
	})
	return p
}

func listAll(t *testing.T, st *store.Store) []store.Session {
	t.Helper()
	sessions, err := st.ListSessions(true)
	testenv.Must(t, err)
	return sessions
}

func rawSQL(t *testing.T, dbPath, query string) {
	t.Helper()
	db, err := sql.Open("sqlite", dbPath+"?_pragma=busy_timeout(5000)")
	testenv.Must(t, err)
	defer db.Close()
	if _, err := db.Exec(query); err != nil {
		t.Fatalf("fixture SQL: %v", err)
	}
}

func (p *twoManagers) ageHeartbeat(t *testing.T, to time.Time) {
	t.Helper()
	rawSQL(t, p.dbPath, fmt.Sprintf("UPDATE settings SET value = %d WHERE key = 'poller_heartbeat';", to.UnixNano()))
}

func (p *twoManagers) spawnReady(t *testing.T) store.Session {
	t.Helper()
	id := uuid.NewString()[:8]
	tool := p.cfg.Tools["ready-tool"]
	plan := launch.Assemble("ready-tool", tool, "", false, false)
	cwd := t.TempDir()
	command, env, _, err := launch.Environment(p.hooks, "ready-tool", tool, plan.Command, id, cwd, time.Time{}, nil)
	testenv.Must(t, err)
	testenv.Must(t, p.driver.Create(id, cwd, command, env, 80, 24))
	now := time.Now()
	sess := store.Session{
		ID: id, Name: "worker", Tool: "ready-tool", Cwd: t.TempDir(),
		Status: status.Starting, CreatedAt: now, LastStatusAt: now,
		TmuxSocket: p.driver.SocketPath(),
	}
	testenv.Must(t, p.store.CreateSession(sess))
	return sess
}

func TestSecondManagerTakesOverOnlyWhenTheFirstAges(t *testing.T) {
	p := pair(t, false)
	legacy := store.Session{ID: "legacysess", Name: "legacy", Tool: "ready-tool", Cwd: t.TempDir(), Status: status.Working}
	testenv.Must(t, p.store.CreateSession(legacy))
	testenv.Must(t, p.store.SetTmuxSocket(legacy.ID, ""))
	now := time.Now()
	holder, err := p.store.ClaimPoller(p.driver.SocketPath(), now)
	if err != nil || holder != p.driver.SocketPath() {
		t.Fatalf("pre-stamp = %q, %v", holder, err)
	}
	p.runnerA.heartbeatAt = now

	p.ageHeartbeat(t, now.Add(-40*time.Second))
	res := p.runnerB.Step()
	if res.Err != nil {
		t.Fatalf("B first step: %v", res.Err)
	}
	if !res.Snapshot.LeadingManager {
		t.Fatal("B took the step but reads itself as not leading")
	}
	got, err := p.store.Get(legacy.ID)
	testenv.Must(t, err)
	if got.Status != status.Dead {
		t.Fatalf("legacy session = %q, want the new leading manager to speak for it (dead)", got.Status)
	}

	p.runnerA.heartbeatAt = time.Time{}
	res = p.runnerA.Step()
	if res.Err != nil {
		t.Fatalf("A return step: %v", res.Err)
	}
	if res.Snapshot.LeadingManager {
		t.Fatal("A read itself as leading behind B's fresh stamp")
	}
	got, err = p.store.Get(legacy.ID)
	testenv.Must(t, err)
	if got.Status != status.Dead {
		t.Fatalf("fenced session = %q, want it left to the leading manager", got.Status)
	}

	p.ageHeartbeat(t, now.Add(-40*time.Second))
	p.runnerA.heartbeatAt = time.Time{}
	res = p.runnerA.Step()
	if res.Err != nil {
		t.Fatalf("A reclaim step: %v", res.Err)
	}
	if !res.Snapshot.LeadingManager {
		t.Fatal("A never reclaimed after B's stamp aged")
	}
}

func TestStaleClaimFromABlockedManagerIsRetiredNotRedelivered(t *testing.T) {
	p := pair(t, true)
	sess := p.spawnReady(t)
	res := p.runnerA.Step()
	if res.Err != nil {
		t.Fatalf("A first step: %v", res.Err)
	}
	body := "drop me on purpose"
	id, err := p.store.Enqueue(store.InboxMessage{
		SessionID: sess.ID, SenderID: "sender01", SenderName: "payments-fix",
		Body: body, Fingerprint: body, SentAt: time.Now(),
	}, store.DefaultInboxLimits)
	testenv.Must(t, err)
	now := time.Now()
	claimed, err := p.store.ClaimMessage(id, now)
	if err != nil || !claimed {
		t.Fatalf("claim = %v, %v", claimed, err)
	}
	rawSQL(t, p.dbPath, fmt.Sprintf("UPDATE session_inbox SET claimed_at = %d WHERE id = %d;", now.Add(-31*time.Second).UnixNano(), id))

	// B delivers only once a poll reads the agent idle, which a slow psmux
	// pane can take a few ticks to show.
	deadline := time.Now().Add(10 * time.Second)
	for res = p.runnerB.Step(); res.Err == nil && res.Snapshot.DeliveryErr == nil && time.Now().Before(deadline); res = p.runnerB.Step() {
		time.Sleep(100 * time.Millisecond)
	}
	if res.Err != nil {
		t.Fatalf("B step returned fatal err: %v", res.Err)
	}
	if res.Snapshot.DeliveryErr == nil || !strings.Contains(res.Snapshot.DeliveryErr.Error(), "dropped an unconfirmed message") {
		t.Fatalf("B step DeliveryErr = %v, want the stale claim retired with a drop report", res.Snapshot.DeliveryErr)
	}
	state, err := p.store.Message(id, "sender01")
	testenv.Must(t, err)
	if state.DroppedAt.IsZero() || state.DeliveredAt.IsZero() {
		t.Fatalf("retired message = %+v, want drop and terminal marks", state)
	}
	pane, err := p.driver.CapturePane(sess.ID)
	testenv.Must(t, err)
	if strings.Contains(pane, body) {
		t.Fatalf("pane carries the retired message: %q", pane)
	}
	res = p.runnerA.Step()
	if res.Err != nil {
		t.Fatalf("A step after retirement: %v", res.Err)
	}
	pane, err = p.driver.CapturePane(sess.ID)
	testenv.Must(t, err)
	if strings.Contains(pane, body) {
		t.Fatalf("late tick typed the retired message: %q", pane)
	}
}

func TestInboxRetirementDuringInFlightSendPreservesTerminalState(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	p := pair(t, true)
	sess := p.spawnReady(t)
	var pane string
	var paneErr error
	if !testenv.WaitFor(5*time.Second, func() bool {
		pane, paneErr = p.driver.CapturePane(sess.ID)
		return paneErr == nil && strings.Contains(pane, "❯")
	}) {
		t.Fatalf("fixture prompt not ready: %q, %v", pane, paneErr)
	}
	body := "inflight-retirement-probe"
	id, err := p.store.Enqueue(store.InboxMessage{
		SessionID: sess.ID, SenderID: "sender01", SenderName: "race-probe",
		Body: body, Fingerprint: body, SentAt: time.Now(),
	}, store.DefaultInboxLimits)
	testenv.Must(t, err)
	peer, err := store.Open(p.dbPath)
	testenv.Must(t, err)
	t.Cleanup(func() { peer.Close() })
	p.runnerB.store = peer
	realTMux, err := exec.LookPath("tmux")
	testenv.Must(t, err)
	fixture := t.TempDir()
	blocked := filepath.Join(fixture, "blocked")
	release := filepath.Join(fixture, "release")
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
	script := "#!/bin/sh\nfor arg do\nif [ \"$arg\" = load-buffer ]; then\n" +
		": > " + quote(blocked) + "\n" +
		"n=0\nwhile [ ! -f " + quote(release) + " ]; do\n" +
		"n=$((n+1))\n[ \"$n\" -lt 1000 ] || exit 99\nsleep 0.01\ndone\nfi\ndone\n" +
		"exec " + quote(realTMux) + " \"$@\"\n"
	testenv.Must(t, os.WriteFile(filepath.Join(fixture, "tmux"), []byte(script), 0o700))
	t.Setenv("PATH", fixture+string(os.PathListSeparator)+os.Getenv("PATH"))
	p.runnerA.tmux, err = tmux.NewWithSocket(testSocket)
	testenv.Must(t, err)
	type outcome struct {
		sent bool
		err  error
	}
	done := make(chan outcome, 1)
	go func() {
		sent, err := p.runnerA.maybeDeliverInbox(sess, pane, status.Idle, true)
		done <- outcome{sent, err}
	}()
	joined := false
	t.Cleanup(func() {
		os.WriteFile(release, nil, 0o600)
		if !joined {
			select {
			case <-done:
			case <-time.After(12 * time.Second):
				t.Error("blocked delivery did not stop")
			}
		}
	})
	if !testenv.WaitFor(5*time.Second, func() bool {
		_, err := os.Stat(blocked)
		return err == nil
	}) {
		t.Fatal("delivery did not reach the post-claim paste boundary")
	}
	claim, err := peer.Message(id, "sender01")
	if err != nil || claim.ClaimedAt.IsZero() {
		t.Fatalf("blocked send has no durable claim: %+v, %v", claim, err)
	}
	rawSQL(t, p.dbPath, fmt.Sprintf("UPDATE session_inbox SET claimed_at = %d WHERE id = %d", time.Now().Add(-31*time.Second).UnixNano(), id))
	if sent, err := p.runnerB.maybeDeliverInbox(sess, pane, status.Idle, true); sent || err == nil {
		t.Fatalf("peer retirement = %v, %v", sent, err)
	}
	retired, err := peer.Message(id, "sender01")
	if err != nil || retired.DroppedAt.IsZero() || retired.DeliveredAt.IsZero() {
		t.Fatalf("retired claim = %+v, %v", retired, err)
	}
	testenv.Must(t, os.WriteFile(release, nil, 0o600))
	var result outcome
	select {
	case result = <-done:
		joined = true
	case <-time.After(12 * time.Second):
		t.Fatal("released delivery did not finish")
	}
	final, err := peer.Message(id, "sender01")
	if err != nil || !final.DroppedAt.Equal(retired.DroppedAt) || !final.DeliveredAt.Equal(retired.DeliveredAt) {
		t.Fatalf("late completion changed terminal retirement: before=%+v after=%+v err=%v", retired, final, err)
	}
	after, err := p.driver.CapturePane(sess.ID)
	testenv.Must(t, err)
	t.Logf("retirement probe: late_paste=%v runner_reported_sent=%v send_error=%v", strings.Contains(after, body), result.sent, result.err)
}
