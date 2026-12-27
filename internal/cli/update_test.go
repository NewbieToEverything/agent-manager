package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/update"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// swapUpdateSeams steers the update path: exec, detection and the refresh
// catalog; apply is swapped per test where the test needs to see it.
func swapUpdateSeams(t *testing.T, execPath string, manager update.Manager, result update.Result, refreshErr error) {
	t.Helper()
	oldExec, oldDetect, oldRefresh, oldUpgraded, oldForInstall := updateExecutable, updateDetect, updateRefresh, updateUpgraded, updateForInstall
	updateExecutable = func() (string, error) { return execPath, nil }
	updateDetect = func(string) update.Manager { return manager }
	updateRefresh = func(context.Context, string, string) (update.Result, error) { return result, refreshErr }
	updateUpgraded = func(update.Manager, string, string, string) (string, bool, error) { return execPath, true, nil }
	t.Cleanup(func() {
		updateExecutable, updateDetect, updateRefresh, updateUpgraded, updateForInstall = oldExec, oldDetect, oldRefresh, oldUpgraded, oldForInstall
	})
}

func TestUpdateShowsUsageOnHelp(t *testing.T) {
	var out bytes.Buffer
	err := runUpdate("0.31.0")(&out, []string{"-h"}, t.TempDir())
	if !errors.Is(err, ErrUsageShown) {
		t.Fatalf("update -h returned %v, want ErrUsageShown", err)
	}
	if !strings.Contains(out.String(), usageUpdate) {
		t.Fatalf("update -h output = %q", out.String())
	}
}

func TestUpdateRejectsOperands(t *testing.T) {
	if err := runUpdate("0.31.0")(&bytes.Buffer{}, []string{"extra"}, t.TempDir()); err == nil {
		t.Fatal("update with an operand returned a nil error")
	}
}

func TestUpdateReportsAdviceOnlyManagers(t *testing.T) {
	swapUpdateSeams(t, "agent-manager",
		update.Manager{Name: "pacman", Advice: "install an AUR helper first, then: yay -S agent-manager-bin"},
		update.Result{}, nil)
	err := runUpdate("0.31.0")(&bytes.Buffer{}, nil, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "AUR helper") {
		t.Fatalf("update with advice returned %v", err)
	}
}

func TestUpdateRequiresClosedManager(t *testing.T) {
	for _, tc := range []struct{ name, path, want string }{
		{"Scoop", `C:\Users\Jane\scoop\apps\agent-manager\current\agent-manager.exe`, "Close agent-manager, then run scoop update, then scoop update agent-manager"},
		{"winget", `C:\Users\Jane\AppData\Local\Microsoft\WinGet\Links\agent-manager.exe`, "close agent-manager, then run winget upgrade --id YoanWai.AgentManager -e"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			swapUpdateSeams(t, tc.path, update.Manager{}, update.Result{}, nil)
			updateDetect = update.DetectManager
			updateRefresh = func(context.Context, string, string) (update.Result, error) {
				t.Fatalf("%s update must not download or replace its managed binary", tc.name)
				return update.Result{}, nil
			}
			err := runUpdate("0.43.0")(&bytes.Buffer{}, nil, t.TempDir())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("%s update returned %v", tc.name, err)
			}
		})
	}
}

func TestUpdateDelegatedRunsTheManagerCommand(t *testing.T) {
	swapUpdateSeams(t, "agent-manager", update.Manager{Name: "true", Command: []string{"true"}}, update.Result{}, nil)
	var out bytes.Buffer
	if err := runUpdate("0.31.0")(&out, nil, t.TempDir()); err != nil {
		t.Fatalf("delegated update: %v", err)
	}
	if !strings.Contains(out.String(), "updated with true") {
		t.Fatalf("delegated update output = %q", out.String())
	}
}

