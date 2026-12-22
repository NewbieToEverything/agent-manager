package tmux

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// openThenCancel starts an open against the stub, waits for its client to
// be running, and cancels it there: a client that is still attaching. It
// returns how long after the cancel the open came back.
func openThenCancel(t *testing.T, driver *Driver, calls, id string) time.Duration {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opened := make(chan error, 1)
	go func() {
		_, err := driver.OpenControlContext(ctx, id)
		opened <- err
	}()
	waitForCall(t, calls, "attach")
	canceled := time.Now()
	cancel()
	select {
	case err := <-opened:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("OpenControlContext error = %v, want context.Canceled", err)
		}
	case <-time.After(attachGrace + 2*time.Second):
		t.Fatal("a canceled open did not return")
	}
	return time.Since(canceled)
}

// tmux before 3.7 dies, with every session on it, when a control client is
// lost between its identify messages, so a canceled open may not kill a
// client that is still attaching. It asks: a tmux client told to terminate
// finishes those messages and exits. The stub logs that it was asked, which
// a killed one cannot.
//
// An open that is back inside attachGrace is back because its client left,
// since the timer cannot end the wait sooner. A slower one shows nothing: a
// stalled machine also produces one, and kills the client before it can log.
// So a few opens get the chance to show it.
func TestOpenControlCanceledAsksItsClientToLeave(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	var got []string
	var waited time.Duration
	for range 5 {
		driver, calls, _ := stubTmux(t)
		waited = openThenCancel(t, driver, calls, "leaving")
		got = readCalls(t, calls)
		if slices.Equal(got, []string{"attach", "asked"}) && waited < attachGrace {
			return
		}
	}
	t.Fatalf("no canceled open in five came back when its asked client left: the last made tmux calls %q and took %v, want %q inside %v",
		got, waited, []string{"attach", "asked"}, attachGrace)
}

// A client that does not leave is one whose server has hung. It is killed
// after attachGrace, so a watcher being closed is not held by that server.
func TestOpenControlCanceledKillsAClientThatWillNotLeave(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver, calls, _ := stubTmux(t)
	if waited := openThenCancel(t, driver, calls, "staying"); waited < attachGrace {
		t.Fatalf("a canceled open gave its client %v to leave, want %v", waited, attachGrace)
	}
	if got, want := readCalls(t, calls), []string{"attach"}; !slices.Equal(got, want) {
		t.Fatalf("tmux calls = %q, want %q", got, want)
	}
}
