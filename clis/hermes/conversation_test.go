package hermes

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

type sessionRow struct {
	id, source, cwd string
	started         time.Time
	// activity is last_activity_at; zero leaves it NULL, so the activity
	// reads as the session start until its first heartbeat.
	activity time.Time
}

func writeStateDB(t *testing.T, rows ...sessionRow) string {
	t.Helper()
	return writeStateDBAt(t, filepath.Join(t.TempDir(), "state.db"), rows...)
}

func writeStateDBAt(t *testing.T, path string, rows ...sessionRow) string {
	t.Helper()
	testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
	db, err := sql.Open("sqlite", path)
	testenv.Must(t, err)
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.ExecContext(context.Background(), `CREATE TABLE sessions (
		id TEXT PRIMARY KEY,
		source TEXT NOT NULL,
		cwd TEXT,
		started_at REAL NOT NULL,
		last_activity_at REAL
	);
	CREATE TABLE messages (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		session_id TEXT NOT NULL,
		timestamp REAL NOT NULL
	)`); err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		var activity any
		if !row.activity.IsZero() {
			activity = float64(row.activity.UnixNano()) / float64(time.Second)
		}
		if _, err := db.ExecContext(context.Background(), `INSERT INTO sessions (id, source, cwd, started_at, last_activity_at) VALUES (?, ?, ?, ?, ?)`,
			row.id, row.source, row.cwd, float64(row.started.UnixNano())/float64(time.Second), activity); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

// setActivity stamps a session's activity heartbeat, as a resumed
// session's first turn does.
func setActivity(t *testing.T, path, id string, at time.Time) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	testenv.Must(t, err)
	defer db.Close()
	if _, err := db.ExecContext(context.Background(), `UPDATE sessions SET last_activity_at = ? WHERE id = ?`,
		float64(at.UnixNano())/float64(time.Second), id); err != nil {
		t.Fatal(err)
	}
}

// addMessage appends a message row, the other half of hermes's activity signal
// for a session whose heartbeat has not stamped yet.
func addMessage(t *testing.T, path, sessionID string, at time.Time) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	testenv.Must(t, err)
	defer db.Close()
	if _, err := db.ExecContext(context.Background(), `INSERT INTO messages (session_id, timestamp) VALUES (?, ?)`,
		sessionID, float64(at.UnixNano())/float64(time.Second)); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureHermesPicksSessionAfterLaunchInCwd(t *testing.T) {
	launch := time.Now()
	path := writeStateDB(t,
		sessionRow{id: "old", source: "cli", cwd: "/repo", started: launch.Add(-time.Hour)},
		sessionRow{id: "just-before", source: "cli", cwd: "/repo", started: launch.Add(-time.Second)},
		sessionRow{id: "other", source: "cli", cwd: "/elsewhere", started: launch.Add(time.Second)},
		sessionRow{id: "tui", source: "tui", cwd: "/repo", started: launch.Add(time.Second)},
		sessionRow{id: "ours", source: "cli", cwd: "/repo", started: launch.Add(2 * time.Second)},
	)

	id, ok := capture(path, "/repo", launch, map[string]bool{})
	if !ok || id != "ours" {
		t.Fatalf("got id=%q ok=%v, want ours true", id, ok)
	}
}

func TestCaptureHermesSkipsClaimed(t *testing.T) {
	launch := time.Now()
	path := writeStateDB(t,
		sessionRow{id: "first", source: "cli", cwd: "/repo", started: launch.Add(time.Second)},
		sessionRow{id: "second", source: "cli", cwd: "/repo", started: launch.Add(2 * time.Second)},
	)

	id, ok := capture(path, "/repo", launch, map[string]bool{"first": true})
	if !ok || id != "second" {
		t.Fatalf("got id=%q ok=%v, want second true", id, ok)
	}
}

func TestHermesStateDBFollowsHermesHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	if got := stateDB(agentsession.ManagerEnv, ""); got != filepath.Join(home, "state.db") {
		t.Fatalf("stateDB() = %q", got)
	}
}

func TestHermesStateDBFollowsStickyProfile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	testenv.Must(t, os.WriteFile(filepath.Join(home, "active_profile"), []byte("coder\n"), 0o644))
	want := filepath.Join(home, "profiles", "coder", "state.db")
	if got := stateDB(agentsession.ManagerEnv, ""); got != want {
		t.Fatalf("stateDB() = %q want %q", got, want)
	}
}

