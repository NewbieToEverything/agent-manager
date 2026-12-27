package kiro

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// Printed by kiro-cli 3.1.0 right after the trust gate, before any prompt.
const listAfterTrust = `[
  {
    "cwd": "/home/user/src/demo-project",
    "sessions": [
      {
        "sessionId": "sess_a92aea39-1bad-4faf-a546-793e09d35d3f",
        "source": "v3",
        "title": "New Session",
        "updatedAt": "2026-11-06T15:41:55.078Z",
        "executionTarget": "local",
        "status": "idle"
      }
    ],
    "complete": true
  }
]
`

// Printed by kiro-cli 3.1.0 while a tool approval was open.
const listDuringApproval = `[{"cwd":"/home/user/src/demo-project","sessions":[{"sessionId":"sess_a92aea39-1bad-4faf-a546-793e09d35d3f","source":"v3","title":"List Directory Contents","updatedAt":"2026-11-06T15:42:16.283Z","executionTarget":"local","status":"idle"}],"complete":true}]
`

const capturedID = "sess_a92aea39-1bad-4faf-a546-793e09d35d3f"

func stubList(t *testing.T, list func(cwd string) (string, error)) {
	t.Helper()
	saved := sessionList
	sessionList = func(cwd string, _ agentsession.Env) ([]workspaceSessions, error) {
		out, err := list(cwd)
		if err != nil {
			return nil, err
		}
		return parseSessions([]byte(out))
	}
	t.Cleanup(func() { sessionList = saved })
}

func inCwd(document, cwd string) string {
	return strings.ReplaceAll(document, "/home/user/src/demo-project", filepath.ToSlash(cwd))
}

func TestParseKiroSessionsReadsTheRealList(t *testing.T) {
	for name, document := range map[string]string{"after trust": listAfterTrust, "during approval": listDuringApproval} {
		workspaces, err := parseSessions([]byte(document))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(workspaces) != 1 || workspaces[0].Cwd != "/home/user/src/demo-project" || len(workspaces[0].Sessions) != 1 {
			t.Fatalf("%s: workspaces = %+v", name, workspaces)
		}
		if session := workspaces[0].Sessions[0]; session.SessionID != capturedID || session.UpdatedAt.IsZero() {
			t.Fatalf("%s: session = %+v", name, session)
		}
	}
	if _, err := parseSessions([]byte("[]")); err != nil {
		t.Fatalf("empty list before trust: %v", err)
	}
}

func TestParseKiroSessionsRefusesMalformedOutput(t *testing.T) {
	for _, out := range []string{"", "Not logged in", `{"cwd":"/x"}`, `[{"sessions":[{"sessionId":"s","updatedAt":"yesterday"}]}]`} {
		if _, err := parseSessions([]byte(out)); err == nil {
			t.Fatalf("parseSessions(%q) accepted it", out)
		}
	}
}

func TestCaptureKiroTakesTheSessionListedAfterLaunch(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	cwd := t.TempDir()
	stubList(t, func(string) (string, error) { return inCwd(listAfterTrust, cwd), nil })
	launched := time.Date(2026, 11, 6, 15, 41, 50, 0, time.UTC)
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, launched, nil, ""); !ok || id != capturedID {
		t.Fatalf("Capture = %q %v, want %s", id, ok, capturedID)
	}
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, launched, map[string]bool{capturedID: true}, ""); ok {
		t.Fatalf("Capture took a claimed session %q", id)
	}
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, launched.Add(time.Hour), nil, ""); ok {
		t.Fatalf("Capture took a session older than the launch: %q", id)
	}
	if id, ok := store.Capture(agentsession.Launch{Cwd: filepath.Join(cwd, "other")}, launched, nil, ""); ok {
		t.Fatalf("Capture took another directory's session: %q", id)
	}
}

func TestCaptureKiroPicksTheEarliestUnclaimedOfSeveral(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	cwd := t.TempDir()
	first, second := "sess_11111111-1111-4111-8111-111111111111", "sess_22222222-2222-4222-8222-222222222222"
	list := `[{"cwd":"` + filepath.ToSlash(cwd) + `","sessions":[` +
		`{"sessionId":"` + second + `","updatedAt":"2026-11-06T15:42:30.000Z"},` +
		`{"sessionId":"` + first + `","updatedAt":"2026-11-06T15:42:10.000Z"},` +
		`{"sessionId":"bad id; rm","updatedAt":"2026-11-06T15:42:00.000Z"}],"complete":true}]`
	stubList(t, func(string) (string, error) { return list, nil })
	launched := time.Date(2026, 11, 6, 15, 42, 5, 0, time.UTC)
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, launched, nil, ""); !ok || id != first {
		t.Fatalf("Capture = %q %v, want %s", id, ok, first)
	}
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, launched, map[string]bool{first: true}, ""); !ok || id != second {
		t.Fatalf("Capture with the first claimed = %q %v, want %s", id, ok, second)
	}
}

func TestKiroListFailureCapturesNothing(t *testing.T) {
	cli := clitest.Load(t, CLI)
	store := cli.Conversations
	cwd := t.TempDir()
	stubList(t, func(string) (string, error) { return "", errors.New("kiro-cli: not logged in") })
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, time.Time{}, nil, ""); ok {
		t.Fatalf("Capture = %q on a failed list", id)
	}
	if _, err := store.Snapshot(agentsession.Launch{Cwd: cwd}); err == nil {
		t.Fatal("Snapshot succeeded on a failed list")
	}
	if _, err := cli.HasSaved("kiro", capturedID, agentsession.Launch{Cwd: cwd}); err == nil {
		t.Fatal("Saved reported no error on a failed list")
	}
}

