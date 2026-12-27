package mcpreg

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func addToAcme(ctx context.Context, exe, hooksDir, command string, _ map[string]string) (string, error) {
	return command, RegisterOnce(ctx, "acme", exe, hooksDir, Command{Name: "acme-cli", Args: []string{"mcp", "add", ServerName, "--", exe, "mcp"}})
}

func TestRegisterOnceNamesFailedCommand(t *testing.T) {
	err := RegisterOnce(context.Background(), "acme", "/opt/bin/agent-manager", t.TempDir(),
		Command{Name: "agent-manager-no-such-binary"})
	if err == nil {
		t.Fatal("expected an error when the add command cannot run")
	}
	if !strings.HasPrefix(err.Error(), "acme mcp add: ") {
		t.Fatalf("error = %q, want it to name the tool's add command", err)
	}
}

// Registration runs on the spawn path, where an add that never returns
// would hold every later spawn and kill behind it, so it has to become a
// TimeoutError the caller can start the session through.
func TestApplyGivesUpOnAnAddThatNeverReturns(t *testing.T) {
	dir := testenv.FakeCLI(t, "acme-cli", "exec sleep 30\n")
	saved := RegistrationTimeout
	RegistrationTimeout = 300 * time.Millisecond
	t.Cleanup(func() { RegistrationTimeout = saved })

	start := time.Now()
	_, err := Apply(addToAcme, "/opt/bin/agent-manager", dir, "acme-cli", map[string]string{})
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("Apply waited %s on a hung add", elapsed)
	}
	var timeout *TimeoutError
	if !errors.As(err, &timeout) {
		t.Fatalf("err = %v, want a *TimeoutError", err)
	}
	if timeout.Tool != "acme" {
		t.Fatalf("timeout names %q, want acme", timeout.Tool)
	}
	if want := "acme MCP registration did not finish within 300ms"; err.Error() != want {
		t.Fatalf("err = %q, want %q", err, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "mcp-acme-registered")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a registration that did not finish left a marker: %v", err)
	}
}

// A registration that fails without printing anything must not end in a
// dangling colon.
func TestApplyErrorHasNoDanglingColonWhenTheCommandPrintsNothing(t *testing.T) {
	dir := testenv.FakeCLI(t, "acme-cli", "exit 3\n")

	_, err := Apply(addToAcme, "/opt/bin/agent-manager", dir, "acme-cli", map[string]string{})
	if err == nil {
		t.Fatal("expected the failed add to be an error")
	}
	if TimedOut(err) {
		t.Fatalf("a failed add is not a timeout: %v", err)
	}
	if got := err.Error(); strings.HasSuffix(strings.TrimSpace(got), ":") {
		t.Fatalf("err = %q, ends in a colon", got)
	}
}

func TestApplyErrorKeepsTheOutputOfAFailedCommand(t *testing.T) {
	dir := testenv.FakeCLI(t, "acme-cli", "echo 'no such scope' >&2\nexit 3\n")

	_, err := Apply(addToAcme, "/opt/bin/agent-manager", dir, "acme-cli", map[string]string{})
	if err == nil || !strings.HasSuffix(err.Error(), ": no such scope") {
		t.Fatalf("err = %v, want the command's output at the end", err)
	}
}

// An add that exits 0 but leaves a child holding its stdout has
// registered; waiting for the pipe would hang on the child instead.
func TestApplyDoesNotWaitOnAChildHoldingTheAddsOutput(t *testing.T) {
	dir := testenv.FakeCLI(t, "acme-cli", "sleep 30 &\nexit 0\n")

	start := time.Now()
	if _, err := Apply(addToAcme, "/opt/bin/agent-manager", dir, "acme-cli", map[string]string{}); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > registrationWaitDelay+5*time.Second {
		t.Fatalf("Apply waited %s on the add's leftover child", elapsed)
	}
	marker, err := os.ReadFile(filepath.Join(dir, "mcp-acme-registered"))
	if err != nil || string(marker) != "/opt/bin/agent-manager" {
		t.Fatalf("marker = %q err=%v", marker, err)
	}
}

func TestFormatLimit(t *testing.T) {
	for limit, want := range map[time.Duration]string{
		2 * time.Minute:        "2m",
		90 * time.Second:       "90s",
		20 * time.Second:       "20s",
		300 * time.Millisecond: "300ms",
	} {
		if got := formatLimit(limit); got != want {
			t.Errorf("formatLimit(%s) = %q, want %q", limit, got, want)
		}
	}
}
