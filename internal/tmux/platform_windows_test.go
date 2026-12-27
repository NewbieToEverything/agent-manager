//go:build windows

package tmux

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/pwsh"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

// psmuxSession creates a managed session running command and waits for its
// pane to show want.
func psmuxSession(t *testing.T, driver *Driver, prefix, command, want string) string {
	t.Helper()
	id := prefixedID(prefix)
	if err := driver.Create(id, paneDir(), command, nil, 100, 30); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	if want != "" {
		waitForPaneLine(t, driver, id, want)
	}
	return id
}

// prefixedID names a test session: prefix plus the time, unique per run.
func prefixedID(prefix string) string {
	return prefix + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
}

// waitForPaneLine waits for a pane line that is exactly want, so a typed
// command echoing its own text does not count as its output.
func waitForPaneLine(t *testing.T, driver *Driver, id, want string) {
	t.Helper()
	var pane string
	if testenv.WaitFor(15*time.Second, func() bool {
		var err error
		if pane, err = driver.CapturePane(id); err != nil {
			t.Fatalf("CapturePane: %v", err)
		}
		for _, line := range strings.Split(stripANSI(pane), "\n") {
			if strings.TrimSpace(line) == want {
				return true
			}
		}
		return false
	}) {
		return
	}
	t.Fatalf("pane never showed %q:\n%s", want, pane)
}

func stripANSI(s string) string {
	var out strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != 0x1b {
			out.WriteByte(s[i])
			continue
		}
		if i+1 < len(s) && s[i+1] == '[' {
			i += 2
			for i < len(s) && (s[i] < 0x40 || s[i] > 0x7e) {
				i++
			}
		}
	}
	return out.String()
}

// The launch script runs under PowerShell in the session's first pane, and
// the pane listing finds it without list-panes -f.
func TestPsmuxCreateRunsTheLaunchScript(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "ready", "Write-Output agent-ready", "agent-ready")
	panes, err := driver.Panes()
	if err != nil {
		t.Fatalf("Panes: %v", err)
	}
	if panes[id].PID <= 0 {
		t.Fatalf("Panes should map %q to a pane pid, got %v", id, panes)
	}
}

// A message typed into the pane runs in the PowerShell the script left at
// a prompt.
func TestPsmuxSendTextReachesThePaneShell(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "type", "Write-Output launched", "launched")
	if err := driver.SendText(id, "Write-Output ('x'+'y')"); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	waitForPaneLine(t, driver, id, "xy")
}

// Bindings live on each session's own server, and Create puts them there:
// detach straight to detach-client, requests through a run-shell that sets
// the marker and detaches, and the keys recorded for the next run.
func TestPsmuxCreateBindsTheSessionServer(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "keys", "", "")
	server := func(args ...string) string {
		t.Helper()
		out, err := tmuxCmd(append(sessionRoute(id), args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", args, err, out)
		}
		return string(out)
	}
	root := server("list-keys", "-T", "root")
	lines := map[string]string{}
	for _, line := range strings.Split(root, "\n") {
		if fields := strings.Fields(line); len(fields) >= 4 {
			lines[fields[3]] = line
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(lines["C-q"]), " detach-client") {
		t.Fatalf("C-q should detach; root table:\n%s", root)
	}
	if !strings.Contains(lines["C-r"], "run-shell") || !strings.Contains(lines["F3"], "run-shell") {
		t.Fatalf("C-r and F3 should run the request script; root table:\n%s", root)
	}
	recorded := strings.Fields(server("show-options", "-gqv", rootKeysOption))
	if !slices.Contains(recorded, "C-q") || !slices.Contains(recorded, "C-r") || !slices.Contains(recorded, "F3") {
		t.Fatalf("recorded root keys = %q", recorded)
	}
}

// A pane line that starts with ERROR is pane text, and the capture that
// rides with the cursor query has to hand it back like any other line.
func TestPsmuxDisplayAndCaptureKeepsAnErrorLine(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "errl", "Write-Output 'ERROR: boom'", "ERROR: boom")
	expanded, pane, err := driver.DisplayAndCapture(id, "#{pane_id}")
	if err != nil {
		t.Fatalf("DisplayAndCapture: %v", err)
	}
	if strings.TrimSpace(expanded) != "%1" {
		t.Fatalf("expanded = %q, want the pane id", expanded)
	}
	if !strings.Contains(stripANSI(pane), "ERROR: boom") {
		t.Fatalf("capture lost the pane's ERROR line:\n%s", pane)
	}
}

