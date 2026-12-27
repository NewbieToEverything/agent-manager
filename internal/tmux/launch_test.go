package tmux

import (
	"github.com/YoanWai/agent-manager/internal/testenv"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Create used to type the launch line with send-keys, which silently
// truncates around 1024 bytes and left long first prompts as a broken
// shell command. paste-buffer must deliver the full line.
func TestCreateDeliversLongCommand(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := requireTmux(t)
	id := "long" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	marker := "/tmp/am-long-" + id
	t.Cleanup(func() { os.Remove(marker) })

	payload := strings.Repeat("x", 1500)
	command := "printf '%s' '" + payload + "' > " + marker
	if len(command) < 1024 {
		t.Fatalf("test command must exceed the old 1024-byte send-keys limit, got %d", len(command))
	}
	if err := driver.Create(id, paneDir(), command, nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	if testenv.WaitFor(3*time.Second, func() bool {
		data, err := os.ReadFile(marker)
		return err == nil && string(data) == payload
	}) {
		return
	}
	pane, _ := driver.CapturePane(id)
	got, _ := os.ReadFile(marker)
	t.Fatalf("long launch command truncated or failed; wrote %d bytes, want %d; pane:\n%s", len(got), len(payload), pane)
}

// An agent that auto-detects its palette asks the terminal for its
// foreground and background with OSC 10 and 11. Nothing answers that on this
// server — the only client is in control mode and has no tty — unless the
// pane carries explicit colors of its own, which is what the pane theme sets.
func TestCreateAnswersColorQueries(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := requireTmux(t)
	// tmux below 3.2 answers no colour query; the pane's COLORFGBG carries
	// the same pair there (TestCreateExportsColorFgBg).
	requireTmuxAtLeast(t, 3, 2)
	t.Cleanup(func() { clearPaneTheme(t) })
	driver.PublishPaneTheme(PaneTheme{Foreground: "#cdd6f4", Background: "#1e1e2e", ColorFgBg: "15;0"})

	id := "osc" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	reply := t.TempDir() + "/reply"
	// tmux delivers the answer on the pane's input, so the query and the
	// read both happen inside the pane. Raw mode keeps the line discipline
	// from holding a reply that ends in ST rather than a newline.
	command := "stty raw; printf '\\033]10;?\\033\\\\\\033]11;?\\033\\\\'; cat > " + reply
	if err := driver.Create(id, paneDir(), command, nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	got := waitForFile(t, driver, id, reply)
	// tmux 3.2 answers with 8-bit channels, 3.3 and later with 16-bit ones.
	for _, want := range []*regexp.Regexp{
		regexp.MustCompile(`\]10;rgb:(cd|cdcd)/(d6|d6d6)/(f4|f4f4)`),
		regexp.MustCompile(`\]11;rgb:(1e|1e1e)/(1e|1e1e)/(2e|2e2e)`),
	} {
		if !want.MatchString(got) {
			t.Fatalf("OSC 10/11 replies = %q, want one matching %s", got, want)
		}
	}
}

// An agent reading the 16 standard colors asks with OSC 4. tmux answers a
// color pane-colours declares and stays silent on the rest, before the
// device attributes reply the pane asks for last.
func TestCreateAnswersPaletteQueries(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := requireTmux(t)
	requireTmuxAtLeast(t, 3, 3)
	t.Cleanup(func() { clearPaneTheme(t) })
	driver.PublishPaneTheme(PaneTheme{
		Foreground: "#cdd6f4", Background: "#1e1e2e", ColorFgBg: "15;0",
		Palette: hostPalette(map[int]string{1: "#cc241d", 4: "#458588"}),
	})

	id := "osc4" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	reply := t.TempDir() + "/reply"
	command := "stty raw; printf '\\033]4;1;?\\a\\033]4;2;?\\a\\033]4;4;?\\a\\033[c'; cat > " + reply
	if err := driver.Create(id, paneDir(), command, nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	got := waitForReply(t, driver, id, reply, deviceAttributesReply)
	// tmux 3.6 and later name the color in its answer, 3.3 to 3.5 leave it out.
	want := regexp.MustCompile(`^\x1b\]4;(1;)?rgb:cccc/2424/1d1d(\x07|\x1b\\)\x1b\]4;(4;)?rgb:4545/8585/8888(\x07|\x1b\\)\x1b\[\?[0-9;]*c$`)
	if !want.MatchString(got) {
		t.Fatalf("OSC 4 replies = %q, want one matching %s", got, want)
	}
}

// deviceAttributesReply is the answer to the "\e[c" a pane sends last, so
// a reply file that ends in it holds every answer before it. A bare "c"
// suffix would also match a read cut inside "rgb:cccc".
var deviceAttributesReply = regexp.MustCompile(`\x1b\[\?[0-9;]*c$`)

// waitForReply waits for the pane to have written path up to a match of end.
func waitForReply(t *testing.T, driver *Driver, id, path string, end *regexp.Regexp) string {
	t.Helper()
	var data []byte
	if testenv.WaitFor(3*time.Second, func() bool {
		var err error
		data, err = os.ReadFile(path)
		return err == nil && end.Match(data)
	}) {
		return string(data)
	}
	data, _ = os.ReadFile(path)
	pane, _ := driver.CapturePane(id)
	t.Fatalf("pane wrote %q to %s, want it to end in a match of %s; pane:\n%s", data, path, end, pane)
	return ""
}

// requireTmuxAtLeast skips a test below the tmux version its feature needs.
func requireTmuxAtLeast(t *testing.T, major, minor int) {
	t.Helper()
	out, err := tmuxCmd("-V").Output()
	if err != nil {
		t.Fatalf("tmux -V: %v", err)
	}
	match := regexp.MustCompile(`(\d+)\.(\d+)`).FindStringSubmatch(string(out))
	if match == nil {
		t.Fatalf("tmux -V = %q, want a version", strings.TrimSpace(string(out)))
	}
	gotMajor, _ := strconv.Atoi(match[1])
	gotMinor, _ := strconv.Atoi(match[2])
	if gotMajor < major || (gotMajor == major && gotMinor < minor) {
		t.Skipf("%s is below tmux %d.%d", strings.TrimSpace(string(out)), major, minor)
	}
}

// COLORFGBG is the fallback for agents that read the environment instead of
// querying, and nothing in a pane's environment carries it otherwise.
func TestCreateExportsColorFgBg(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := requireTmux(t)
	t.Cleanup(func() { clearPaneTheme(t) })
	driver.PublishPaneTheme(PaneTheme{Foreground: "#cdd6f4", Background: "#1e1e2e", ColorFgBg: "15;0"})

	id := "fgbg" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	marker := t.TempDir() + "/env"
	if err := driver.Create(id, paneDir(), "printenv COLORFGBG > "+marker, nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })

	if got := strings.TrimSpace(waitForFile(t, driver, id, marker)); got != "15;0" {
		t.Fatalf("COLORFGBG in pane = %q, want %q", got, "15;0")
	}
}

// The session environment has to outlive the launch command. Quitting the
// agent drops the pane onto the shell the script execs, and an agent
// started again from that shell belongs to this managed session only if it
// inherits these values: the rename subcommand and the MCP server both
// identify the session by AGENT_MANAGER_SESSION_ID alone.
func TestCreateExportsSessionEnvIntoTheShell(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := requireTmux(t)
	id := "senv" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	fixture := t.TempDir()
	marker := fixture + "/env"
	shell := fixture + "/shell"
	testenv.Must(t, os.WriteFile(shell, []byte("#!/bin/sh\nPS1='am-shell-ready> ' exec /bin/sh -i\n"), 0o700))
	t.Setenv("SHELL", shell)
	env := map[string]string{
		"AGENT_MANAGER_SESSION_ID":  "abc123",
		"AGENT_MANAGER_STATUS_FILE": "/tmp/status-abc123",
	}
	// A launch command that returns at once stands in for the user quitting
	// the agent back to the pane's shell.
	if err := driver.Create(id, paneDir(), "printf 'agent ran\\n'", env, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	waitForPane(t, driver, id, "am-shell-ready>")

	// Written whole and moved into place, so the read cannot land between
	// the two values.
	report := `printf '%s %s\n' "$AGENT_MANAGER_SESSION_ID" "$AGENT_MANAGER_STATUS_FILE" > ` +
		marker + `.part && mv ` + marker + `.part ` + marker
	if err := driver.SendKeys(id, report, "Enter"); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	got := strings.Fields(waitForFile(t, driver, id, marker))
	want := []string{"abc123", "/tmp/status-abc123"}
	if !slices.Equal(got, want) {
		t.Fatalf("environment left to the shell = %v, want %v", got, want)
	}
}

// Inside a session the user's own value is the one its launch carried, even
// where the launch added to it. A profile's value belongs to the session.
func TestUserEnvInsideASessionIsWhatItsLaunchCarried(t *testing.T) {
	t.Setenv("AM_THEIRS", "theirs")
	t.Setenv("AM_PROFILES", "also theirs")
	env := map[string]string{"AM_PROFILES": "the profile's"}
	for _, name := range []string{"AM_THEIRS", "AM_PROFILES", "AM_NOBODYS"} {
		CarryUserEnv(env, name)
	}
	if env["AM_THEIRS"] != "theirs" || env["AM_PROFILES"] != "the profile's" || len(env) != 3 {
		t.Fatalf("the launch exports %v, want the user's value where the profile has none", env)
	}
	env["AM_THEIRS"] += " and more"
	for name, value := range env {
		t.Setenv(name, value)
	}
	t.Setenv(envKeysVar, strings.Join(sortedKeys(env), " "))
	t.Setenv("AM_UNTOUCHED", "from the server")
	for name, want := range map[string]string{"AM_THEIRS": "theirs", "AM_PROFILES": "", "AM_UNTOUCHED": "from the server"} {
		if got := UserEnv(name); got != want {
			t.Errorf("UserEnv(%s) = %q, want %q", name, got, want)
		}
	}
}

// The pane is where the user is looking when the agent exits, so the way
// back to a wired agent is named there.
func TestCreateNamesTheWayBackWhenTheAgentExits(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	driver := requireTmux(t)
	id := "hint" + strings.ReplaceAll(time.Now().Format("150405.000000"), ".", "")
	if err := driver.Create(id, paneDir(), "printf 'agent ran\\n'", nil, 0, 0); err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	waitForPane(t, driver, id, relaunchHint)
}

func TestCreateExecutesLaunchScriptAsPaneRoot(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	stub := filepath.Join(dir, "tmux")
	testenv.Must(t, os.WriteFile(stub, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" >> "+ShellQuote(calls)+"\n"), 0o700))
	driver := &Driver{bin: stub, socket: testSocket}
	id := "launch-root"
	t.Cleanup(func() { _ = os.Remove(launchScriptPath(id)) })
	testenv.Must(t, driver.Create(id, dir, "cat", nil, 80, 24))
	args, err := os.ReadFile(calls)
	testenv.Must(t, err)
	lines := strings.Split(strings.TrimRight(string(args), "\n"), "\n")
	for i, arg := range lines {
		if arg == launchScriptPath(id) {
			if i == 0 {
				t.Fatal("launch script path has no interpreter before it")
			}
			sh := lines[i-1]
			if !filepath.IsAbs(sh) || filepath.Base(sh) != "sh" {
				t.Fatalf("launch interpreter = %q followed by %q, want absolute sh as a separate argv word", sh, arg)
			}
			for _, line := range lines {
				if strings.HasPrefix(line, "exec ") {
					t.Fatalf("launch leaves a shell wrapper above the pane script: %q", line)
				}
			}
			return
		}
	}
	t.Fatal("launch command absent")
}
