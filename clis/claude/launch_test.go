package claude

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// hookScript is the script a hook command runs: the command itself, or on
// Windows the PowerShell its -EncodedCommand carries.
func hookScript(t *testing.T, command string) string {
	t.Helper()
	if runtime.GOOS != "windows" {
		return command
	}
	encoded, ok := strings.CutPrefix(command, "powershell.exe -NoProfile -NonInteractive -EncodedCommand ")
	if !ok {
		t.Fatalf("hook command %q does not run an encoded PowerShell script", command)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || len(raw)%2 != 0 {
		t.Fatalf("hook command %q carries no UTF-16LE base64: %v", command, err)
	}
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(raw[2*i:])
	}
	return string(utf16.Decode(units))
}

// stateWrite is the part of a hook script that writes state.
func stateWrite(state string) string {
	if runtime.GOOS == "windows" {
		return "'" + state + "')"
	}
	return "printf " + state
}

func launchOf(manager *hooks.Manager, id, launch string) sessionreport.Target {
	return sessionreport.Target{
		HooksDir: manager.Dir(), SettingsFile: manager.SettingsFile(id), StatusFile: manager.StatusFile(id),
		SessionID: id, Launch: launch,
	}
}

func decodeWrittenSettings(t *testing.T, target sessionreport.Target, trackCommand string, parsed any) {
	t.Helper()
	if err := writeSettings(target, trackCommand); err != nil {
		t.Fatalf("writeSettings: %v", err)
	}
	raw, err := os.ReadFile(target.SettingsFile)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	if err := json.Unmarshal(raw, parsed); err != nil {
		t.Fatalf("settings is not valid JSON: %v", err)
	}
}