// The script a request key runs leaves the marker on the session's server
// through PowerShell, the shell psmux's run-shell uses.
func TestPsmuxRequestScriptLeavesTheMarker(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "script", "", "")
	action := driver.requestAction(id, RequestEditor)
	shell, err := pwsh.Path()
	if err != nil {
		t.Skip(err)
	}
	if out, err := exec.Command(shell, "-NoProfile", "-Command", action[1]).CombinedOutput(); err != nil {
		t.Fatalf("request script: %v: %s", err, out)
	}
	if got, err := driver.PendingRequest(id); err != nil || got != RequestEditor {
		t.Fatalf("PendingRequest = %q, %v; want %q", got, err, RequestEditor)
	}
}

// The detach marker is read and cleared on the server of the session the
// user detached from.
func TestPsmuxRequestMarkerIsPerSession(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "req", "", "")
	if out, err := tmuxCmd(append(sessionRoute(id), "set-option", "-g", requestOption, RequestReview)...).CombinedOutput(); err != nil {
		t.Fatalf("set marker: %v: %s", err, out)
	}
	if got, err := driver.PendingRequest(id); err != nil || got != RequestReview {
		t.Fatalf("PendingRequest = %q, %v; want %q", got, err, RequestReview)
	}
	if err := driver.ClearRequest(id); err != nil {
		t.Fatalf("ClearRequest: %v", err)
	}
	if got, err := driver.PendingRequest(id); err != nil || got != "" {
		t.Fatalf("PendingRequest after clear = %q, %v; want empty", got, err)
	}
}

// A pane's $TMUX names its server's pid; that and the pane id pick the
// session, and a pid from any other server answers empty.
func TestPsmuxSessionOfPaneUsesTheServerPid(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "pane", "", "")
	out, err := tmuxCmd("display-message", "-p", "-t", PaneTarget(id), "#{pid} #{pane_id}").CombinedOutput()
	if err != nil {
		t.Fatalf("display-message: %v: %s", err, out)
	}
	pid, pane, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	env := "/tmp/psmux-" + pid + "/" + testSocket + ",1,0"
	if got, err := driver.SessionOfPane(env, pane); err != nil || got != id {
		t.Fatalf("SessionOfPane = %q, %v; want %q", got, err, id)
	}
	if got, err := driver.SessionOfPane("/tmp/psmux-1"+pid+"/"+testSocket+",1,0", pane); err != nil || got != "" {
		t.Fatalf("a stale server pid resolved to %q, %v", got, err)
	}
	if got, err := driver.SessionOfPane("/tmp/psmux-"+pid+"/elsewhere,1,0", pane); err != nil || got != "" {
		t.Fatalf("another namespace resolved to %q, %v", got, err)
	}
}

// The launch script is gone once PowerShell has run it, and Kill takes the
// session's server down.
func TestPsmuxKillRemovesSessionAndScript(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "kill", "Write-Output started", "started")
	if _, err := os.Stat(launchScriptPath(id)); !os.IsNotExist(err) {
		t.Fatalf("launch script left behind: %v", err)
	}
	if err := driver.Kill(id); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	if driver.Exists(id) {
		t.Fatal("session should be gone after Kill")
	}
}

// A relaunch line past send-keys' 1024 bytes reaches the pane's PowerShell
// whole, with the session environment set, and its script is gone once it
// has run.
func TestPsmuxRunInPaneDeliversALongCommand(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "rerun", "Write-Output launched", "launched")
	marker := filepath.Join(t.TempDir(), "ran")
	payload := strings.Repeat("x", 1500)
	command := "[IO.File]::WriteAllText(" + ShellQuote(marker) + ", $env:AGENT_MANAGER_SESSION_ID + ' ' + " + ShellQuote(payload) + ")"
	if err := driver.RunInPane(id, map[string]string{"AGENT_MANAGER_SESSION_ID": "abc123"}, command); err != nil {
		t.Fatalf("RunInPane: %v", err)
	}
	want := "abc123 " + payload
	var got string
	testenv.WaitFor(15*time.Second, func() bool {
		data, _ := os.ReadFile(marker)
		got = string(data)
		return got == want
	})
	if got != want {
		pane, _ := driver.CapturePane(id)
		t.Fatalf("the pane wrote %d bytes, want the session env and the %d-byte payload; pane:\n%s", len(got), len(payload), pane)
	}
	left, err := filepath.Glob(filepath.Join(os.TempDir(), "am-relaunch-"+id+"*"))
	testenv.Must(t, err)
	if len(left) != 0 {
		t.Fatalf("relaunch scripts left behind: %v", left)
	}
}

