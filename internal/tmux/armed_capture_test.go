package tmux

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// armedPane is a live session with a control client on it and a reader.
func armedPane(t *testing.T) (*Driver, string, *armedReader) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the manager does not use psmux control mode")
	}
	driver := requireTmux(t)
	id := "arm" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, paneDir(), "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	control, err := driver.OpenControl(id)
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	t.Cleanup(func() { control.Close() })
	reader := &armedReader{ArmedCapture: driver.ArmCapture(id), control: control}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		reader.Close(ctx)
	})
	return driver, id, reader
}

// armedReader is a reader with the control client that releases it, as the
// watcher holds the two.
type armedReader struct {
	*ArmedCapture
	control *Control
}

func (r *armedReader) Read(ctx context.Context) (string, error) {
	return r.ArmedCapture.Read(ctx, r.control)
}

func (r *armedReader) Close(ctx context.Context) { r.ArmedCapture.Close(ctx, r.control) }

func readArmed(t *testing.T, reader *armedReader) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pane, err := reader.Read(ctx)
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return pane
}

// waiting is the reader's client for the next read, once it has one.
func waiting(t *testing.T, reader *armedReader) *armedClient {
	t.Helper()
	var client *armedClient
	if !testenv.WaitFor(5*time.Second, func() bool {
		reader.mu.Lock()
		client = reader.next
		reader.mu.Unlock()
		return client != nil
	}) {
		t.Fatal("no client was started for the next read")
	}
	return client
}

func ended(client *armedClient, within time.Duration) bool {
	select {
	case <-client.done:
		return true
	case <-time.After(within):
		return false
	}
}

// A read is the pane as it is when the read is asked for, in the bytes a
// plain forked capture gives: the first read, which starts its own client,
// and the ones after it, whose client was started before the pane changed.
func TestArmedCaptureReadsThePaneAsItIsNow(t *testing.T) {
	driver, id, reader := armedPane(t)
	for step := range 4 {
		if step > 0 {
			// The client for this read is waiting before the pane changes.
			waiting(t, reader)
		}
		line := fmt.Sprintf(`printf '\033[3%dmstep %d\033[0m 界 \033[1;44m bold on blue \033[0m\n\n'`, step+1, step)
		if _, err := driver.run("send-keys", "-t", PaneTarget(id), line, "Enter"); err != nil {
			t.Fatalf("send-keys: %v", err)
		}
		// Once in the command as typed, once as printed; then a prompt, and
		// after that the screen stops changing and both readers see the same.
		mark := fmt.Sprintf("step %d", step)
		deadline := time.Now().Add(5 * time.Second)
		plain, previous := "", "-"
		for plain != previous || strings.Count(plain, mark) < 2 {
			if time.Now().After(deadline) {
				t.Fatalf("step %d never settled on screen: %q", step, plain)
			}
			time.Sleep(30 * time.Millisecond)
			previous = plain
			var err error
			if plain, err = driver.CapturePane(id); err != nil {
				t.Fatalf("CapturePane: %v", err)
			}
		}
		armed := readArmed(t, reader)
		if armed != plain {
			t.Fatalf("step %d: the armed read differs from a plain capture:\n armed %q\n plain %q", step, armed, plain)
		}
		if !strings.Contains(armed, fmt.Sprintf("step %d", step)) {
			t.Fatalf("step %d: the read is of an earlier screen: %q", step, armed)
		}
	}
}

// Nothing is left waiting on the server: closing the reader lets its client
// go, and a read whose caller gives up does not strand the one it took.
func TestArmedCaptureLeavesNoClientWaiting(t *testing.T) {
	_, _, reader := armedPane(t)
	readArmed(t, reader)
	client := waiting(t, reader)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	reader.Close(ctx)
	cancel()
	if !ended(client, 5*time.Second) {
		t.Fatal("the waiting client outlived its reader")
	}
	if _, err := reader.Read(context.Background()); err == nil {
		t.Fatal("a closed reader read")
	}

	_, _, reader = armedPane(t)
	readArmed(t, reader)
	client = waiting(t, reader)
	gone, giveUp := context.WithCancel(context.Background())
	giveUp()
	if _, err := reader.Read(gone); err == nil {
		t.Fatal("a read whose caller had given up answered")
	}
	if !ended(client, 10*time.Second) {
		t.Fatal("the client of an abandoned read is still waiting")
	}
}