func TestWriteSettingsWritesValidHookJSON(t *testing.T) {
	var parsed struct {
		Hooks map[string][]struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Type    string `json:"type"`
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	decodeWrittenSettings(t, launchOf(hooks.NewManager(t.TempDir()), "abcd1234", "0"), "", &parsed)
	events := []string{"UserPromptSubmit", "PreToolUse", "PostToolUse", "PermissionRequest", "Notification", "Stop", "StopFailure", "SessionStart", "SessionEnd"}
	if len(parsed.Hooks) != len(events) {
		t.Fatalf("hooks has %d events, want %d: %v", len(parsed.Hooks), len(events), parsed.Hooks)
	}
	target := `"$` + hooks.EnvStatusFile + `"`
	if runtime.GOOS == "windows" {
		target = `$env:` + hooks.EnvStatusFile
	}
	for _, event := range events {
		matchers, ok := parsed.Hooks[event]
		if !ok {
			t.Fatalf("event %s missing from settings", event)
		}
		for _, matcher := range matchers {
			for _, hook := range matcher.Hooks {
				if hook.Type != "command" {
					t.Fatalf("event %s hook type = %q, want command", event, hook.Type)
				}
				if !strings.Contains(hookScript(t, hook.Command), target) {
					t.Fatalf("event %s command does not write the status file: %q", event, hook.Command)
				}
			}
		}
	}
	for _, event := range []string{"PreToolUse", "PostToolUse"} {
		if got := parsed.Hooks[event][0].Matcher; got != "*" {
			t.Fatalf("%s matcher = %q, want *", event, got)
		}
	}
	notification := parsed.Hooks["Notification"][0]
	if notification.Matcher != blockingNotifications {
		t.Fatalf("Notification matcher = %q, want %q", notification.Matcher, blockingNotifications)
	}
	// the idle reminder, auth success and background agents finishing all
	// arrive as Notification too, and the matcher is what keeps them out
	for _, unwanted := range []string{"idle_prompt", "auth_success", "agent_completed"} {
		if strings.Contains(notification.Matcher, unwanted) {
			t.Fatalf("Notification matcher %q subscribes to %s", notification.Matcher, unwanted)
		}
	}
	if command := hookScript(t, notification.Hooks[0].Command); !strings.Contains(command, stateWrite(status.Waiting)) || strings.Contains(command, "grep") {
		t.Fatalf("Notification command = %q, want a plain %s write", command, status.Waiting)
	}
	if got := parsed.Hooks["SessionStart"][0].Matcher; got != "startup|resume|clear" {
		t.Fatalf("SessionStart matcher = %q, want startup|resume|clear", got)
	}
	stopFailure := parsed.Hooks["StopFailure"][0]
	if stopFailure.Matcher != "" {
		t.Fatalf("StopFailure matcher = %q, want every error type", stopFailure.Matcher)
	}
	if command := hookScript(t, stopFailure.Hooks[0].Command); !strings.Contains(command, stateWrite(status.Errored)) {
		t.Fatalf("StopFailure command = %q, want a plain %s write", command, status.Errored)
	}
	// A prompt a hook of the user's blocks fires nothing after this one, so
	// it must not claim the turn is running.
	if command := hookScript(t, parsed.Hooks["UserPromptSubmit"][0].Hooks[0].Command); !strings.Contains(command, stateWrite(hooks.Submitted)) {
		t.Fatalf("UserPromptSubmit command = %q, want a plain %s write", command, hooks.Submitted)
	}
}

// /background reruns a conversation under Claude Code's daemon, whose environment is another session's.
func TestWriteSettingsCarriesTheSessionIdentity(t *testing.T) {
	manager := hooks.NewManager(t.TempDir())
	for _, id := range []string{"aaaa1111", "bbbb2222"} {
		var parsed struct {
			Env map[string]string `json:"env"`
		}
		decodeWrittenSettings(t, launchOf(manager, id, "1700000000000000000"), "", &parsed)
		want := map[string]string{hooks.EnvSessionID: id, hooks.EnvLaunch: "1700000000000000000", hooks.EnvStatusFile: manager.StatusFile(id)}
		if len(parsed.Env) != len(want) || parsed.Env[hooks.EnvSessionID] != want[hooks.EnvSessionID] ||
			parsed.Env[hooks.EnvLaunch] != want[hooks.EnvLaunch] || parsed.Env[hooks.EnvStatusFile] != want[hooks.EnvStatusFile] {
			t.Fatalf("settings env for %s = %v, want %v", id, parsed.Env, want)
		}
	}
}

// Every way a conversation starts reports it, /branch and /resume included,
// while the status write keeps its narrower matcher.
func TestWriteSettingsReportsEveryConversationStart(t *testing.T) {
	var parsed settingsFile
	decodeWrittenSettings(t, launchOf(hooks.NewManager(t.TempDir()), "abcd1234", "0"), "'/bin/am' track-conversation --tool claude --key session_id", &parsed)
	starts := parsed.Hooks["SessionStart"]
	if len(starts) != 2 {
		t.Fatalf("SessionStart entries = %+v, want the status write and the report", starts)
	}
	if starts[0].Matcher != "startup|resume|clear" || starts[0].Hooks[0].Command != statusCommand(status.Idle) {
		t.Fatalf("status entry = %+v", starts[0])
	}
	report := starts[1]
	if report.Matcher != "" || len(report.Hooks) != 1 || report.Hooks[0].Command != "'/bin/am' track-conversation --tool claude --key session_id" {
		t.Fatalf("report entry = %+v, want the track command with no matcher", report)
	}
}

func TestWriteSettingsIdempotent(t *testing.T) {
	target := launchOf(hooks.NewManager(t.TempDir()), "abcd1234", "0")
	if err := writeSettings(target, "track"); err != nil {
		t.Fatalf("first writeSettings: %v", err)
	}
	info, err := os.Stat(target.SettingsFile)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if err := writeSettings(target, "track"); err != nil {
		t.Fatalf("second writeSettings: %v", err)
	}
	if files, err := os.ReadDir(target.HooksDir); err != nil || len(files) != 1 {
		t.Fatalf("two writes left %v, %v; want the one settings file", files, err)
	}
	again, err := os.Stat(target.SettingsFile)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if !info.ModTime().Equal(again.ModTime()) {
		t.Fatal("unchanged settings should not be rewritten")
	}
}

func TestAddHooksReportsConversationsOnlyWhenTheLaunchTracksThem(t *testing.T) {
	for _, tracks := range []bool{true, false} {
		target := clitest.Target(t)
		target.Tracks = tracks
		command, err := addHooks(target, "claude --resume x")
		testenv.Must(t, err)
		if want := "claude --resume x --settings " + tmux.ShellQuote(target.SettingsFile); command != want {
			t.Fatalf("command = %q, want %q", command, want)
		}
		raw, err := os.ReadFile(target.SettingsFile)
		testenv.Must(t, err)
		if got := strings.Contains(string(raw), " track-conversation --tool acme --key session_id --source source"); got != tracks {
			t.Fatalf("a launch that tracks = %v: settings report the conversation = %v:\n%s", tracks, got, raw)
		}
	}
}

// Claude Code ends a failed turn with StopFailure instead of Stop, and the
// prompt already wrote working. Every error type, a new one included, has
// to leave errored behind or the session stays working.
func TestStopFailureWritesErroredForEveryErrorType(t *testing.T) {
	manager := hooks.NewManager(t.TempDir())
	var parsed settingsFile
	decodeWrittenSettings(t, launchOf(manager, "fail1234", "0"), "", &parsed)
	for _, errorType := range []string{"authentication_failed", "billing_error", "rate_limit", "server_error", "max_output_tokens", "unknown", "some_future_error"} {
		t.Run(errorType, func(t *testing.T) {
			var commands []string
			for _, matcher := range parsed.Hooks["StopFailure"] {
				// Claude Code reads an empty or "*" matcher as every value and anything else as a regex
				if matcher.Matcher != "" && matcher.Matcher != "*" && !regexp.MustCompile("^(?:"+matcher.Matcher+")$").MatchString(errorType) {
					continue
				}
				for _, hook := range matcher.Hooks {
					commands = append(commands, hook.Command)
				}
			}
			if len(commands) != 1 {
				t.Fatalf("StopFailure %s runs %d hooks, want 1", errorType, len(commands))
			}
			if !strings.Contains(hookScript(t, commands[0]), stateWrite(status.Errored)) {
				t.Fatalf("StopFailure %s command = %q, want an %s write", errorType, commands[0], status.Errored)
			}
			if runtime.GOOS == "windows" {
				return
			}
			statusFile := manager.StatusFile("fail1234")
			if err := os.WriteFile(statusFile, []byte(status.Working), 0o644); err != nil {
				t.Fatalf("seed working: %v", err)
			}
			cmd := exec.Command("sh", "-c", commands[0])
			cmd.Env = append(os.Environ(), hooks.EnvStatusFile+"="+statusFile)
			cmd.Stdin = strings.NewReader(`{"hook_event_name":"StopFailure","error":"` + errorType + `"}`)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("run StopFailure hook: %v: %s", err, out)
			}
			if got, ok := manager.Read("fail1234"); !ok || got.State != status.Errored {
				t.Fatalf("status after StopFailure %s = %q, %v, want %s", errorType, got.State, ok, status.Errored)
			}
		})
	}
}

