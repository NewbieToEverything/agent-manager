package execution

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/testfixture"
)

func TestFlaggedSessionWaitsUntilTheNextTurn(t *testing.T) {
	m := buildModel(t)
	sess := spawnedSession(t, m, "claude-hooked")
	waitForPaneChild(t, m, sess.ID, testfixture.HookedCatProcess())
	banners := &notifyRecorder{}
	step := func(want string, flagged bool) {
		t.Helper()
		m.poller.notifyFn = banners.fn()
		if result := m.poller.Step(); result.Err != nil {
			t.Fatalf("step: %v", result.Err)
		}
		got, err := m.store.Get(sess.ID)
		testenv.Must(t, err)
		if got.Status != want || got.Flagged != flagged {
			t.Fatalf("status = %q flagged = %v, want %q %v", got.Status, got.Flagged, want, flagged)
		}
	}

	writeHookStatus(t, m, sess.ID, status.Finished)
	testenv.Must(t, m.store.UpdateStatus(sess.ID, status.Finished))
	testenv.Must(t, m.store.Acknowledge(sess.ID))
	step(status.Idle, false)
	testenv.Must(t, m.store.Flag(sess.ID))
	for range 3 {
		step(status.Flagged, true)
	}

	m.poller = New(Dependencies{Store: m.store, TMux: m.tmux, Engine: m.poller.engine, Hooks: m.hooks, Git: m.gitDrv}, OptionsFromConfig(m.cfg))
	step(status.Flagged, true)
	// A poll that read the row before the flag was set leaves it standing.
	current, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	_, _, _, err = m.store.UpdateStatusOnSocket(sess.ID, status.Idle, current.TmuxSocket)
	testenv.Must(t, err)
	step(status.Flagged, true)
	if calls := banners.all(); len(calls) != 0 {
		t.Fatalf("a flag set by hand notified: %v", calls)
	}

	writeHookStatus(t, m, sess.ID, status.Working)
	step(status.Working, false)
	writeHookStatus(t, m, sess.ID, status.Finished)
	step(status.Finished, false)
}

// A first turn can start and end between two polls. Only acked then tells it
// from one the user has seen, and a flag set and taken off again is no look.
func TestFlagTakenOffLeavesTheFirstTurnUnseen(t *testing.T) {
	m := buildModel(t)
	sess := spawnedSession(t, m, "claude-hooked")
	waitForPaneChild(t, m, sess.ID, testfixture.HookedCatProcess())
	testenv.Must(t, m.store.SetSetting(notifyFinishedSetting, "on"))
	banners := &notifyRecorder{}
	m.poller.notifyFn = banners.fn()

	writeHookStatus(t, m, sess.ID, status.Idle)
	testenv.Must(t, m.store.UpdateStatus(sess.ID, status.Idle))
	for _, press := range []func(string) error{m.store.Flag, m.store.Acknowledge} {
		testenv.Must(t, press(sess.ID))
		testenv.Must(t, m.poller.Step().Err)
	}

	writeHookStatus(t, m, sess.ID, status.Finished)
	testenv.Must(t, m.poller.Step().Err)
	if got, err := m.store.Get(sess.ID); err != nil || got.Status != status.Finished {
		t.Fatalf("the first turn reads %q (%v), want finished", got.Status, err)
	}
	waitForCalls(t, banners, 1)
}

