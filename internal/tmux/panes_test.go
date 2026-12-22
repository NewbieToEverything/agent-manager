package tmux

import (
	"github.com/YoanWai/agent-manager/internal/testenv"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParsePanesKeepsPathSpacesButNotLineEndings(t *testing.T) {
	for _, eol := range []string{"\n", "\r\n"} {
		out := "am_live 0 123 80 24 1 0 /dev/tty /work dir " + eol +
			"am_empty 0 124 80 24 1 0 /dev/tty " + eol
		panes := parsePanes(out)
		for id, want := range map[string]string{"live": "/work dir ", "empty": ""} {
			if pane, ok := panes[id]; !ok || pane.Path != want {
				t.Errorf("ending %q, pane %q: present=%v path=%q, want %q", eol, id, ok, pane.Path, want)
			}
		}
	}
}

// An agent that changes directory mid-session, as Claude Code's /cd and
// EnterWorktree do, is a child of the launch script, and tmux reports the
// directory of the pane's foreground process group.
func TestPanesFollowsTheAgentIntoANewDirectory(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := requireTmux(t)
	id := "cwd" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	moved := filepath.Join(t.TempDir(), "moved dir")
	testenv.Must(t, os.Mkdir(moved, 0o755))
	moved, err := filepath.EvalSymlinks(moved)
	testenv.Must(t, err)
	if err := driver.Create(id, "/tmp", "sh -c "+ShellQuote("cd "+ShellQuote(moved)+" && exec sleep 30"), nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	var got, tty string
	if !testenv.WaitFor(3*time.Second, func() bool {
		panes, err := driver.Panes()
		if err != nil {
			t.Fatalf("Panes: %v", err)
		}
		got, tty = panes[id].Path, panes[id].TTY
		return got == moved
	}) {
		t.Fatalf("Panes path = %q, want %q", got, moved)
	}
	// the tty rides just ahead of the path, which holds a space
	if !strings.HasPrefix(tty, "/dev/") {
		t.Fatalf("Panes tty = %q, want a /dev/ device", tty)
	}
}

// An agent is free to split its own window and leave the new pane focused,
// which Claude Code's agent teams do when they run a teammate beside their
// leader. Everything the manager reads and types has to stay on the agent's
// own pane through that.
func TestManagerStaysOnTheAgentPaneAfterASplit(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := requireTmux(t)
	id := "split" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, paneDir(), "cat", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	agentPID, err := driver.PanePID(id)
	if err != nil {
		t.Fatalf("PanePID: %v", err)
	}

	// No -d: the split leaves the teammate pane active, which is what a
	// session-wide target would follow. Its own directory is what tells the
	// two panes apart in what the manager reads back.
	teammateDir := t.TempDir()
	if out, err := tmuxCmd("split-window", "-t", "am_"+id, "-c", teammateDir, "--",
		"sh", "-c", "printf teammate-pane; sleep 30").CombinedOutput(); err != nil {
		t.Fatalf("split-window: %v: %s", err, out)
	}

	if pid, err := driver.PanePID(id); err != nil || pid != agentPID {
		t.Fatalf("PanePID after split = %d, %v, want the agent pane %d", pid, err, agentPID)
	}
	panes, err := driver.Panes()
	if err != nil {
		t.Fatalf("Panes: %v", err)
	}
	if panes[id].PID != agentPID {
		t.Fatalf("Panes reports pid %d, want the agent pane %d", panes[id].PID, agentPID)
	}
	if path, err := driver.PaneCurrentPath(id); err != nil || path == teammateDir {
		t.Fatalf("PaneCurrentPath = %q, %v, want the agent pane's own directory", path, err)
	}
	if err := driver.SendText(id, "hello world"); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	var pane string
	if !testenv.WaitFor(2*time.Second, func() bool {
		pane, err = driver.CapturePane(id)
		if err != nil {
			t.Fatalf("CapturePane: %v", err)
		}
		return strings.Contains(pane, "hello world")
	}) {
		t.Fatalf("message should reach the agent pane, pane: %q", pane)
	}
	if strings.Contains(pane, "teammate-pane") {
		t.Fatalf("capture should read the agent pane, not the teammate: %q", pane)
	}
}

// History captures feed quote recovery, so they must read the agent's own
// pane: a bare session target resolves to whichever pane is active, and an
// agent that split its window would have its quotes read off the teammate.
func TestCapturePaneHistoryTargetsTheAgentPane(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	dir := t.TempDir()
	callLog := dir + "/calls"
	stub := dir + "/tmux"
	script := "#!/bin/sh\necho \"$@\" >> " + callLog + "\necho pane\n"
	if err := os.WriteFile(stub, []byte(script), 0o700); err != nil {
		t.Fatalf("stub: %v", err)
	}
	driver := &Driver{bin: stub, socket: testSocket}
	if _, err := driver.CapturePaneHistory("x1", 300); err != nil {
		t.Fatalf("CapturePaneHistory: %v", err)
	}
	logged, err := os.ReadFile(callLog)
	if err != nil {
		t.Fatalf("read call log: %v", err)
	}
	if !strings.Contains(string(logged), "-S -300 -t "+PaneTarget("x1")) {
		t.Fatalf("history capture went to the wrong target, calls:\n%s", logged)
	}
}

// A caret read apart from its capture can belong to the next frame. A pane
// that redraws between two frames as fast as it can still reports each
// capture with the caret of that capture.
func TestCaretFrameReadsTheCaretOfItsOwnCapture(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := requireTmux(t)
	id := "caret" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	redraw := `while :; do printf '\033[2J\033[1;1Hfirst frame'; printf '\033[2J\033[6;1Hsecond'; done`
	if err := driver.Create(id, "/tmp", "sh -c "+ShellQuote(redraw), nil, 40, 10); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	seen := map[string]bool{}
	for read := 0; read < 300 || len(seen) < 2; read++ {
		if read > 3000 {
			t.Fatalf("the pane never showed both frames: %v", seen)
		}
		pane, x, y, err := driver.CaretFrame(id)
		if err != nil {
			t.Fatalf("CaretFrame: %v", err)
		}
		rows := strings.Split(pane, "\n")
		switch {
		case strings.HasPrefix(rows[0], "first frame"):
			seen["first"] = true
			if x != 11 || y != 0 {
				t.Fatalf("the first frame came with the caret at %d,%d", x, y)
			}
		case len(rows) > 5 && strings.HasPrefix(rows[5], "second"):
			seen["second"] = true
			if x != 6 || y != 5 {
				t.Fatalf("the second frame came with the caret at %d,%d", x, y)
			}
		}
	}
}

func TestParseCursorRefusesAReplyWithoutTwoNumbers(t *testing.T) {
	if x, y, err := parseCursor("s1", "12,3\n"); err != nil || x != 12 || y != 3 {
		t.Fatalf("parseCursor(12,3) = %d,%d,%v", x, y, err)
	}
	for reply, want := range map[string]string{
		"":     "no cursor",
		"12":   "no cursor",
		"a,3":  "cursor column",
		"12,b": "cursor row",
	} {
		x, y, err := parseCursor("s1", reply)
		if err == nil || !strings.Contains(err.Error(), want) || x != 0 || y != 0 {
			t.Errorf("parseCursor(%q) = %d,%d,%v, want an error naming %q", reply, x, y, err, want)
		}
	}
}