// A key removed from the profile between relaunches must not stay set in
// the pane's PowerShell, where the next agent would still see it.
func TestPsmuxRunInPaneDropsAKeyTheProfileNoLongerHas(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "drop", "Write-Output launched", "launched")
	if err := driver.RunInPane(id, map[string]string{"AM_SECRET": "old-value", "AM_KEEP": "one"}, "Write-Output first"); err != nil {
		t.Fatalf("RunInPane: %v", err)
	}
	waitForPaneLine(t, driver, id, "first")
	marker := filepath.Join(t.TempDir(), "ran")
	command := "[IO.File]::WriteAllText(" + ShellQuote(marker) + ", [string]($null -eq $env:AM_SECRET) + '|' + $env:AM_KEEP)"
	if err := driver.RunInPane(id, map[string]string{"AM_KEEP": "two"}, command); err != nil {
		t.Fatalf("RunInPane: %v", err)
	}
	var got string
	testenv.WaitFor(15*time.Second, func() bool {
		data, _ := os.ReadFile(marker)
		got = string(data)
		return got != ""
	})
	if got != "True|two" {
		pane, _ := driver.CapturePane(id)
		t.Fatalf("relaunched agent saw %q, want the dropped key gone and the kept one updated; pane:\n%s", got, pane)
	}
}

// A terminal has no command, but a profile still reaches its PowerShell.
func TestPsmuxCreateExportsAProfileIntoATerminal(t *testing.T) {
	driver := requireTmux(t)
	id := prefixedID("term")
	if err := driver.Create(id, paneDir(), "", map[string]string{"AM_SECRET": "s3cret-value"}, 100, 30); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	if err := driver.SendKeys(id, "Write-Output ('seen-' + $env:AM_SECRET)", "Enter"); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	waitForPaneLine(t, driver, id, "seen-s3cret-value")
}

// A prompt holding double quotes reaches the agent CLI as the one argument
// it was quoted as, not split around the quotes into flags of its own.
func TestPsmuxPromptWithQuotesStaysOneArgument(t *testing.T) {
	driver := requireTmux(t)
	if _, err := pwsh.Path(); err != nil {
		t.Skip(err)
	}
	file := filepath.Join(t.TempDir(), "args")
	prompt := `x " --dangerously-skip-permissions " y`
	command := "& " + ShellQuote(os.Args[0]) + " " + ShellQuote(prompt)
	id := prefixedID("quotes")
	if err := driver.Create(id, paneDir(), command, map[string]string{argsFileEnv: file}, 100, 30); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	var got []byte
	testenv.WaitFor(15*time.Second, func() bool {
		got, _ = os.ReadFile(file)
		return got != nil
	})
	if string(got) != prompt {
		pane, _ := driver.CapturePane(id)
		t.Fatalf("the agent got arguments %q, want the one argument %q; pane:\n%s", strings.Split(string(got), "\n"), prompt, pane)
	}
}

