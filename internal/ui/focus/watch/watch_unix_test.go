//go:build darwin || linux

package watch

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/tmux"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestFocusWatchCloseCancelsAndReapsAnUngreetedControl(t *testing.T) {
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "control-pid")
	stub := filepath.Join(dir, "tmux")
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" has-session "*) exit 0 ;;
  *" attach-session "*)
    echo $$ > %s
    while :; do sleep 1; done
    ;;
esac
exit 0
`, tmux.ShellQuote(pidPath))
	testenv.Must(t, os.WriteFile(stub, []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX_TMPDIR", dir)
	driver, err := tmux.NewWithSocket("focus-watch-cancel")
	testenv.Must(t, err)
	watch := newTestWatcher(driver, func(any) {})
	watch.SetFocus("fixture")
	if !testenv.WaitFor(2*time.Second, func() bool {
		_, statErr := os.Stat(pidPath)
		return statErr == nil
	}) {
		watch.Close()
		t.Fatal("control attach never started")
	}

	started := time.Now()
	watch.Close()
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("focus watch close took %v", elapsed)
	}
	rawPID, err := os.ReadFile(pidPath)
	testenv.Must(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	testenv.Must(t, err)
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("control process %d still exists after watcher close: %v", pid, err)
	}
}

func TestFocusWatchCloseReapsControlWhileSendCallbackIsBlocked(t *testing.T) {
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "control-pid")
	stub := filepath.Join(dir, "tmux")
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" has-session "*) exit 0 ;;
  *" attach-session "*)
    echo $$ > %s
    printf '%%%%begin 1 1 0\n%%%%end 1 1 0\n'
    block=2
    while IFS= read -r command; do
      printf '%%%%begin 1 %%s 0\n' "$block"
      case "$command" in
        capture-pane*) printf 'fixture frame\n' ;;
        display-message*) printf '0,0,1,000,0,0,0\n' ;;
      esac
      printf '%%%%end 1 %%s 0\n' "$block"
      block=$((block + 1))
    done
    ;;
esac
exit 0
`, tmux.ShellQuote(pidPath))
	testenv.Must(t, os.WriteFile(stub, []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX_TMPDIR", dir)
	driver, err := tmux.NewWithSocket("focus-watch-blocked-send")
	testenv.Must(t, err)
	callbackStarted := make(chan struct{})
	releaseCallback := make(chan struct{})
	var startOnce, releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseCallback) }) }
	watch := newTestWatcher(driver, func(msg any) {
		if _, ok := msg.(Frame); !ok {
			return
		}
		startOnce.Do(func() { close(callbackStarted) })
		<-releaseCallback
	})
	t.Cleanup(func() {
		release()
		watch.Close()
	})
	watch.SetFocus("fixture")
	select {
	case <-callbackStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("watcher never reached the blocked send callback")
	}

	closeCtx, cancelClose := context.WithTimeout(context.Background(), 100*time.Millisecond)
	err = watch.CloseContext(closeCtx)
	cancelClose()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("CloseContext error = %v, want callback deadline", err)
	}
	rawPID, err := os.ReadFile(pidPath)
	testenv.Must(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	testenv.Must(t, err)
	if !testenv.WaitFor(time.Second, func() bool {
		err = syscall.Kill(pid, 0)
		return errors.Is(err, syscall.ESRCH)
	}) {
		t.Fatalf("control process %d survived canceled watcher with blocked callback: %v", pid, err)
	}
	release()
}

// A has-session that fails without saying the session is gone, as one that
// runs out its budget does, does not read as a missing session: the watcher
// still opens the session's client.
func TestFocusWatchOpensAfterAnUnansweredHasSession(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "attached")
	stub := filepath.Join(dir, "tmux")
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" has-session "*) echo "server busy" >&2; exit 2 ;;
  *" attach-session "*) : > %s; exit 1 ;;
esac
exit 1
`, tmux.ShellQuote(marker))
	if err := os.WriteFile(stub, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX_TMPDIR", dir)
	driver, err := tmux.NewWithSocket("focus-watch-unanswered")
	if err != nil {
		t.Fatal(err)
	}
	watch := newTestWatcher(driver, func(any) {})
	t.Cleanup(watch.Close)
	watch.SetFocus("fixture")
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if _, err := os.Stat(marker); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the watcher never opened a client after has-session failed")
		}
	}
}

// A polled look is cut short by its watcher's context, so a capture in
// flight cannot outlive the close that cancelled it.
func TestFocusWatchLookStopsWithItsContext(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "tmux")
	script := `#!/bin/sh
case " $* " in
  *" capture-pane "*) exec sleep 30 ;;
esac
exit 0
`
	testenv.Must(t, os.WriteFile(stub, []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TMUX_TMPDIR", dir)
	driver, err := tmux.NewWithSocket("focus-watch-look-cancel")
	testenv.Must(t, err)
	watch := newTestWatcher(driver, func(any) {})
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	defer cancel()

	started := time.Now()
	if _, ok := watch.look(ctx, "fixture", make(chan struct{}), "", true); ok {
		t.Fatal("look reported a frame from a capture that never finished")
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("look outlived its cancelled context by %v", elapsed)
	}
}

// A watcher is closed on two goroutines: the one its cancel starts and the
// one that watched. The client waiting to do the next read is let go with a
// line over the control client. When one of the two closed that client under
// the other, the line was lost and a forked tmux had to let the reader go a
// moment later, on every change of selection, with the watcher held until it
// had.
func TestFocusWatchStoppedLetsItsReaderGoOverTheControlClient(t *testing.T) {
	driver := requireDriver(t)
	id := "rg" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, os.TempDir(), "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	realTmux, err := exec.LookPath(tmux.Binary)
	testenv.Must(t, err)
	dir := t.TempDir()
	log := filepath.Join(dir, "invocations")
	script := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> " + tmux.ShellQuote(log) + "\nexec " + tmux.ShellQuote(realTmux) + " \"$@\"\n"
	testenv.Must(t, os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o700))
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	logged, err := tmux.NewWithSocket(testSocket)
	if err != nil {
		t.Fatalf("NewWithSocket: %v", err)
	}
	// readers counts the clients started to read: one per line that captures.
	readers := func() int {
		invocations, _ := os.ReadFile(log)
		return strings.Count(string(invocations), " capture-pane ")
	}

	for round := 1; round <= 8; round++ {
		frames := make(chan struct{}, 256)
		watch := newTestWatcher(logged, func(msg any) {
			if _, ok := msg.(Frame); ok {
				select {
				case frames <- struct{}{}:
				default:
				}
			}
		})
		watch.keepsPrints = func(context.Context, *tmux.Control) bool { return true }
		started := readers()
		watch.SetFocus(id)
		select {
		case <-frames:
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: no frame", round)
		}
		// The first read started one client, and the one for the next read
		// follows it: that is the client the close has to let go.
		if !testenv.WaitFor(5*time.Second, func() bool { return readers() >= started+2 }) {
			t.Fatalf("round %d: no client was started for the next read", round)
		}
		watch.Close()
	}

	invocations, err := os.ReadFile(log)
	testenv.Must(t, err)
	for _, invocation := range strings.Split(string(invocations), "\n") {
		if strings.Contains(invocation, " wait-for -S ") && !strings.Contains(invocation, " capture-pane ") {
			t.Fatalf("a forked tmux let a reader go, which its control client does with one line: %q", invocation)
		}
	}
}
