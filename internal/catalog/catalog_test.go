package catalog

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestAReaderThatFailsSaysWhy(t *testing.T) {
	t.Setenv("CATALOG_FAKE", "exit")
	if _, err := Fetch(context.Background(), ReadACP, os.Args[0], t.TempDir(), nil); err == nil || !strings.Contains(err.Error(), "exited before answering") {
		t.Fatalf("exit err = %v", err)
	}
}

func TestAReasonNamesAVariableInsteadOfItsValue(t *testing.T) {
	leaked := func(vars map[string]string) (Catalog, error) {
		vars["CATALOG_FAKE"] = "leaks"
		return Fetch(context.Background(), readRows, os.Args[0], t.TempDir(), vars)
	}
	_, err := leaked(map[string]string{
		"CATALOG_TOKEN": "sk-first-line\n  sk-\"second\"-line",
		"CATALOG_SHORT": "sk-first",
		"CATALOG_FLAG":  "true",
	})
	if want := "exit status 1: refused $CATALOG_TOKEN as true for this account, $CATALOG_SHORT too"; err == nil || err.Error() != want {
		t.Fatalf("err = %v\nwant  %s", err, want)
	}
	_, err = leaked(map[string]string{"CATALOG_TOKEN": "sk-ab\n\n  sk-cd"})
	if want := "exit status 1: refused $CATALOG_TOKEN as"; err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Fatalf("err = %v\nwant  %s", err, want)
	}
}

// A pi older than its minimum saves every model set_model asks about as
// the user's default, so the refusal comes before the RPC starts.
func TestRefreshRefusesACLIOlderThanItsMinimum(t *testing.T) {
	t.Setenv("CATALOG_FAKE", "outdated")
	tool := config.CLI{Adapter: config.Adapter{Models: readRows}, Command: os.Args[0], CatalogCommand: os.Args[0], MinimumVersion: "0.84.3"}

	_, err := Refresh(context.Background(), t.TempDir(), "acme", tool, store.EnvProfile{})
	var outdated config.OutdatedToolError
	if !errors.As(err, &outdated) || outdated.Installed != "0.84.2" {
		t.Fatalf("err = %v, want 0.84.2 refused", err)
	}
}

// A kept answer must not skip the floor. An older pi would save every model
// the list asks about as the user's default.
func TestLoadRefusesAnOlderCLIBeforeTheKeptAnswer(t *testing.T) {
	t.Setenv("CATALOG_FAKE", "outdated")
	dir := t.TempDir()
	tool := config.CLI{Adapter: config.Adapter{Models: readRows}, Command: os.Args[0], CatalogCommand: os.Args[0], MinimumVersion: "0.84.3"}
	testenv.Must(t, Keep(dir, "acme", tool, store.EnvProfile{}, Catalog{Models: []Model{{ID: "kept"}}}))

	_, err := Load(context.Background(), dir, "acme", tool, store.EnvProfile{})
	var outdated config.OutdatedToolError
	if !errors.As(err, &outdated) || outdated.Installed != "0.84.2" {
		t.Fatalf("err = %v, want the kept answer refused", err)
	}
}

// A caller leaving mid-answer stops the CLI it asked, which its own process
// group keeps out of reach of the terminal's signals.
func TestStopAllEndsACLIMidAnswer(t *testing.T) {
	t.Setenv("CATALOG_FAKE", "silent")
	done := make(chan error, 1)
	go func() {
		_, err := Fetch(context.Background(), ReadACP, os.Args[0], t.TempDir(), nil)
		done <- err
	}()
	pid := waitRunningPid(t)
	StopAll()
	if testenv.ProcessAlive(pid) {
		t.Fatalf("process %d outlived StopAll", pid)
	}
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("a stopped CLI answered")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Fetch still waits on a stopped CLI")
	}
}