// A client that is ended while it waits, as the kernel ends one whose
// starting thread retired, costs that read a plain capture and nothing else.
func TestArmedCaptureReadsAfterItsClientWasEnded(t *testing.T) {
	driver, id, reader := armedPane(t)
	readArmed(t, reader)
	client := waiting(t, reader)
	client.end()
	if !ended(client, 5*time.Second) {
		t.Fatal("the client did not end")
	}
	plain, err := driver.CapturePane(id)
	if err != nil {
		t.Fatalf("CapturePane: %v", err)
	}
	if armed := readArmed(t, reader); armed != plain {
		t.Fatalf("read after its client ended = %q, want %q", armed, plain)
	}
	if armed := readArmed(t, reader); armed != plain {
		t.Fatalf("the read after that = %q, want %q", armed, plain)
	}
}

// A watcher is stopped from another goroutine than the one reading.
func TestArmedCaptureReadAndCloseDoNotRace(t *testing.T) {
	for range 8 {
		_, _, reader := armedPane(t)
		readArmed(t, reader)
		read := make(chan struct{})
		go func() {
			defer close(read)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			for range 3 {
				if _, err := reader.Read(ctx); err != nil {
					return
				}
			}
		}()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		reader.Close(ctx)
		cancel()
		<-read
		reader.mu.Lock()
		left := reader.next
		reader.mu.Unlock()
		if left != nil {
			t.Fatal("a client was started for a closed reader")
		}
	}
}

// A watcher starts its first client before its control client exists, once
// its driver knows the server needs one, and a watcher whose control client
// never opens has to let that client go without one.
func TestArmedCaptureStartsAndClosesWithoutAControlClient(t *testing.T) {
	driver, id, _ := armedPane(t)
	if driver.PrintedCaptureKnownToLeak() != (driver.printedCapture.Load() == printedCaptureKept) {
		t.Fatal("PrintedCaptureKnownToLeak disagrees with what the driver holds")
	}
	driver.printedCapture.Store(printedCaptureUnknown)
	if driver.PrintedCaptureKnownToLeak() {
		t.Fatal("a driver that has not asked claims to know")
	}
	t.Cleanup(func() { driver.printedCapture.Store(printedCaptureUnknown) })

	early := &armedReader{ArmedCapture: driver.ArmCapture(id)}
	early.Arm()
	client := waiting(t, early)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	closing := time.Now()
	early.ArmedCapture.Close(ctx, nil)
	cancel()
	if !ended(client, 10*time.Second) {
		t.Fatal("a client started ahead of a control client that never opened is still waiting")
	}
	// The grace is for a client whose signal may have got through. Nothing
	// signaled this one, and a watcher whose open was canceled waits here.
	if took := time.Since(closing); took >= armedGrace {
		t.Fatalf("closing a reader nothing had signaled took %v, the grace of one that was", took)
	}

	// Closed before the start has run, nothing is started at all.
	never := driver.ArmCapture(id)
	never.Close(context.Background(), nil)
	never.Arm()
	time.Sleep(50 * time.Millisecond)
	never.mu.Lock()
	left := never.next
	never.mu.Unlock()
	if left != nil {
		t.Fatal("a closed reader started a client")
	}
}

// A command canceled in flight ends the control client it was on, which is
// how a watcher stopped during a read comes to close its reader. Nothing can
// be signaled over that client, so nothing was: the reader's client is let
// go at once, not after the grace of one whose signal may have got through.
func TestArmedCaptureClosedAfterItsControlClientWentIsNotKeptWaiting(t *testing.T) {
	_, _, reader := armedPane(t)
	readArmed(t, reader)
	client := waiting(t, reader)
	reader.control.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	closing := time.Now()
	reader.Close(ctx)
	if !ended(client, 10*time.Second) {
		t.Fatal("the waiting client outlived its reader")
	}
	if took := time.Since(closing); took >= armedGrace {
		t.Fatalf("closing a reader whose control client had gone took %v, the grace of one that was signaled", took)
	}
}

// A waiting client can be ended from outside before anything lets it go.
// A signal sent after that would stay on the server, with no client left to
// take it, until the server exits.
func TestArmedCaptureClosedAfterItsClientEndedSignalsNothing(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver, calls, _ := stubTmux(t)
	reader := &armedReader{ArmedCapture: driver.ArmCapture("first")}
	reader.Arm()
	if !ended(waiting(t, reader), 5*time.Second) {
		t.Fatal("the stub client did not end")
	}
	reader.ArmedCapture.Close(context.Background(), nil)
	if got, want := readCalls(t, calls), []string{"wait-for"}; !slices.Equal(got, want) {
		t.Fatalf("tmux calls = %q, want %q: the client's own start and no signal after it", got, want)
	}
}