func TestHermesStateDBKeepsExplicitProfileHome(t *testing.T) {
	home := filepath.Join(t.TempDir(), "profiles", "research")
	t.Setenv("HERMES_HOME", home)
	if got := stateDB(agentsession.ManagerEnv, ""); got != filepath.Join(home, "state.db") {
		t.Fatalf("stateDB() = %q", got)
	}
}

// hermes's post-resume signal is its activity columns, not a file mtime.
func TestRecaptureHermesBindsTheConversationThatTurnedAgain(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	base := time.Now().Add(-time.Hour)
	path := writeStateDB(t,
		sessionRow{id: "old", source: "cli", cwd: "/repo", started: base},
	)
	t.Setenv("HERMES_HOME", filepath.Dir(path))
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("an untouched conversation must not bind, got %q", id)
	}
	// The resumed session's first turn stamps the activity heartbeat.
	setActivity(t, path, "old", base.Add(10*time.Second))
	id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{})
	if !ok || id != "old" {
		t.Fatalf("got id=%q ok=%v, want old true", id, ok)
	}
}

func TestRecaptureHermesRefusesTwoThatTurnedAgain(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	base := time.Now().Add(-time.Hour)
	path := writeStateDB(t,
		sessionRow{id: "first", source: "cli", cwd: "/repo", started: base},
		sessionRow{id: "second", source: "cli", cwd: "/repo", started: base},
	)
	t.Setenv("HERMES_HOME", filepath.Dir(path))
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	setActivity(t, path, "first", base.Add(10*time.Second))
	setActivity(t, path, "second", base.Add(20*time.Second))

	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("expected no match for two candidates, got %q", id)
	}
}

// A session whose heartbeat never stamped still signals its resumed turn
// through a fresh message row, which outruns started_at.
func TestRecaptureHermesBindsOnANewMessageWithoutAHeartbeat(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	base := time.Now().Add(-time.Hour)
	path := writeStateDB(t,
		sessionRow{id: "old", source: "cli", cwd: "/repo", started: base},
	)
	t.Setenv("HERMES_HOME", filepath.Dir(path))
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("an untouched conversation must not bind, got %q", id)
	}
	addMessage(t, path, "old", base.Add(10*time.Second))
	id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{})
	if !ok || id != "old" {
		t.Fatalf("got id=%q ok=%v, want old true", id, ok)
	}
}

// A heartbeat the snapshot already saw must not hide a newer message: the
// activity is the newest of the two, so the resumed turn still binds.
func TestRecaptureHermesBindsOnANewerMessageAfterAHeartbeat(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	base := time.Now().Add(-time.Hour)
	path := writeStateDB(t,
		sessionRow{id: "old", source: "cli", cwd: "/repo", started: base, activity: base.Add(time.Second)},
	)
	t.Setenv("HERMES_HOME", filepath.Dir(path))
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: "/repo"})
	testenv.Must(t, err)
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{}); ok {
		t.Fatalf("an untouched conversation must not bind, got %q", id)
	}
	addMessage(t, path, "old", base.Add(10*time.Second))
	id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: "/repo"}, snapshot, map[string]bool{})
	if !ok || id != "old" {
		t.Fatalf("got id=%q ok=%v, want old true", id, ok)
	}
}

// hermes keeps one state.db per profile, so a session launched with
// --profile saves its conversation under profiles/<p>, not the default home.
func TestCaptureHermesReadsTheLaunchProfileStore(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	launchedAt := time.Now()
	writeStateDBAt(t, filepath.Join(home, "state.db"),
		sessionRow{id: "default-conv", source: "cli", cwd: "/repo", started: launchedAt.Add(time.Second)})
	writeStateDBAt(t, filepath.Join(home, "profiles", "work", "state.db"),
		sessionRow{id: "work-conv", source: "cli", cwd: "/repo", started: launchedAt.Add(time.Second)})

	for profile, want := range map[string]string{"work": "work-conv", "": "default-conv"} {
		launch := agentsession.Launch{Cwd: "/repo", Profile: profile}
		if id, ok := store.Capture(launch, launchedAt, map[string]bool{}, ""); !ok || id != want {
			t.Errorf("profile %q: got id=%q ok=%v, want %s true", profile, id, ok, want)
		}
	}
}