func TestUpdateDelegatedTellsCurrentFromStuck(t *testing.T) {
	cases := []struct {
		label      string
		available  update.Result
		channelErr error
		wantErr    string
		wantOut    string
	}{
		{label: "channel has nothing newer", wantOut: "already up to date"},
		{label: "channel has a release the manager did not install", available: update.Result{Latest: "v0.32.0"}, wantErr: "true finished, still on 0.31.0, and v0.32.0 is available"},
		{label: "channel cannot be read", channelErr: errors.New("offline"), wantErr: "true finished, still on 0.31.0: offline"},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			swapUpdateSeams(t, "agent-manager", update.Manager{Name: "true", Command: []string{"true"}}, update.Result{}, nil)
			updateUpgraded = func(update.Manager, string, string, string) (string, bool, error) { return "agent-manager", false, nil }
			updateForInstall = func(context.Context, string, string, update.Manager, bool, update.Result) (update.Result, error) {
				return tc.available, tc.channelErr
			}
			var out bytes.Buffer
			err := runUpdate("0.31.0")(&out, nil, t.TempDir())
			if tc.wantErr != "" {
				if err == nil || err.Error() != tc.wantErr {
					t.Fatalf("err = %v, want %q", err, tc.wantErr)
				}
				return
			}
			testenv.Must(t, err)
			if !strings.Contains(out.String(), tc.wantOut) {
				t.Fatalf("out = %q, want %q", out.String(), tc.wantOut)
			}
		})
	}
}

func TestUpdateDelegatedReportsFailure(t *testing.T) {
	swapUpdateSeams(t, "agent-manager", update.Manager{Name: "false", Command: []string{"false"}}, update.Result{}, nil)
	err := runUpdate("0.31.0")(&bytes.Buffer{}, nil, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "false:") {
		t.Fatalf("failed delegated update returned %v", err)
	}
}

func TestUpdateReportsUpToDate(t *testing.T) {
	swapUpdateSeams(t, "agent-manager", update.Manager{},
		update.Result{Releases: []update.Release{{Version: "v0.31.0"}}}, nil)
	var out bytes.Buffer
	if err := runUpdate("0.31.0")(&out, nil, t.TempDir()); err != nil {
		t.Fatalf("up-to-date update: %v", err)
	}
	if !strings.Contains(out.String(), "already up to date") {
		t.Fatalf("up-to-date output = %q", out.String())
	}
}

func TestUpdateRefusesNonReleaseBuilds(t *testing.T) {
	swapUpdateSeams(t, "agent-manager", update.Manager{}, update.Result{}, nil)
	refreshed := false
	oldRefresh := updateRefresh
	updateRefresh = func(context.Context, string, string) (update.Result, error) {
		refreshed = true
		return update.Result{}, nil
	}
	t.Cleanup(func() { updateRefresh = oldRefresh })
	for _, version := range []string{"dev", "v0.31.0-10-g1656b508-dirty"} {
		err := runUpdate(version)(&bytes.Buffer{}, nil, t.TempDir())
		if err == nil || !strings.Contains(err.Error(), "not a release") {
			t.Fatalf("%s build update returned %v", version, err)
		}
	}
	if refreshed {
		t.Fatal("refresh ran for a dev build")
	}
}

func TestUpdateSwapsTheBinaryForTheLatestRelease(t *testing.T) {
	swapUpdateSeams(t, "/bin/agent-manager", update.Manager{}, update.Result{Latest: "v0.32.0"}, nil)
	var appliedTag, appliedPath string
	oldApply := updateApply
	updateApply = func(_ context.Context, tag, path string) error {
		appliedTag, appliedPath = tag, path
		return nil
	}
	t.Cleanup(func() { updateApply = oldApply })
	var out bytes.Buffer
	if err := runUpdate("0.31.0")(&out, nil, t.TempDir()); err != nil {
		t.Fatalf("update: %v", err)
	}
	if appliedTag != "v0.32.0" || appliedPath != "/bin/agent-manager" {
		t.Fatalf("apply got (%q, %q), want (v0.32.0, /bin/agent-manager)", appliedTag, appliedPath)
	}
	if !strings.Contains(out.String(), "updating to v0.32.0...") {
		t.Fatalf("update output = %q", out.String())
	}
	if !strings.Contains(out.String(), "updated to v0.32.0") {
		t.Fatalf("update output = %q", out.String())
	}
}

func TestUpdateJSONReportsTheVersion(t *testing.T) {
	swapUpdateSeams(t, "agent-manager", update.Manager{}, update.Result{Latest: "v0.32.0"}, nil)
	oldApply := updateApply
	updateApply = func(context.Context, string, string) error { return nil }
	t.Cleanup(func() { updateApply = oldApply })
	var out bytes.Buffer
	if err := runUpdate("0.31.0")(&out, []string{"--json"}, t.TempDir()); err != nil {
		t.Fatalf("update --json: %v", err)
	}
	if !strings.Contains(out.String(), `"version": "v0.32.0"`) {
		t.Fatalf("update --json output = %q", out.String())
	}
	if strings.Contains(out.String(), "updating to") {
		t.Fatalf("update --json output carries the human progress line: %q", out.String())
	}
}