// A server that ignores the polite stop, and a child it forked that ignores
// it too, both end within the grace period: stop kills the whole tree, not
// only the process it started.
func TestStopAllKillsAChildThatIgnoresTheStop(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv("CATALOG_FAKE", "stubborn")
	t.Setenv("CATALOG_CHILD_PID", pidFile)
	done := make(chan error, 1)
	go func() {
		_, err := Fetch(context.Background(), ReadACP, os.Args[0], t.TempDir(), nil)
		done <- err
	}()
	child, server := waitPid(t, pidFile), waitRunningPid(t)
	StopAll()
	if testenv.ProcessAlive(server) {
		t.Fatalf("server %d outlived StopAll", server)
	}
	<-done
	if !testenv.WaitFor(2*time.Second, func() bool { return !testenv.ProcessAlive(child) }) {
		t.Fatalf("child %d outlived StopAll", child)
	}
}

// A server that ends at the stop can leave behind a child that ignores it
// and holds none of its pipes; the server going first does not spare it.
func TestStopAllKillsAChildItsServerLeftBehind(t *testing.T) {
	pidFile := filepath.Join(t.TempDir(), "child.pid")
	t.Setenv("CATALOG_FAKE", "orphaning")
	t.Setenv("CATALOG_CHILD_PID", pidFile)
	done := make(chan error, 1)
	go func() {
		_, err := Fetch(context.Background(), ReadACP, os.Args[0], t.TempDir(), nil)
		done <- err
	}()
	child := waitPid(t, pidFile)
	StopAll()
	<-done
	if !testenv.WaitFor(2*time.Second, func() bool { return !testenv.ProcessAlive(child) }) {
		t.Fatalf("child %d outlived StopAll", child)
	}
}

// waitRunningPid returns the pid of the CLI a Fetch started.
func waitRunningPid(t *testing.T) int {
	t.Helper()
	var pid int
	if !testenv.WaitFor(10*time.Second, func() bool {
		running.Lock()
		defer running.Unlock()
		for proc := range running.procs {
			pid = proc.cmd.Process.Pid
		}
		return pid != 0
	}) {
		t.Fatal("the CLI never started")
	}
	return pid
}

// waitPid reads the pid a fake publishes at path once it is there.
func waitPid(t *testing.T, path string) int {
	t.Helper()
	var pid int
	if !testenv.WaitFor(10*time.Second, func() bool {
		raw, err := os.ReadFile(path)
		if err != nil {
			return false
		}
		pid, err = strconv.Atoi(strings.TrimSpace(string(raw)))
		testenv.Must(t, err)
		return true
	}) {
		t.Fatalf("no pid at %s", path)
	}
	return pid
}