func TestRecaptureHermesReadsTheLaunchProfileStore(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	base := time.Now().Add(-time.Hour)
	paths := map[string]string{
		"":     filepath.Join(home, "state.db"),
		"work": filepath.Join(home, "profiles", "work", "state.db"),
	}
	want := map[string]string{"": "default-conv", "work": "work-conv"}
	for profile, path := range paths {
		writeStateDBAt(t, path, sessionRow{id: want[profile], source: "cli", cwd: "/repo", started: base})
	}
	for profile, path := range paths {
		launch := agentsession.Launch{Cwd: "/repo", Profile: profile}
		snapshot, err := store.Snapshot(launch)
		testenv.Must(t, err)
		if id, ok := agentsession.Recapture(store, launch, snapshot, map[string]bool{}); ok {
			t.Fatalf("profile %q: an untouched conversation must not bind, got %q", profile, id)
		}
		setActivity(t, path, want[profile], base.Add(10*time.Second))
		if id, ok := agentsession.Recapture(store, launch, snapshot, map[string]bool{}); !ok || id != want[profile] {
			t.Fatalf("profile %q: got id=%q ok=%v, want %s true", profile, id, ok, want[profile])
		}
	}
}

// Against the profile's own store every conversation looks new to a snapshot
// of the default one, so it must not bind an untouched conversation.
func TestRecaptureHermesRefusesAnotherStoresSnapshot(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	base := time.Now().Add(-time.Hour)
	defaultDB := writeStateDBAt(t, filepath.Join(home, "state.db"),
		sessionRow{id: "default-conv", source: "cli", cwd: "/repo", started: base})
	writeStateDBAt(t, filepath.Join(home, "profiles", "work", "state.db"),
		sessionRow{id: "work-conv", source: "cli", cwd: "/repo", started: base})

	noProfile := agentsession.Launch{Cwd: "/repo"}
	work := agentsession.Launch{Cwd: "/repo", Profile: "work"}
	named, err := store.Snapshot(noProfile)
	testenv.Must(t, err)
	legacy := map[string]int64{"default-conv": named["default-conv"]}
	for label, snapshot := range map[string]map[string]int64{"named": named, "legacy": legacy} {
		if id, ok := agentsession.Recapture(store, work, snapshot, map[string]bool{}); ok {
			t.Errorf("%s default-store snapshot bound %q under profile work", label, id)
		}
	}
	setActivity(t, defaultDB, "default-conv", base.Add(10*time.Second))
	if id, ok := agentsession.Recapture(store, noProfile, legacy, map[string]bool{}); !ok || id != "default-conv" {
		t.Errorf("legacy snapshot without a profile: got id=%q ok=%v, want default-conv true", id, ok)
	}
}

func TestHermesStateDBIgnoresATrailingSeparator(t *testing.T) {
	home := filepath.Join(t.TempDir(), "profiles", "personal")
	env := agentsession.Env{"HERMES_HOME": home + string(filepath.Separator)}
	want := filepath.Join(filepath.Dir(home), "work", "state.db")
	if got := stateDB(env, "work"); got != want {
		t.Fatalf("stateDB = %q, want %q", got, want)
	}
}

// Hermes 1.1.1 turns the source of a CLI or desktop conversation into "local"
// moments after it starts, and only created_source still tells them apart.
func TestHermesConversationRelabelledLocalIsStillFound(t *testing.T) {
	cli := clitest.Load(t, CLI)
	cwd, home, launchedAt := agentsession.ResolvePath(t.TempDir()), t.TempDir(), time.Now().Add(-time.Minute)
	path := writeStateDBAt(t, filepath.Join(home, "state.db"),
		sessionRow{id: "desktop-conv", source: "local", cwd: cwd, started: launchedAt.Add(time.Second)},
		sessionRow{id: "cli-conv", source: "local", cwd: cwd, started: launchedAt.Add(2 * time.Second)},
	)
	db, err := sql.Open("sqlite", path)
	testenv.Must(t, err)
	t.Cleanup(func() { _ = db.Close() })
	_, err = db.Exec(`ALTER TABLE sessions ADD COLUMN created_source TEXT;
		UPDATE sessions SET created_source = CASE id WHEN 'cli-conv' THEN 'cli' ELSE 'desktop' END`)
	testenv.Must(t, err)

	launch := agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"HERMES_HOME": home}}
	if id, ok := cli.Conversations.Capture(launch, launchedAt, map[string]bool{}, ""); !ok || id != "cli-conv" {
		t.Errorf("captured %q %v, want cli-conv", id, ok)
	}
	for id, want := range map[string]bool{"cli-conv": true, "desktop-conv": false} {
		if saved, err := cli.HasSaved("hermes", id, launch); err != nil || saved != want {
			t.Errorf("%s saved = %v %v, want %v", id, saved, err, want)
		}
	}
	snapshot, err := cli.Conversations.Snapshot(launch)
	testenv.Must(t, err)
	setActivity(t, path, "cli-conv", time.Now())
	if id, ok := agentsession.Recapture(cli.Conversations, launch, snapshot, map[string]bool{}); !ok || id != "cli-conv" {
		t.Errorf("recaptured %q %v, want cli-conv", id, ok)
	}
}

