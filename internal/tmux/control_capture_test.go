package tmux

import (
	"context"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCapturePrintLeaksFrom32UntilTheFixIn36(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("these are tmux versions; psmux is covered by TestCapturePrintNeverLeaksOnPsmux")
	}
	for version, leaks := range map[string]bool{
		"3.1c": false, "3.2": true, "3.2a": true, "3.3a": true, "3.4": true, "3.5": true, "3.5a\n": true,
		"3.6": false, "3.6a": false, "next-3.6": false, "3.7b": false, "4.0": false, "2.9a": false,
		"": false, "openbsd-7.7": false, "master": false,
	} {
		if got := capturePrintLeaks(version); got != leaks {
			t.Errorf("capturePrintLeaks(%q) = %t, want %t", version, got, leaks)
		}
	}
}

// askPrintedCapture puts the question to a fake server from another
// goroutine, as a reply has to be scripted while the call waits.
func askPrintedCapture(control *Control) <-chan bool {
	answer := make(chan bool, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		answer <- control.PrintedCaptureLeaks(ctx)
	}()
	return answer
}

// The watcher asks before every capture, and every selection opens a client
// of its own, so the server is asked once for all of them.
func TestPrintedCaptureLeaksAsksAServerOnce(t *testing.T) {
	for _, version := range []string{"3.5a", "3.6a"} {
		leaks := capturePrintLeaks(version)
		var known atomic.Int32
		first := newFakeServer()
		first.control.printedCapture = &known
		first.send("%begin 1 0 0", "%end 1 0 0")
		answer := askPrintedCapture(first.control)
		waitWritten(t, first, "display-message -p \"#{version}\"\n")
		first.send("%begin 2 1 0", version, "%end 2 1 0")
		if got := <-answer; got != leaks {
			t.Fatalf("tmux %s: PrintedCaptureLeaks = %t, want %t", version, got, leaks)
		}

		second := newFakeServer()
		second.control.printedCapture = &known
		second.send("%begin 1 0 0", "%end 1 0 0")
		for _, control := range []*Control{first.control, second.control} {
			if got := control.PrintedCaptureLeaks(context.Background()); got != leaks {
				t.Fatalf("tmux %s: a later PrintedCaptureLeaks = %t, want %t", version, got, leaks)
			}
		}
		if asked := strings.Count(first.writes.String(), "#{version}"); asked != 1 || second.writes.String() != "" {
			t.Fatalf("tmux %s: the first client asked %d times and the second wrote %q; want one question in all",
				version, asked, second.writes.String())
		}
	}
}

// A server that will not say is read the way every server was read before,
// and is asked again by the next capture.
func TestPrintedCaptureLeaksTakesNoAnswerForNo(t *testing.T) {
	server := newFakeServer()
	server.send("%begin 1 0 0", "%end 1 0 0")
	answer := askPrintedCapture(server.control)
	waitWritten(t, server, "#{version}")
	server.send("%begin 2 1 0", "unknown format", "%error 2 1 0")
	if <-answer {
		t.Fatal("an error was read as a server that keeps its captures")
	}
	answer = askPrintedCapture(server.control)
	waitWritten(t, server, "#{version}\"\ndisplay-message -p \"#{version}\"\n")
	server.send("%begin 3 2 0", "a development build", "%end 3 2 0")
	if <-answer {
		t.Fatal("a version that does not parse was read as a server that keeps its captures")
	}
}

// The question has to mean on a real server what the table above assumes.
func TestPrintedCaptureLeaksReadsThisServersVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the manager does not use psmux control mode")
	}
	driver := requireTmux(t)
	id := "ver" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, paneDir(), "", nil, 80, 24); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	control, err := driver.OpenControl(id)
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	t.Cleanup(func() { control.Close() })
	version, err := control.Command(`display-message -p "#{version}"`)
	if err != nil {
		t.Fatalf("version: %v", err)
	}
	if _, _, ok := parseVersion(version); !ok {
		t.Fatalf("#{version} = %q, which does not parse", version)
	}
	driver.printedCapture.Store(printedCaptureUnknown)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if got, want := control.PrintedCaptureLeaks(ctx), capturePrintLeaks(version); got != want {
		t.Fatalf("PrintedCaptureLeaks on tmux %s = %t, want %t", strings.TrimSpace(version), got, want)
	}
}
