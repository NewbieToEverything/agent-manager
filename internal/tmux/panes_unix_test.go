//go:build darwin || linux

package tmux

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// Every pane is read by one tmux process, each capture is the one a single
// capture returns, and a session that has gone costs the others nothing.
func TestCapturePanesReadsEveryPaneInOneInvocation(t *testing.T) {
	requireTmux(t)
	real, err := exec.LookPath(Binary)
	testenv.Must(t, err)
	calls := filepath.Join(t.TempDir(), "calls")
	counting := filepath.Join(t.TempDir(), "counting-tmux")
	script := "#!/bin/sh\necho call >> " + ShellQuote(calls) + "\nexec " + ShellQuote(real) + " \"$@\"\n"
	testenv.Must(t, os.WriteFile(counting, []byte(script), 0o700))
	driver := &Driver{bin: counting, socket: testSocket}

	stamp := strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	ids := []string{"capa" + stamp, "capb" + stamp, "capc" + stamp}
	want := map[string]string{}
	for _, id := range ids {
		if err := driver.Create(id, "/tmp", "sh -c "+ShellQuote("printf 'pane of "+id+"\\n'; exec sleep 30"), nil, 0, 0); err != nil {
			t.Fatalf("Create: %v", err)
		}
		t.Cleanup(func() { driver.Kill(id) })
		if !testenv.WaitFor(5*time.Second, func() bool {
			if want[id], err = driver.CapturePane(id); err != nil {
				t.Fatalf("CapturePane: %v", err)
			}
			return strings.Contains(want[id], "pane of "+id)
		}) {
			t.Fatalf("pane %s never drew its line:\n%s", id, want[id])
		}
	}

	testenv.Must(t, os.Remove(calls))
	got := driver.CapturePanes(ids)
	logged, err := os.ReadFile(calls)
	testenv.Must(t, err)
	if spawned := strings.Count(string(logged), "call"); spawned != 1 {
		t.Fatalf("CapturePanes spawned tmux %d times for %d panes, want 1", spawned, len(ids))
	}
	for _, id := range ids {
		if got[id] != want[id] {
			t.Fatalf("CapturePanes[%s] = %q, want what CapturePane returns, %q", id, got[id], want[id])
		}
	}

	deep := driver.CapturePanesHistoryContext(context.Background(), ids, 300)
	for _, id := range ids {
		single, err := driver.CapturePaneHistory(id, 300)
		if err != nil {
			t.Fatalf("CapturePaneHistory: %v", err)
		}
		if deep[id] != single {
			t.Fatalf("CapturePanesHistoryContext[%s] = %q, want what CapturePaneHistory returns, %q", id, deep[id], single)
		}
	}

	gone := "capgone" + stamp
	got = driver.CapturePanes([]string{ids[0], gone, ids[2]})
	if _, read := got[gone]; read {
		t.Fatalf("CapturePanes answered for a session that does not exist: %q", got[gone])
	}
	for _, id := range []string{ids[0], ids[2]} {
		if got[id] != want[id] {
			t.Fatalf("beside a closed pane, CapturePanes[%s] = %q, want %q", id, got[id], want[id])
		}
	}
}

func TestPaneDirectoryKeepsNonASCIIWithoutALocale(t *testing.T) {
	driver := requireTmux(t)
	for _, name := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		t.Setenv(name, "")
	}
	dir := filepath.Join(t.TempDir(), "Über·dir")
	testenv.Must(t, os.Mkdir(dir, 0o755))
	dir, err := filepath.EvalSymlinks(dir)
	testenv.Must(t, err)
	id := "utf" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	testenv.Must(t, driver.Create(id, dir, "exec sleep 30", nil, 0, 0))
	t.Cleanup(func() { driver.Kill(id) })

	panes, err := driver.Panes()
	if err != nil {
		t.Fatalf("Panes: %v", err)
	}
	if got := panes[id].Path; got != dir {
		t.Errorf("Panes path = %q, want %q", got, dir)
	}
	if got, err := driver.PaneCurrentPath(id); err != nil || got != dir {
		t.Errorf("PaneCurrentPath = %q, %v, want %q", got, err, dir)
	}
}

// A history capture its caller gave up on returns at once, instead of
// holding a quote pass or a reply copy until the tmux child gives up.
func TestCapturePaneHistoryContextStopsWithItsContext(t *testing.T) {
	blocked := filepath.Join(t.TempDir(), "blocked-tmux")
	testenv.Must(t, os.WriteFile(blocked, []byte("#!/bin/sh\nwhile :; do sleep 1; done\n"), 0o700))
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(50*time.Millisecond, cancel)
	defer cancel()

	started := time.Now()
	_, err := (&Driver{bin: blocked, socket: testSocket}).CapturePaneHistoryContext(ctx, "x1", 300)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("CapturePaneHistoryContext error = %v, want context.Canceled", err)
	}
	if elapsed := time.Since(started); elapsed > time.Second {
		t.Fatalf("capture outlived its cancelled context by %v", elapsed)
	}
}