// An answer stands for a while and for the binary it came from; either
// outdated, it is asked again.
func TestCachedAnswersAgeAndFollowTheBinary(t *testing.T) {
	t.Setenv("CATALOG_FAKE", "rows")
	configDir := t.TempDir()
	tool := config.CLI{Adapter: config.Adapter{Models: readRows}, CatalogCommand: os.Args[0]}
	if _, _, ok := Cached(configDir, "acme", tool, store.EnvProfile{}); ok {
		t.Fatal("a cache before any answer")
	}
	cat, err := Load(context.Background(), configDir, "acme", tool, store.EnvProfile{})
	if err != nil || len(cat.Models) != 3 {
		t.Fatalf("Load = %+v, %v", cat, err)
	}
	if got, fresh, ok := Cached(configDir, "acme", tool, store.EnvProfile{}); !ok || !fresh || !reflect.DeepEqual(got, cat) {
		t.Fatalf("Cached = %+v fresh=%v ok=%v", got, fresh, ok)
	}
	path := filepath.Join(configDir, "catalogs", "acme.json")
	rewrite := func(edit func(*cached)) {
		raw, err := os.ReadFile(path)
		testenv.Must(t, err)
		var entry cached
		testenv.Must(t, json.Unmarshal(raw, &entry))
		edit(&entry)
		raw, err = json.Marshal(entry)
		testenv.Must(t, err)
		testenv.Must(t, os.WriteFile(path, raw, 0o644))
	}
	rewrite(func(entry *cached) { entry.ReadAt = time.Now().Add(-freshFor - time.Minute) })
	if _, fresh, ok := Cached(configDir, "acme", tool, store.EnvProfile{}); !ok || fresh {
		t.Fatalf("an old answer reads fresh=%v ok=%v", fresh, ok)
	}
	rewrite(func(entry *cached) { entry.ReadAt = time.Now(); entry.Binary = "an older build" })
	if _, fresh, _ := Cached(configDir, "acme", tool, store.EnvProfile{}); fresh {
		t.Fatal("an answer from another binary reads fresh")
	}
	// What the release before environments kept is still used.
	raw, err := json.Marshal(map[string]any{"read_at": time.Now(), "binary": binaryStamp(tool.CatalogCommand), "catalog": cat})
	testenv.Must(t, err)
	testenv.Must(t, os.WriteFile(path, raw, 0o644))
	if got, fresh, ok := Cached(configDir, "acme", tool, store.EnvProfile{}); !ok || !fresh || !reflect.DeepEqual(got, cat) {
		t.Fatalf("an earlier release's answer = %+v fresh=%v ok=%v", got, fresh, ok)
	}
}

func TestCachedAnswersAreKeptPerEnvironment(t *testing.T) {
	configDir := t.TempDir()
	tool := config.CLI{CatalogCommand: os.Args[0]}
	const secret = "sk-very-secret"
	profile := func(name string) store.EnvProfile {
		env := store.EnvProfile{Name: name}
		if name != "" {
			env.Vars = map[string]string{"TOKEN": secret, "HOST": "a"}
		}
		return env
	}
	names := []string{"", "work", "Work", "a/b", "../x", "a:b", "a\\b"}
	for _, name := range names {
		testenv.Must(t, Keep(configDir, "acme", tool, profile(name), Catalog{Models: []Model{{ID: "for " + name}}}))
	}
	for _, name := range names {
		if cat, fresh, ok := Cached(configDir, "acme", tool, profile(name)); !ok || !fresh || cat.Models[0].ID != "for "+name {
			t.Fatalf("%q reads back %+v fresh=%v ok=%v", name, cat, fresh, ok)
		}
	}
	seen := map[string]bool{}
	testenv.Must(t, filepath.WalkDir(configDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if filepath.Dir(path) != filepath.Join(configDir, "catalogs") {
			t.Errorf("%s is outside catalogs", path)
		}
		seen[strings.ToLower(entry.Name())] = true
		raw, err := os.ReadFile(path)
		if strings.Contains(string(raw), secret) {
			t.Errorf("%s holds a variable's value", path)
		}
		info, statErr := entry.Info()
		testenv.Must(t, statErr)
		want := fs.FileMode(0o600)
		if entry.Name() == "acme.json" {
			want = 0o644
		}
		if runtime.GOOS != "windows" && info.Mode().Perm() != want {
			t.Errorf("%s has mode %v, want %v", path, info.Mode().Perm(), want)
		}
		return err
	}))
	if len(seen) != len(names) {
		t.Fatalf("%d files for %d environments: %v", len(seen), len(names), seen)
	}
	for edit, vars := range map[string]map[string]string{
		"a changed value":    {"TOKEN": secret, "HOST": "b"},
		"an added variable":  {"TOKEN": secret, "HOST": "a", "MORE": ""},
		"a removed variable": {"TOKEN": secret},
		"a moved boundary":   {"TOKEN": secret, "HOSTa": ""},
	} {
		if _, _, ok := Cached(configDir, "acme", tool, store.EnvProfile{Name: "work", Vars: vars}); ok {
			t.Errorf("the answer is still offered after %s", edit)
		}
	}
}