// A background agent keeps using tools while a dialog waits on the user, and
// the Notification that follows its own prompt does not name it. Its tool
// hooks leave a waiting alone unless that agent's own prompt raised it.
func TestBackgroundAgentToolUseLeavesAnotherDialogWaiting(t *testing.T) {
	manager := hooks.NewManager(t.TempDir())
	var parsed settingsFile
	decodeWrittenSettings(t, launchOf(manager, "agent123", "0"), "", &parsed)
	fire := func(event, agent string) {
		t.Helper()
		// the order Claude Code 2.1.353 writes, one line; a tool's own input
		// may hold or quote a field of the same name
		input := `{"session_id":"s",`
		if agent != "" {
			input += `"agent_id":"` + agent + `","agent_type":"general-purpose",`
		}
		input += `"hook_event_name":"` + event + `","tool_name":"mcp__crm__update","tool_input":{"agent_id":"record-7","note":"{\"agent_id\":\"x\"}"}}`
		command := parsed.Hooks[event][0].Hooks[0].Command
		cmd := exec.Command("sh", "-c", command)
		if runtime.GOOS == "windows" {
			args := strings.Fields(command)
			cmd = exec.Command(args[0], args[1:]...)
		}
		cmd.Env = append(os.Environ(), hooks.EnvStatusFile+"="+manager.StatusFile("agent123"))
		cmd.Stdin = strings.NewReader(input)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("run %s hook: %v: %s", event, err, out)
		}
	}
	expect := func(step, want string) {
		t.Helper()
		if got, ok := manager.Read("agent123"); !ok || got.State != want {
			t.Fatalf("%s: status = %q, %v, want %s", step, got.State, ok, want)
		}
	}
	fire("PermissionRequest", "")
	fire("PreToolUse", "a1")
	expect("an agent's tool use behind the main agent's question", status.Waiting)
	fire("PostToolUse", "")
	expect("the main agent's tool use once it was answered", status.Working)

	fire("PermissionRequest", "a1")
	fire("Notification", "")
	fire("PostToolUse", "a2")
	expect("another agent's tool use behind a1's prompt", status.Waiting)
	fire("PostToolUse", "a1")
	expect("a1's tool use once its prompt was answered", status.Working)

	fire("Notification", "")
	expect("a notice with no hook before it", status.Waiting)
	fire("PostToolUse", "")
	expect("the main agent's tool use after that notice", status.Working)
}
