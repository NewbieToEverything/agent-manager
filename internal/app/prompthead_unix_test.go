//go:build unix

package app

import (
	"errors"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/tmux"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// piPane paints pi's composer, a bare row between two rules, holding draft,
// and parks the caret after it the way pi does. The session row names pi,
// so the check reads it with pi's own rules.
func piPane(t *testing.T, driver *tmux.Driver, st *store.Store, id, draft string) {
	t.Helper()
	rule := strings.Repeat("─", 40)
	script := "printf '%s\\n%s\\n%s\\033[2;" + strconv.Itoa(len(draft)+1) + "H' " + tmux.ShellQuote(rule) + " " + tmux.ShellQuote(draft) + " " + tmux.ShellQuote(rule) + "; exec sleep 300"
	if err := driver.Create(id, t.TempDir(), script, nil, 80, 10); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	if err := st.CreateSession(store.Session{ID: id, Name: id, Tool: "pi", Cwd: "/tmp", Status: "idle", CreatedAt: time.Now(), LastStatusAt: time.Now()}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	var out string
	if !testenv.WaitFor(5*time.Second, func() bool {
		out, _ = driver.CapturePane(id)
		return strings.Count(out, rule) == 2
	}) {
		t.Fatalf("pane never painted the composer: %q", out)
	}
}

// Issue 850: with the arrow step set to attach, pi's empty prompt in an
// attached session answers yes, so ← goes back; a draft before the caret
// answers no, so ← stays the agent's. Any other value answers no.
func TestPromptHeadReadsTheAttachedPane(t *testing.T) {
	if _, err := exec.LookPath(tmux.Binary); err != nil {
		t.Skip("tmux not installed")
	}
	driver, err := tmux.NewWithSocket("amapphead")
	testenv.Must(t, err)
	t.Cleanup(func() { exec.Command(tmux.Binary, "-L", "amapphead", "kill-server").Run() })
	profile := t.TempDir()
	st, err := store.Open(filepath.Join(profile, "state.db"))
	testenv.Must(t, err)
	t.Cleanup(func() { st.Close() })
	piPane(t, driver, st, "aa01", "")
	piPane(t, driver, st, "aa02", "draft")
	testenv.Must(t, driver.Create("aa03", t.TempDir(), `printf '\033[2J\033[H\033[?25l❯ \033[7mr\033[0;2mun the tests\033[0m\033[1;3H'; exec sleep 300`, nil, 80, 10))
	t.Cleanup(func() { driver.Kill("aa03") })
	testenv.Must(t, st.CreateSession(store.Session{ID: "aa03", Name: "aa03", Tool: "claude", Cwd: "/tmp", Status: "idle", CreatedAt: time.Now(), LastStatusAt: time.Now()}))

	if err := PromptHead(profile, driver, []string{"am_aa01"}); !errors.Is(err, ErrNotAtPromptHead) {
		t.Fatalf("arrow step unset: %v, want ErrNotAtPromptHead", err)
	}
	testenv.Must(t, st.SetSetting(store.ArrowStepSetting, store.ArrowStepAttach))
	if err := PromptHead(profile, driver, []string{"am_aa01"}); err != nil {
		t.Fatalf("pi's empty prompt: %v, want the caret at its head", err)
	}
	if err := PromptHead(profile, driver, []string{"am_aa02"}); !errors.Is(err, ErrNotAtPromptHead) {
		t.Fatalf("pi's draft: %v, want ErrNotAtPromptHead", err)
	}
	var hintErr error
	if !testenv.WaitFor(5*time.Second, func() bool {
		hintErr = PromptHead(profile, driver, []string{"am_aa03"})
		return hintErr == nil
	}) {
		t.Fatalf("claude's suggestion behind a painted caret: %v, want the caret at its head", hintErr)
	}
	for _, name := range []string{"am_ffff", "aa01", "user-session"} {
		if err := PromptHead(profile, driver, []string{name}); err == nil {
			t.Fatalf("%s answered yes; only a managed session the store knows can", name)
		}
	}
	for _, value := range []string{"on", "off"} {
		testenv.Must(t, st.SetSetting(store.ArrowStepSetting, value))
		if err := PromptHead(profile, driver, []string{"am_aa01"}); !errors.Is(err, ErrNotAtPromptHead) {
			t.Fatalf("arrow step %s: %v, want ErrNotAtPromptHead", value, err)
		}
	}
}
