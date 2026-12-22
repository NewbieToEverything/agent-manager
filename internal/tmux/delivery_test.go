//go:build darwin || linux

package tmux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestSendTextContextClassifiesLoadFailureAsRefused(t *testing.T) {
	dir := t.TempDir()
	logPath := filepath.Join(dir, "calls")
	stub := filepath.Join(dir, "tmux")
	script := fmt.Sprintf(`#!/bin/sh
echo "$@" >> %s
case " $* " in
  *" load-buffer "*) exit 41 ;;
esac
exit 0
`, ShellQuote(logPath))
	testenv.Must(t, os.WriteFile(stub, []byte(script), 0o700))
	driver := &Driver{bin: stub, socket: testSocket}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	result, err := driver.SendTextContext(ctx, "x1", "hello")
	if err == nil {
		t.Fatal("load-buffer failure was reported as success")
	}
	if result.Phase != SendPhaseLoadStarted || result.PasteMayHaveStarted() {
		t.Fatalf("load failure result = %+v", result)
	}
	logged, readErr := os.ReadFile(logPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(logged), "paste-buffer") {
		t.Fatalf("paste ran after refused load:\n%s", logged)
	}
}

func TestSendTextContextKillsAndReapsTransportBeforeReturning(t *testing.T) {
	t.Run("child-ready", func(t *testing.T) { testCanceledPasteTransport(t, false) })
	t.Run("fork-window", func(t *testing.T) { testCanceledPasteTransport(t, true) })
}

func testCanceledPasteTransport(t *testing.T, cancelBeforeForkAck bool) {
	dir := t.TempDir()
	started := filepath.Join(dir, "started")
	handedOff := filepath.Join(dir, "handed-off")
	parentPID := filepath.Join(dir, "parent-pid")
	gatePath := filepath.Join(dir, "gate")
	livenessPath := filepath.Join(dir, "liveness")
	for _, path := range []string{gatePath, livenessPath} {
		testenv.Must(t, syscall.Mkfifo(path, 0o600))
	}
	gate, err := os.OpenFile(gatePath, os.O_RDWR, 0)
	testenv.Must(t, err)
	defer gate.Close()
	// The driver owns command creation, so open the fixture writer in the
	// transport itself. Only its descendants can inherit that writer.
	liveness, err := syscall.Open(livenessPath, syscall.O_RDONLY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	testenv.Must(t, err)
	defer syscall.Close(liveness)
	child := "read -r release <&3"
	beforeFork := ": > " + ShellQuote(started)
	afterFork := ""
	if !cancelBeforeForkAck {
		child = beforeFork + "\n" + child
		beforeFork = ""
		// Prove the child holds the writer after exec by dropping the parent's copy.
		afterFork = "exec 4>&-\n: > " + ShellQuote(handedOff)
	}

	stub := filepath.Join(dir, "tmux")
	script := fmt.Sprintf(`#!/bin/sh
case " $* " in
  *" paste-buffer "*)
    echo $$ > %s
    exec 3< %s 4> %s
    %s
    sh -c %s </dev/null >/dev/null 2>&1 &
    %s
    wait
    ;;
esac
exit 0
`, ShellQuote(parentPID), ShellQuote(gatePath), ShellQuote(livenessPath),
		beforeFork, ShellQuote(child), afterFork)
	testenv.Must(t, os.WriteFile(stub, []byte(script), 0o700))
	driver := &Driver{bin: stub, socket: testSocket}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type response struct {
		result SendResult
		err    error
	}
	done := make(chan response, 1)
	go func() {
		result, err := driver.SendTextContext(ctx, "x1", "hello")
		done <- response{result: result, err: err}
	}()

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			if cancelBeforeForkAck {
				break
			}
			if _, err := os.Stat(handedOff); err == nil {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("transport never reached paste-buffer")
		}
		time.Sleep(time.Millisecond)
	}
	var buf [1]byte
	if !cancelBeforeForkAck {
		if _, err := syscall.Read(liveness, buf[:]); !errors.Is(err, syscall.EAGAIN) {
			t.Fatalf("transport did not hold the liveness writer before cancel: %v", err)
		}
	}
	cancel()
	var got response
	select {
	case got = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("canceled transport did not return")
	}
	if !errors.Is(got.err, context.Canceled) {
		t.Fatalf("transport error = %v, want context.Canceled", got.err)
	}
	if got.result.Phase != SendPhasePasteStarted || !got.result.PasteMayHaveStarted() {
		t.Fatalf("canceled paste result = %+v", got.result)
	}

	if n, err := syscall.Read(liveness, buf[:]); n != 0 || err != nil {
		t.Fatalf("transport can resume after guard-safe return: liveness read = %d, %v", n, err)
	}
	rawPID, err := os.ReadFile(parentPID)
	testenv.Must(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	testenv.Must(t, err)
	if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatalf("transport process %d still exists after return: %v", pid, err)
	}
}

func TestOpenControlContextKillsAndReapsAnUngreetedClient(t *testing.T) {
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "control-pid")
	stub := filepath.Join(dir, "tmux")
	script := fmt.Sprintf(`#!/bin/sh
echo $$ > %s
while :; do sleep 1; done
`, ShellQuote(pidPath))
	testenv.Must(t, os.WriteFile(stub, []byte(script), 0o700))
	driver := &Driver{bin: stub, socket: "am-control-open-timeout"}
	ctx, cancel := context.WithCancel(context.Background())
	type response struct {
		control *Control
		err     error
	}
	done := make(chan response, 1)
	go func() {
		control, err := driver.OpenControlContext(ctx, "x1")
		done <- response{control: control, err: err}
	}()
	if !testenv.WaitFor(2*time.Second, func() bool {
		_, statErr := os.Stat(pidPath)
		return statErr == nil
	}) {
		cancel()
		t.Fatal("control process never started")
	}
	cancel()
	var opened response
	select {
	case opened = <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("canceled control open did not return")
	}
	control, err := opened.control, opened.err
	if control != nil {
		t.Fatal("ungreeted client returned a live control")
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("OpenControlContext error = %v, want context canceled", err)
	}
	rawPID, readErr := os.ReadFile(pidPath)
	if readErr != nil {
		t.Fatal(readErr)
	}
	pid, parseErr := strconv.Atoi(strings.TrimSpace(string(rawPID)))
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	if killErr := syscall.Kill(pid, 0); !errors.Is(killErr, syscall.ESRCH) {
		t.Fatalf("control process %d still exists after open returned: %v", pid, killErr)
	}
}

func TestSessionExistsContextSeparatesAbsenceFromTransportFailure(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing-tmux")
	testenv.Must(t, os.WriteFile(missing, []byte("#!/bin/sh\necho \"can't find session: am_x1\" >&2\nexit 1\n"), 0o700))
	exists, err := (&Driver{bin: missing, socket: testSocket}).SessionExistsContext(context.Background(), "x1")
	if err != nil || exists {
		t.Fatalf("missing session = exists %v, err %v", exists, err)
	}

	blocked := filepath.Join(dir, "blocked-tmux")
	testenv.Must(t, os.WriteFile(blocked, []byte("#!/bin/sh\nwhile :; do sleep 1; done\n"), 0o700))
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	exists, err = (&Driver{bin: blocked, socket: testSocket}).SessionExistsContext(ctx, "x1")
	if exists || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked transport = exists %v, err %v", exists, err)
	}
}