func TestSavedReadsTheHomeAndProfileTheLaunchSelects(t *testing.T) {
	cwd, hermesHome := agentsession.ResolvePath(t.TempDir()), t.TempDir()
	writeStateDBAt(t, filepath.Join(hermesHome, "profiles", "work", "state.db"), sessionRow{id: "conv-hermes", source: "cli", cwd: cwd, started: time.Now()})
	cli := clitest.Load(t, CLI)
	launch := agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"HERMES_HOME": hermesHome}, Profile: "work"}
	if saved, err := cli.HasSaved("hermes", "conv-hermes", launch); err != nil || !saved {
		t.Errorf("conv-hermes under %+v = %v %v, want saved", launch, saved, err)
	}
	launch.Profile = ""
	if saved, _ := cli.HasSaved("hermes", "conv-hermes", launch); saved {
		t.Error("a hermes conversation saved under profile work was found under the default profile")
	}
}

// hermes writes the crumb under the home it runs with, so a session's profile
// and environment both decide where it is.
func TestHermesCrumbIsReadFromTheLaunchsHome(t *testing.T) {
	cli := clitest.Load(t, CLI)
	home, cwd, launched := t.TempDir(), t.TempDir(), time.Now().Add(-time.Minute)
	crumb := filepath.Join(home, "profiles", "work", "terminal-sessions", "tty-dev-ttys029")
	testenv.WriteFile(t, crumb, fmt.Sprintf(`{"session_id": "work-conv", "cwd": %q, "ts": %d}`, cwd, time.Now().Unix()), time.Now())
	launch := agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"HERMES_HOME": home}, Profile: "work"}
	if id, err := cli.Closing(conversation.Agent{TTY: "/dev/ttys029"}, launched, time.Time{}, launch); err != nil || id != "work-conv" {
		t.Fatalf("crumb = %q, %v, want work-conv", id, err)
	}
}

func TestHermesConversationReadsTheTerminalsCrumb(t *testing.T) {
	cli := clitest.Load(t, CLI)
	home := t.TempDir()
	t.Setenv("HERMES_HOME", home)
	cwd := t.TempDir()
	launched := time.Unix(1791410000, 0)
	writeCrumb := func(name, sessionID, dir string, written time.Time) {
		t.Helper()
		content := fmt.Sprintf(`{"session_id": %q, "cwd": %q, "ts": %f}`, sessionID, dir, float64(written.UnixNano())/1e9)
		path := filepath.Join(home, "terminal-sessions", name)
		testenv.Must(t, os.MkdirAll(filepath.Dir(path), 0o755))
		testenv.Must(t, os.WriteFile(path, []byte(content), 0o644))
	}
	read := func(tty string, until time.Time) string {
		t.Helper()
		id, err := cli.Closing(conversation.Agent{TTY: tty}, launched, until, agentsession.Launch{Cwd: cwd})
		testenv.Must(t, err)
		return id
	}
	writeCrumb("tty-dev-ttys029", "20261008_005341_0d388a", cwd, launched.Add(time.Minute))
	writeCrumb("tty-dev-pts-3", "20261008_005342_2cbb4e", cwd, launched.Add(time.Minute))
	if id := read("/dev/ttys029", time.Time{}); id != "20261008_005341_0d388a" {
		t.Fatalf("macOS terminal = %q", id)
	}
	if id := read("/dev/pts/3", time.Time{}); id != "20261008_005342_2cbb4e" {
		t.Fatalf("Linux terminal = %q", id)
	}
	if id := read("/dev/ttys029", launched.Add(30*time.Second)); id != "" {
		t.Fatalf("a crumb written after the row died = %q", id)
	}
	if id := read("not a tty", time.Time{}); id != "" {
		t.Fatalf("no terminal = %q", id)
	}
	writeCrumb("tty-dev-ttys029", "before", cwd, launched.Add(-time.Second))
	if id := read("/dev/ttys029", time.Time{}); id != "" {
		t.Fatalf("a crumb from before the launch = %q", id)
	}
	writeCrumb("tty-dev-ttys029", "elsewhere", t.TempDir(), launched.Add(time.Minute))
	if id := read("/dev/ttys029", time.Time{}); id != "" {
		t.Fatalf("a crumb for another directory = %q", id)
	}
}