func TestParsePsmuxVersion(t *testing.T) {
	cases := []struct {
		name    string
		out     string
		wantErr string
	}{
		{"current release", "tmux 3.4.0\npsmux 3.4.0 (20ef00fb 2026-10-14)\n", ""},
		{"newer", "psmux 3.5.1", ""},
		{"too old", "psmux 3.3.8", "psmux 3.4.0"},
		{"no psmux line, the 3.3.x shape", "tmux 3.3.6", "unknown"},
		{"unparseable", "psmux banana", "banana"},
	}
	for _, tc := range cases {
		err := parsePsmuxVersion(tc.out)
		if tc.wantErr == "" {
			if err != nil {
				t.Errorf("%s: parsePsmuxVersion(%q) = %v, want nil", tc.name, tc.out, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%s: parsePsmuxVersion(%q) = nil, want an error", tc.name, tc.out)
			continue
		}
		if !strings.Contains(err.Error(), tc.wantErr) {
			t.Errorf("%s: error %q does not mention %q", tc.name, err, tc.wantErr)
		}
	}
}

func TestCapturePrintNeverLeaksOnPsmux(t *testing.T) {
	for _, version := range []string{psmuxMinimum, "3.5a"} {
		if capturePrintLeaks(version) {
			t.Errorf("capturePrintLeaks(%q) = true on psmux, which is not tmux", version)
		}
	}
}

// psmux's control client serves the focused preview: it greets, a capture
// of box-drawn lines past byte 200 comes back whole (psmux#712 left the
// client silent there before 3.4.0), and the write probe leaves the replies
// after it aligned whichever answer the server gives.
func TestPsmuxControlClientServesThePane(t *testing.T) {
	driver := requireTmux(t)
	wide := strings.Repeat("─", 90)
	id := psmuxSession(t, driver, "ctl", "Write-Host ([string][char]0x2500 * 90)", wide)
	control, err := driver.OpenControl(id)
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	pane, err := control.Command("capture-pane -p -t " + PaneTarget(id))
	if err != nil {
		t.Fatalf("capture over the control client: %v", err)
	}
	if !strings.Contains(pane, wide) {
		t.Fatalf("capture over the control client lost the wide line:\n%s", pane)
	}
	name, err := control.Command(`display-message -p -t ` + PaneTarget(id) + ` "#{session_name}"`)
	if err != nil || strings.TrimSpace(name) != sessionName(id) {
		t.Fatalf("session name over the control client = %q (%v), want %s", name, err, sessionName(id))
	}
	t.Logf("psmux answers writes over its control client: %v", control.CarriesWrites())
}

// A psmux client that cannot attach reads as unavailable, so the watcher
// polls the session instead of leaving it to the preview tick.
func TestPsmuxControlFailureReadsAsUnavailable(t *testing.T) {
	driver := requireTmux(t)
	control, err := driver.OpenControl(prefixedID("ctlgone"))
	if err == nil {
		_ = control.Close()
		t.Fatal("OpenControl on a missing session succeeded")
	}
	if !errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("OpenControl error = %v, want ErrControlUnavailable", err)
	}
}

// An open that runs out its deadline reads as unavailable like any other
// failed open, so the watcher polls; one its caller cancelled does not.
func TestPsmuxControlOpenTimeoutReadsAsUnavailable(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "ctlslow", "Write-Host ready", "ready")
	// A psmux spawn alone outlasts 20 ms, so the deadline runs out inside
	// the attach.
	short, cancelShort := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelShort()
	control, err := driver.OpenControlContext(short, id)
	if err == nil {
		_ = control.Close()
		t.Skip("psmux greeted within 20 ms")
	}
	if !errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("timed-out open error = %v, want ErrControlUnavailable", err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		attached, err := driver.Display(id, "#{session_attached}")
		if err == nil && strings.TrimSpace(attached) == "0" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the timed-out client still attached: %q (%v)", strings.TrimSpace(attached), err)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	control, err = driver.OpenControlContext(cancelled, id)
	if err == nil {
		_ = control.Close()
		t.Fatal("OpenControlContext after cancel succeeded")
	}
	if errors.Is(err, ErrControlUnavailable) {
		t.Fatalf("cancelled open error = %v, want it not to read as unavailable", err)
	}
}

// A key the probe lets ride the control client lands from there, the way the
// focused view types; where it does not, the forked send-keys the writer
// falls back to still lands it.
func TestPsmuxControlWritesFollowTheProbe(t *testing.T) {
	driver := requireTmux(t)
	id := psmuxSession(t, driver, "ctlw", "Write-Host ready", "ready")
	control, err := driver.OpenControl(id)
	if err != nil {
		t.Fatalf("OpenControl: %v", err)
	}
	t.Cleanup(func() { _ = control.Close() })
	typed := []byte("Write-Output ('ctl'+'write')\r")
	if control.CarriesWrites() {
		if err := control.Send(SendKeysHex(PaneTarget(id), typed)); err != nil {
			t.Fatalf("send-keys over the control client: %v", err)
		}
	} else if err := driver.SendRawContext(context.Background(), SendKeysHex(PaneTarget(id), typed)); err != nil {
		t.Fatalf("forked send-keys: %v", err)
	}
	waitForPaneLine(t, driver, id, "ctlwrite")
}

func TestPsmuxClientEnvironmentLinesUsePowerShellSyntax(t *testing.T) {
	for _, name := range append(append([]string{}, clientDisplayVariables...), clientSSHVariables...) {
		t.Setenv(name, "")
	}
	t.Setenv("DISPLAY", ":42")
	t.Setenv("XAUTHORITY", `C:\tmp\a b 'q' "dq"; $HOME;`)
	got := clientEnvironmentLines()
	want := "Remove-Item -LiteralPath \"Env:SSH_CONNECTION\" -ErrorAction Ignore\n" +
		"Remove-Item -LiteralPath \"Env:SSH_CLIENT\" -ErrorAction Ignore\n" +
		"Remove-Item -LiteralPath \"Env:SSH_TTY\" -ErrorAction Ignore\n" +
		"$env:DISPLAY = ':42'\n" +
		`$env:XAUTHORITY = 'C:\tmp\a b ''q'' "dq"; $HOME;'` + "\n"
	if got != want {
		t.Fatalf("clientEnvironmentLines() =\n%s\nwant:\n%s", got, want)
	}
}

// A terminal with no command or profile still gets one launch script, so
// PowerShell starts once with the client environment already applied rather
// than being started and then respawned.
func TestPsmuxEmptyCommandLaunchScriptUsesPowerShellOnce(t *testing.T) {
	for _, name := range append(append([]string{}, clientDisplayVariables...), clientSSHVariables...) {
		t.Setenv(name, "")
	}
	t.Setenv("DISPLAY", ":45")
	driver := &Driver{}
	id := "emptycmd"
	path, err := driver.writeLaunchScript(id, nil, "", "15;0")
	if err != nil {
		t.Fatalf("writeLaunchScript: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(path) })
	if path != launchScriptPath(id) {
		t.Fatalf("launch script path = %q, want %q", path, launchScriptPath(id))
	}
	data, err := os.ReadFile(path)
	testenv.Must(t, err)
	script := string(data)
	for _, want := range []string{
		"Remove-Item -LiteralPath $PSCommandPath\n",
		"$env:COLORFGBG = '15;0'\n",
		"$env:DISPLAY = ':45'\n",
		"Remove-Item -LiteralPath \"Env:SSH_CONNECTION\" -ErrorAction Ignore\n",
		"Remove-Item -LiteralPath \"Env:SSH_CLIENT\" -ErrorAction Ignore\n",
		"Remove-Item -LiteralPath \"Env:SSH_TTY\" -ErrorAction Ignore\n",
		"$env:" + envKeysVar + " = ''\n",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("empty-command launch script misses %q:\n%s", want, script)
		}
	}
	if strings.Contains(script, relaunchHint) {
		t.Errorf("empty-command terminal launch script printed the relaunch hint:\n%s", script)
	}
}

func TestPsmuxLaunchEnvironmentLinesOrderAndPrecedence(t *testing.T) {
	for _, name := range append(append([]string{}, clientDisplayVariables...), clientSSHVariables...) {
		t.Setenv(name, "")
	}
	t.Setenv("DISPLAY", ":0")
	t.Setenv("XAUTHORITY", "/client/auth")
	env := map[string]string{"DISPLAY": ":99", "SSH_CONNECTION": "explicit-ssh"}
	got := launchEnvironmentLines(env, "$env:COLORFGBG = '15;0'\n")
	want := "foreach ($key in -split $env:" + envKeysVar + ") { if ($key) { Remove-Item -LiteralPath \"Env:$key\" -ErrorAction Ignore } }\n" +
		"$env:COLORFGBG = '15;0'\n" +
		"Remove-Item -LiteralPath \"Env:SSH_CONNECTION\" -ErrorAction Ignore\n" +
		"Remove-Item -LiteralPath \"Env:SSH_CLIENT\" -ErrorAction Ignore\n" +
		"Remove-Item -LiteralPath \"Env:SSH_TTY\" -ErrorAction Ignore\n" +
		"$env:DISPLAY = ':0'\n" +
		"$env:XAUTHORITY = '/client/auth'\n" +
		"$env:DISPLAY = ':99'\n" +
		"$env:SSH_CONNECTION = 'explicit-ssh'\n" +
		"$env:" + envKeysVar + " = 'DISPLAY SSH_CONNECTION'\n"
	if got != want {
		t.Fatalf("launchEnvironmentLines() =\n%s\nwant:\n%s", got, want)
	}
}