func TestUpdateReportsRefreshFailures(t *testing.T) {
	swapUpdateSeams(t, "agent-manager", update.Manager{}, update.Result{}, errors.New("github unreachable"))
	err := runUpdate("0.31.0")(&bytes.Buffer{}, nil, t.TempDir())
	if err == nil || err.Error() != "update: could not reach GitHub: github unreachable" {
		t.Fatalf("refresh failure returned %v", err)
	}
}

func TestUpdateReportsApplyFailures(t *testing.T) {
	swapUpdateSeams(t, "agent-manager", update.Manager{}, update.Result{Latest: "v0.32.0"}, nil)
	oldApply := updateApply
	updateApply = func(context.Context, string, string) error { return errors.New("disk full") }
	t.Cleanup(func() { updateApply = oldApply })
	err := runUpdate("0.31.0")(&bytes.Buffer{}, nil, t.TempDir())
	if err == nil || err.Error() != "update: disk full" {
		t.Fatalf("apply failure returned %v", err)
	}
}

func TestUpdateExecutableFailureReachesTheCaller(t *testing.T) {
	oldExec := updateExecutable
	updateExecutable = func() (string, error) { return "", errors.New("no executable") }
	t.Cleanup(func() { updateExecutable = oldExec })
	err := runUpdate("0.31.0")(&bytes.Buffer{}, nil, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "no executable") {
		t.Fatalf("executable failure returned %v", err)
	}
}

func TestUpdateUpToDateJSONReportsIt(t *testing.T) {
	swapUpdateSeams(t, "agent-manager", update.Manager{},
		update.Result{Releases: []update.Release{{Version: "v0.31.0"}}}, nil)
	var out bytes.Buffer
	if err := runUpdate("0.31.0")(&out, []string{"--json"}, t.TempDir()); err != nil {
		t.Fatalf("up-to-date --json: %v", err)
	}
	if !strings.Contains(out.String(), `"up_to_date": true`) {
		t.Fatalf("up-to-date --json output = %q", out.String())
	}
}

func TestUpdateDelegatedJSONKeepsTheRecordClean(t *testing.T) {
	swapUpdateSeams(t, "agent-manager",
		update.Manager{Name: "echo", Command: []string{"echo", "progress-line"}}, update.Result{}, nil)
	var out bytes.Buffer
	if err := runUpdate("0.31.0")(&out, []string{"--json"}, t.TempDir()); err != nil {
		t.Fatalf("delegated --json: %v", err)
	}
	if !strings.Contains(out.String(), `"delegate": "echo progress-line"`) {
		t.Fatalf("delegated --json output = %q", out.String())
	}
	// The manager's own stdout must not share the stream with the record.
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 3 {
		t.Fatalf("delegated --json output holds %d lines, want the record only: %q", len(lines), out.String())
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("write failed") }

func TestUpdateReportsProgressWriteFailures(t *testing.T) {
	swapUpdateSeams(t, "agent-manager", update.Manager{}, update.Result{Latest: "v0.32.0"}, nil)
	applied := false
	oldApply := updateApply
	updateApply = func(context.Context, string, string) error { applied = true; return nil }
	t.Cleanup(func() { updateApply = oldApply })
	err := runUpdate("0.31.0")(failingWriter{}, nil, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "write failed") {
		t.Fatalf("progress write failure returned %v", err)
	}
	if applied {
		t.Fatal("apply ran despite the failed progress write")
	}
}

func TestUpdateNightlyRefusesPackageManagers(t *testing.T) {
	for _, name := range []string{"Homebrew", "Scoop", "winget", "pacman", "mise", "Nix"} {
		t.Run(name, func(t *testing.T) {
			swapUpdateSeams(t, "agent-manager", update.Manager{Name: name}, update.Result{}, nil)
			updateRefresh = func(context.Context, string, string) (update.Result, error) {
				t.Fatal("managed nightly fetched releases")
				return update.Result{}, nil
			}
			err := runUpdate("v0.49.0")(&bytes.Buffer{}, []string{"--channel", "nightly"}, t.TempDir())
			if err == nil || !strings.Contains(err.Error(), "separate direct binary") || !strings.Contains(err.Error(), "docs/install.md") {
				t.Fatalf("%s: %v", name, err)
			}
		})
	}
}

func TestUpdateRejectsUnknownChannel(t *testing.T) {
	err := runUpdate("v0.49.0")(&bytes.Buffer{}, []string{"--channel", "preview"}, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "channel must be nightly or stable") {
		t.Fatalf("invalid channel: %v", err)
	}
}