// Without hooks the pane decides, and a stored waiting there reads as a turn
// at rest unless the flag is taken off first.
func TestFlaggedSessionStillTakesAMessage(t *testing.T) {
	m := buildModel(t)
	sess := spawnedSession(t, m, "ready-tool")
	settledPane(t, m, sess.ID, "❯")
	// The briefing typed in at launch is a turn of its own; let it end first.
	if !testenv.WaitFor(30*time.Second, func() bool {
		if result := m.poller.Step(); result.Err != nil {
			t.Fatalf("step: %v", result.Err)
		}
		got, err := m.store.Get(sess.ID)
		testenv.Must(t, err)
		if got.Status == status.Finished {
			testenv.Must(t, m.store.Acknowledge(sess.ID))
		}
		return got.Status == status.Idle && got.Acked
	}) {
		t.Fatal("the session never settled at idle")
	}
	// No ack to fall back on, as on an agent that has not run a turn yet.
	testenv.Must(t, m.store.SetAcked(sess.ID, false))
	testenv.Must(t, m.store.Flag(sess.ID))
	for range 2 {
		if result := m.poller.Step(); result.Err != nil {
			t.Fatalf("step: %v", result.Err)
		}
		got, err := m.store.Get(sess.ID)
		testenv.Must(t, err)
		if got.Status != status.Flagged || !got.Flagged {
			t.Fatalf("status = %q flagged = %v, want it held", got.Status, got.Flagged)
		}
	}

	queueMessage(t, m, sess.ID, "rebase on main")
	if result := m.poller.Step(); result.Err != nil {
		t.Fatalf("step: %v", result.Err)
	}
	queued, err := m.store.QueuedCount(sess.ID)
	testenv.Must(t, err)
	got, err := m.store.Get(sess.ID)
	testenv.Must(t, err)
	if queued != 0 || got.Status != status.Working || got.Flagged {
		t.Fatalf("queued = %d status = %q flagged = %v, want it delivered and the flag cleared", queued, got.Status, got.Flagged)
	}
}

// A question asked by a turn no poll saw reads waiting, which the flag shows
// already. Pi and omp echo no prompt, so nothing else tells that turn apart.
func TestFlagGivesWayToAQuestion(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	rule := "──────────────────────────────"
	for tool, composer := range map[string]string{
		"pi":  "\n\n" + rule + "\n\n" + rule + "\n~/dev/project (main)\nanthropic/claude-sonnet-4\n",
		"omp": "\n\n ⬢ model > ~/dev/project ───────\n╰─ \n",
	} {
		t.Run(tool, func(t *testing.T) {
			m := buildModel(t)
			defaultEngine(t, m)
			dir := t.TempDir()
			screen := filepath.Join(dir, "screen")
			show := func(reply string) {
				t.Helper()
				testenv.Must(t, os.WriteFile(screen+".new", []byte(reply+composer), 0o600))
				testenv.Must(t, os.Rename(screen+".new", screen))
			}
			show("All checks passed.")
			draw := writeScript(t, dir, "draw.sh", `stty -echo
while :; do
  if ! cmp -s "$1" "$1.shown"; then cp "$1" "$1.shown"; printf '\033[H\033[2J'; cat "$1"; fi
  sleep 0.05
done`)
			m.cfg.CLIs[tool] = config.CLI{Command: draw + " " + strconv.Quote(screen), DefaultStatus: status.Finished}
			sess := spawnedSession(t, m, tool)
			settledPane(t, m, sess.ID, "All checks passed.")
			banners := &notifyRecorder{}
			m.poller.notifyFn = banners.fn()
			step := func(want string, flagged bool) {
				t.Helper()
				if result := m.poller.Step(); result.Err != nil {
					t.Fatalf("step: %v", result.Err)
				}
				got, err := m.store.Get(sess.ID)
				testenv.Must(t, err)
				if got.Status != want || got.Flagged != flagged {
					t.Fatalf("status = %q flagged = %v, want %q %v", got.Status, got.Flagged, want, flagged)
				}
			}
			testenv.Must(t, m.store.UpdateStatus(sess.ID, status.Finished))
			testenv.Must(t, m.store.Acknowledge(sess.ID))
			step(status.Idle, false)
			testenv.Must(t, m.store.Flag(sess.ID))
			step(status.Flagged, true)
			step(status.Flagged, true)

			show("Which option do you prefer?")
			settledPane(t, m, sess.ID, "Which option do you prefer?")
			// A changed screen can read working for a poll first.
			result := m.poller.Step()
			testenv.Must(t, result.Err)
			got, err := m.store.Get(sess.ID)
			testenv.Must(t, err)
			if shown := result.Snapshot.Sessions[0]; shown.Status != got.Status || shown.Flagged != got.Flagged {
				t.Fatalf("the poll shows %q flagged = %v over a stored %q %v", shown.Status, shown.Flagged, got.Status, got.Flagged)
			}
			step(status.Waiting, false)
			step(status.Waiting, false)
			if calls := waitForCalls(t, banners, 1); len(calls) != 1 {
				t.Fatalf("want one notification for the question, got %v", calls)
			}
		})
	}
}