func TestRecaptureKiroBindsTheSessionThatMoved(t *testing.T) {
	cli := clitest.Load(t, CLI)
	store := cli.Conversations
	cwd := t.TempDir()
	document := listAfterTrust
	stubList(t, func(string) (string, error) { return inCwd(document, cwd), nil })
	snapshot, err := store.Snapshot(agentsession.Launch{Cwd: cwd})
	if err != nil || len(snapshot) != 1 {
		t.Fatalf("Snapshot = %v %v", snapshot, err)
	}
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: cwd}, snapshot, nil); ok {
		t.Fatalf("Recapture bound %q before it moved", id)
	}
	document = listDuringApproval
	if id, ok := agentsession.Recapture(store, agentsession.Launch{Cwd: cwd}, snapshot, nil); !ok || id != capturedID {
		t.Fatalf("Recapture = %q %v, want %s", id, ok, capturedID)
	}
	if saved, err := cli.HasSaved("kiro", capturedID, agentsession.Launch{Cwd: cwd}); err != nil || !saved {
		t.Fatalf("Saved = %v %v", saved, err)
	}
}

func TestKiroSessionListRunsInTheSessionDirectory(t *testing.T) {
	store := clitest.Load(t, CLI).Conversations
	testenv.FakeCLI(t, "kiro-cli", `[ "$*" = "chat --list-sessions -f json" ] || exit 2
printf '[{"cwd":"%s","sessions":[{"sessionId":"sess_a92aea39-1bad-4faf-a546-793e09d35d3f","updatedAt":"2026-11-06T15:41:55.078Z"}],"complete":true}]\n' "$(pwd -P)"
`)
	cwd := t.TempDir()
	launched := time.Date(2026, 11, 6, 15, 41, 50, 0, time.UTC)
	if id, ok := store.Capture(agentsession.Launch{Cwd: cwd}, launched, nil, ""); !ok || id != capturedID {
		t.Fatalf("Capture = %q %v, want %s", id, ok, capturedID)
	}
}

func TestSavedKiroSessionList(t *testing.T) {
	cli := clitest.Load(t, CLI)
	testenv.SkipPOSIXShell(t)
	cwd := agentsession.ResolvePath(t.TempDir())
	list := func(dir string) string {
		return `[{"cwd":` + testenv.JSONString(dir) + `,"sessions":[{"sessionId":"sess_saved","updatedAt":"2026-11-06T15:41:55.078Z"}],"complete":true}]`
	}
	for _, tc := range []struct {
		name, stdout, stderr string
		exit                 int
		wantSaved            bool
		wantError            []string
		omit                 []string
	}{
		{
			name: "missing proxy", exit: 2,
			stderr:    "missing proxy environment\n  HTTPS_PROXY is required\n",
			wantError: []string{"kiro-cli chat --list-sessions", "exit status 2", "missing proxy environment HTTPS_PROXY is required"},
		},
		{
			name: "redacted stderr", exit: 2,
			stderr:    "missing proxy token=token-secret password: password-secret https://user:pass@host/",
			wantError: []string{"exit status 2", "missing proxy", "[REDACTED]"},
			omit:      []string{"token-secret", "password-secret", "user:pass"},
		},
		{
			name: "stderr tail", exit: 2,
			stderr:    "START-OF-OUTPUT" + strings.Repeat("noise ", 200) + "END-OF-OUTPUT\n",
			wantError: []string{"exit status 2", "END-OF-OUTPUT"}, omit: []string{"START-OF-OUTPUT"},
		},
		{
			name: "stdout fallback", exit: 2, stdout: "missing proxy on stdout",
			wantError: []string{"exit status 2", "missing proxy on stdout"},
		},
		{
			name:      "invalid JSON",
			stdout:    "START-OF-OUTPUT" + strings.Repeat("noise ", 200) + "token=json-secret END-OF-OUTPUT",
			wantError: []string{"kiro-cli chat --list-sessions: printed no session list", "END-OF-OUTPUT", "[REDACTED]"},
			omit:      []string{"START-OF-OUTPUT", "json-secret"},
		},
		{name: "saved with stderr warning", stderr: "warning from wrapper", stdout: list(cwd), wantSaved: true},
		{name: "missing id", stdout: strings.ReplaceAll(list(cwd), "sess_saved", "sess_other")},
		{name: "other directory", stdout: list(t.TempDir())},
		{name: "empty list", stdout: `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin := t.TempDir()
			quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'" }
			script := fmt.Sprintf("#!/bin/sh\n[ \"$*\" = 'chat --list-sessions -f json' ] || exit 99\nprintf '%%s\\n' %s\nprintf '%%s\\n' %s >&2\nexit %d\n", quote(tc.stdout), quote(tc.stderr), tc.exit)
			testenv.Must(t, os.WriteFile(filepath.Join(bin, "kiro-cli"), []byte(script), 0o755))
			saved, err := cli.HasSaved("kiro", "sess_saved", agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"PATH": bin}})
			if len(tc.wantError) == 0 {
				if saved != tc.wantSaved || err != nil {
					t.Fatalf("Saved = %v, %v, want %v, nil", saved, err, tc.wantSaved)
				}
				return
			}
			if saved || err == nil {
				t.Fatalf("Saved = %v, %v, want false and an error", saved, err)
			}
			if !strings.HasPrefix(err.Error(), "cannot read the conversations kiro saved:") {
				t.Errorf("error lost its prefix: %v", err)
			}
			for _, want := range tc.wantError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q does not contain %q", err, want)
				}
			}
			for _, secret := range tc.omit {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("error contains %q", secret)
				}
			}
		})
	}
}
