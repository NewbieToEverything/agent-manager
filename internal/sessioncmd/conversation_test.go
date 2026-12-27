package sessioncmd

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func conversationStore(t *testing.T) (string, *store.Store) {
	t.Helper()
	configDir := t.TempDir()
	st, err := store.Open(filepath.Join(configDir, "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })
	return configDir, st
}

func createConversationRow(t *testing.T, st *store.Store, id string) {
	t.Helper()
	testenv.Must(t, st.CreateSession(store.Session{ID: id, Name: id, Tool: "pi", Cwd: t.TempDir(), Status: status.Idle}))
}

func storedConversation(t *testing.T, st *store.Store, id string) string {
	t.Helper()
	sess, err := st.Get(id)
	testenv.Must(t, err)
	return sess.AgentSessionID
}

// runningAs makes this test process the hook its launch's agent ran, which
// is the test's parent.
func runningAs(t *testing.T, row string, launch int64) {
	t.Helper()
	t.Setenv(hooks.EnvSessionID, row)
	t.Setenv(hooks.EnvLaunch, strconv.FormatInt(launch, 10))
	t.Setenv(hooks.EnvAgentPID, strconv.Itoa(os.Getppid()))
}

func TestTrackConversationTakesTheIDOrAHookInputField(t *testing.T) {
	configDir, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	runningAs(t, "abcd1234", 0)

	if err := TrackConversation(configDir, []string{"--tool", "pi", "--id", "conv-one"}, strings.NewReader("")); err != nil {
		t.Fatalf("--id: %v", err)
	}
	if got := storedConversation(t, st, "abcd1234"); got != "conv-one" {
		t.Fatalf("after --id the row is on %q", got)
	}
	input := `{"session_id":"conv-two","source":"clear","cwd":"/repo"}`
	if err := TrackConversation(configDir, []string{"--tool", "pi", "--key", "session_id"}, strings.NewReader(input)); err != nil {
		t.Fatalf("--key: %v", err)
	}
	if got := storedConversation(t, st, "abcd1234"); got != "conv-two" {
		t.Fatalf("after --key the row is on %q", got)
	}
	for _, args := range [][]string{
		{"--id", "x"},
		{"--tool", "pi"},
		{"--tool", "pi", "--id", "x", "--key", "session_id"},
	} {
		if err := TrackConversation(configDir, args, strings.NewReader("")); err == nil {
			t.Fatalf("%v was accepted", args)
		}
	}
	if err := TrackConversation(configDir, []string{"--tool", "pi", "--key", "conversationId"}, strings.NewReader(input)); err == nil {
		t.Fatal("hook input without the field was accepted")
	}
}

// Copilot fires the same hooks for a subagent, whose input carries an agentId.
func TestTrackConversationSkipsAReportCarryingTheUnlessField(t *testing.T) {
	configDir, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	runningAs(t, "abcd1234", 0)
	args := []string{"--tool", "pi", "--key", "sessionId", "--unless", "agentId"}
	testenv.Must(t, TrackConversation(configDir, args, strings.NewReader(`{"sessionId":"main-conv"}`)))
	testenv.Must(t, TrackConversation(configDir, args, strings.NewReader(`{"sessionId":"sub-conv","agentId":"sub-conv"}`)))
	if got := storedConversation(t, st, "abcd1234"); got != "main-conv" {
		t.Fatalf("a subagent's report moved the row onto %q", got)
	}
	if err := TrackConversation(configDir, []string{"--tool", "pi", "--id", "x", "--unless", "agentId"}, strings.NewReader("")); err == nil {
		t.Fatal("--unless without --key was accepted")
	}
	if err := TrackConversation(configDir, args, strings.NewReader("not json")); err == nil || !strings.HasPrefix(err.Error(), "hook input") {
		t.Fatalf("non-JSON input = %v, want a hook input error", err)
	}
	if got := storedConversation(t, st, "abcd1234"); got != "main-conv" {
		t.Fatalf("non-JSON input moved the row onto %q", got)
	}
}

// Every conversation a launched agent reported names its session, also the
// ones it has since left: an MCP server keeps the id it started with across
// /clear and /resume. A conversation started by hand has no owner.
func TestConversationOwnerNamesTheSessionThatReportedIt(t *testing.T) {
	configDir, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	runningAs(t, "abcd1234", 0)
	for _, conversation := range []string{"conv-one", "conv-two"} {
		testenv.Must(t, TrackConversation(configDir, []string{"--tool", "pi", "--id", conversation}, strings.NewReader("")))
	}
	for conversation, want := range map[string]string{
		"conv-one":     "abcd1234",
		"conv-two":     "abcd1234",
		"hand-started": "",
		"":             "",
	} {
		t.Setenv(shippedCLI(t, "claude").ConversationEnv, conversation)
		if got := ConversationOwner(configDir); got != want {
			t.Errorf("owner of %q = %q, want %q", conversation, got, want)
		}
	}
	t.Setenv(shippedCLI(t, "claude").ConversationEnv, "conv-one")
	if got := ConversationOwner(filepath.Join(t.TempDir(), "no-state")); got != "" {
		t.Fatalf("owner without a state database = %q, want none", got)
	}
}

// The id goes on to reach a revive's command line, so anything but a plain
// token is refused before it is stored.
func TestTrackConversationRefusesAnIDThatIsNotAPlainToken(t *testing.T) {
	configDir, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	runningAs(t, "abcd1234", 0)
	for _, id := range []string{
		"abc; touch pwned",
		`abc'; touch pwned; echo '`,
		"abc$(touch pwned)",
		"abc\ntouch pwned",
		"../../etc/passwd",
		"-rf",
	} {
		if err := TrackConversation(configDir, []string{"--tool", "pi", "--id", id}, strings.NewReader("")); err == nil {
			t.Errorf("%q was accepted", id)
		}
	}
	if got := storedConversation(t, st, "abcd1234"); got != "" {
		t.Fatalf("a refused id was stored: %q", got)
	}
}

// A global hook runs in every session of its CLI, and a pane an earlier
// release launched carries no launch: both keep today's behavior quietly.
func TestTrackConversationOutsideAStampedLaunchWritesNothing(t *testing.T) {
	configDir, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	for _, env := range []struct{ session, launch string }{{"", "0"}, {"abcd1234", ""}} {
		t.Setenv(hooks.EnvSessionID, env.session)
		t.Setenv(hooks.EnvLaunch, env.launch)
		if err := TrackConversation(configDir, []string{"--tool", "pi", "--key", "session_id"}, strings.NewReader(`{"session_id":"conv"}`)); err != nil {
			t.Fatalf("env %+v: %v", env, err)
		}
		if got := storedConversation(t, st, "abcd1234"); got != "" {
			t.Fatalf("env %+v stored %q", env, got)
		}
	}
}

// A teammate, a CLI the agent ran as a tool and one typed into the pane by
// hand carry the session's environment too, but only the launched agent
// moves the row.
func TestTrackConversationFromAnotherProcessWritesNothing(t *testing.T) {
	configDir, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	runningAs(t, "abcd1234", 0)
	for _, agentPID := range []string{strconv.Itoa(os.Getpid()), ""} {
		t.Setenv(hooks.EnvAgentPID, agentPID)
		if err := TrackConversation(configDir, []string{"--tool", "pi", "--id", "child", "--spawned"}, strings.NewReader("")); err != nil {
			t.Fatalf("agent pid %q: a report from another process is no failure: %v", agentPID, err)
		}
		if got := storedConversation(t, st, "abcd1234"); got != "" {
			t.Fatalf("agent pid %q: row is on %q, want it untouched", agentPID, got)
		}
	}
}

// A conversation the session's settings started outside its pane, in
// Claude Code's daemon after /background, /fork or the agent view, reports
// through the same hook with the session's environment. It is owned, so its
// processes still name the session, but the row stays on the pane's
// conversation. It outlives the launch that started it, so a launch a revive
// replaced still counts. Another tool's hook in the pane records nothing.
func TestTrackConversationOutsideThePaneOwnsTheConversation(t *testing.T) {
	configDir, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	runningAs(t, "abcd1234", 0)
	t.Setenv(hooks.EnvAgentPID, strconv.Itoa(os.Getpid()))
	testenv.Must(t, TrackConversation(configDir, []string{"--tool", "pi", "--id", "background"}, strings.NewReader("")))
	testenv.Must(t, st.SetAgentLaunchedAt("abcd1234", time.Now()))
	testenv.Must(t, TrackConversation(configDir, []string{"--tool", "pi", "--id", "before-revive"}, strings.NewReader("")))
	testenv.Must(t, TrackConversation(configDir, []string{"--tool", "claude", "--id", "other-tool"}, strings.NewReader("")))
	if got := storedConversation(t, st, "abcd1234"); got != "" {
		t.Fatalf("row is on %q, want it untouched", got)
	}
	for conversation, want := range map[string]string{"background": "abcd1234", "before-revive": "abcd1234", "other-tool": ""} {
		t.Setenv(shippedCLI(t, "claude").ConversationEnv, conversation)
		if got := ConversationOwner(configDir); got != want {
			t.Errorf("owner of %q = %q, want %q", conversation, got, want)
		}
	}
}

// Claude Code's agent view runs the conversation the pane shows in its
// daemon, so a /clear typed there reports from outside the pane. Only
// someone viewing a conversation clears it, so that report moves the row,
// while the daemon's other starts, a /background fork among them, do not.
func TestTrackConversationOutsideThePaneFollowsAClear(t *testing.T) {
	configDir, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	runningAs(t, "abcd1234", 0)
	t.Setenv(hooks.EnvAgentPID, strconv.Itoa(os.Getpid()))
	args := []string{"--tool", "pi", "--key", "session_id", "--source", "source"}
	for _, input := range []string{
		`{"session_id":"forked","source":"fork"}`,
		`{"session_id":"dispatched","source":"startup"}`,
		`{"session_id":"resumed","source":"resume"}`,
	} {
		if err := TrackConversation(configDir, args, strings.NewReader(input)); err != nil {
			t.Fatalf("%s: %v", input, err)
		}
		if got := storedConversation(t, st, "abcd1234"); got != "" {
			t.Fatalf("%s moved the row onto %q", input, got)
		}
	}
	testenv.Must(t, TrackConversation(configDir, args, strings.NewReader(`{"session_id":"cleared","source":"clear"}`)))
	if got := storedConversation(t, st, "abcd1234"); got != "cleared" {
		t.Fatalf("a /clear outside the pane left the row on %q", got)
	}
	testenv.Must(t, st.SetAgentLaunchedAt("abcd1234", time.Now()))
	testenv.Must(t, TrackConversation(configDir, args, strings.NewReader(`{"session_id":"cleared-before-revive","source":"clear"}`)))
	if got := storedConversation(t, st, "abcd1234"); got != "cleared" {
		t.Fatalf("a /clear from a replaced launch moved the row onto %q", got)
	}
	for _, conversation := range []string{"forked", "cleared", "cleared-before-revive"} {
		t.Setenv(shippedCLI(t, "claude").ConversationEnv, conversation)
		if got := ConversationOwner(configDir); got != "abcd1234" {
			t.Errorf("owner of %q = %q, want abcd1234", conversation, got)
		}
	}
	if err := TrackConversation(configDir, args, strings.NewReader(`{"session_id":"no-source"}`)); err == nil {
		t.Fatal("hook input without the source field was accepted")
	}
	if err := TrackConversation(configDir, []string{"--tool", "pi", "--id", "x", "--source", "source"}, strings.NewReader("")); err == nil {
		t.Fatal("--source without --key was accepted")
	}
}

// A spawn creates its row once the pane is up, so the agent's first report
// can come first.
func TestTrackConversationWaitsForTheRowToLand(t *testing.T) {
	configDir, st := conversationStore(t)
	runningAs(t, "abcd1234", 0)
	created := make(chan error, 1)
	go func() {
		time.Sleep(300 * time.Millisecond)
		created <- st.CreateSession(store.Session{ID: "abcd1234", Name: "late", Tool: "pi", Cwd: "/tmp", Status: status.Idle})
	}()
	if err := TrackConversation(configDir, []string{"--tool", "pi", "--id", "conv"}, strings.NewReader("")); err != nil {
		t.Fatalf("TrackConversation: %v", err)
	}
	testenv.Must(t, <-created)
	if got := storedConversation(t, st, "abcd1234"); got != "conv" {
		t.Fatalf("row is on %q, want conv", got)
	}
}

func TestReportConversationGivesUpOnALaunchThatNeverLands(t *testing.T) {
	_, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	err := reportConversation(st, "abcd1234", "pi", "conv", 42, 200*time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "has no launch 42") {
		t.Fatalf("err = %v, want the launch named", err)
	}
}

func TestTrackConversationFromALaunchARevivedReplacedChangesNothing(t *testing.T) {
	configDir, st := conversationStore(t)
	createConversationRow(t, st, "abcd1234")
	runningAs(t, "abcd1234", 0)
	testenv.Must(t, TrackConversation(configDir, []string{"--tool", "pi", "--id", "before"}, strings.NewReader("")))
	testenv.Must(t, st.SetAgentLaunchedAt("abcd1234", time.Now()))
	if err := TrackConversation(configDir, []string{"--tool", "pi", "--id", "late"}, strings.NewReader("")); err != nil {
		t.Fatalf("a stale report is no failure: %v", err)
	}
	if got := storedConversation(t, st, "abcd1234"); got != "before" {
		t.Fatalf("row is on %q, want before", got)
	}
}

// hermesRow is a live Hermes row in a fresh HERMES_HOME, whose terminal is
// /dev/ttys029.
func hermesRow(t *testing.T) (*store.Store, *hooks.Manager, store.Session, string) {
	t.Helper()
	configDir, st := conversationStore(t)
	hermesHome := t.TempDir()
	t.Setenv("HERMES_HOME", hermesHome)
	testenv.Must(t, st.CreateSession(store.Session{ID: "abcd1234", Name: "h", Tool: "hermes", Cwd: t.TempDir(), Status: status.Idle, AgentSessionID: "20261008_005433_0c8868"}))
	sess, err := st.Get("abcd1234")
	testenv.Must(t, err)
	manager := hooks.NewManager(configDir)
	testenv.Must(t, os.MkdirAll(manager.Dir(), 0o755))
	return st, manager, sess, hermesHome
}

func writeHermesCrumb(t *testing.T, hermesHome, cwd, id string, written time.Time) {
	t.Helper()
	crumb := filepath.Join(hermesHome, "terminal-sessions", "tty-dev-ttys029")
	testenv.Must(t, os.MkdirAll(filepath.Dir(crumb), 0o755))
	content := fmt.Sprintf(`{"session_id": %q, "cwd": %q, "ts": %.6f}`, id, cwd, float64(written.UnixNano())/1e9)
	testenv.Must(t, os.WriteFile(crumb, []byte(content), 0o644))
}

// After the agent quits, its pane holds a shell again, and a Hermes typed
// into it by hand writes the same terminal's crumb. Only the crumb written
// by the time the agent's own shell marked it ended counts.
func TestSettleConversationIgnoresAHermesTypedIntoThePaneAfterTheAgent(t *testing.T) {
	st, manager, sess, hermesHome := hermesRow(t)
	agentFile := manager.AgentFile(sess.ID)
	testenv.Must(t, os.WriteFile(agentFile, []byte("99999 0 /dev/ttys029\nended\n"), 0o644))
	ended := time.Now().Add(time.Minute)
	testenv.Must(t, os.Chtimes(agentFile, ended, ended))
	writeHermesCrumb(t, hermesHome, sess.Cwd, "20261008_024330_09db2f", ended.Add(30*time.Second))
	settled, err := SettleConversation(st, manager, sess, shippedCLI(t, "hermes"), false, 0)
	if err != nil || settled.AgentSessionID != "20261008_005433_0c8868" || storedConversation(t, st, sess.ID) != "20261008_005433_0c8868" {
		t.Fatalf("hand-typed hermes = %q, %v; want the row left alone", settled.AgentSessionID, err)
	}
	writeHermesCrumb(t, hermesHome, sess.Cwd, "20261008_005341_0d388a", ended.Add(-100*time.Millisecond))
	settled, err = SettleConversation(st, manager, sess, shippedCLI(t, "hermes"), false, 0)
	if err != nil || settled.AgentSessionID != "20261008_005341_0d388a" {
		t.Fatalf("the agent's own close = %q, %v; want its conversation", settled.AgentSessionID, err)
	}
}
