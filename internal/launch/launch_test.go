package launch

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/clis"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

func TestMain(m *testing.M) {
	tmux.ConfigFile = os.DevNull
	os.Exit(m.Run())
}

func shippedAdapter(t *testing.T, name string) config.Adapter {
	t.Helper()
	cfg, err := clis.Default()
	testenv.Must(t, err)
	return cfg.CLIs[name].Adapter
}

func TestPromptInjectsDirectiveOnlyForAutoNamedWithPrompt(t *testing.T) {
	withDirective := Prompt("", "build the api", true)
	if !strings.HasPrefix(withDirective, RenameDirective+"\n\n") || !strings.HasSuffix(withDirective, "build the api") {
		t.Fatalf("auto-named prompt should carry the directive, got %q", withDirective)
	}
	named := Prompt("", "build the api", false)
	if !strings.HasPrefix(named, RenameAvailableNote+"\n\n") || !strings.HasSuffix(named, "build the api") {
		t.Fatalf("custom-named prompt should note rename is optional later, got %q", named)
	}
	if strings.Contains(named, "Run rename only this once") || strings.HasPrefix(named, RenameDirective) {
		t.Fatalf("custom-named prompt must not force a rename, got %q", named)
	}
	if got := Prompt("", "", true); got != "" {
		t.Fatalf("promptless session should stay clean, got %q", got)
	}
	if got := Prompt("", "/compact keep the api notes", true); got != "/compact keep the api notes" {
		t.Fatalf("slash-command prompt should stay clean, got %q", got)
	}
	if got := Prompt("", "/compact keep the api notes", false); got != "/compact keep the api notes" {
		t.Fatalf("named slash-command prompt should stay clean, got %q", got)
	}
}

func TestWithPromptComposesPerToolStyle(t *testing.T) {
	flagged := config.CLI{Command: "opencode", PromptFlag: "--prompt"}
	if got := WithPrompt(flagged, flagged.Command, "do it"); got != "opencode --prompt 'do it'" {
		t.Fatalf("flagged compose = %q", got)
	}
	bare := config.CLI{Command: "cat"}
	if got := WithPrompt(bare, bare.Command, "do it"); got != "cat 'do it'" {
		t.Fatalf("bare compose = %q", got)
	}
	if got := WithPrompt(bare, bare.Command, ""); got != "cat" {
		t.Fatalf("empty prompt should leave the command untouched, got %q", got)
	}
	sent := config.CLI{Command: "hermes --cli", PromptMode: "send"}
	if got := WithPrompt(sent, sent.Command, "do it"); got != sent.Command {
		t.Fatalf("send-mode prompt changed launch command to %q", got)
	}
}

func TestAssembleRoutesPromptAndDirective(t *testing.T) {
	flagged := config.CLI{Command: "claude", PromptFlag: "-p", SessionIDFlag: "--session-id", Adapter: shippedAdapter(t, "claude")}
	plan := Assemble(flagged, "build the api", true, true)
	if !strings.HasPrefix(plan.Command, "claude -p '"+RenameDirective) {
		t.Fatalf("auto-named flagged command = %q", plan.Command)
	}
	if plan.AgentSessionID == "" || !strings.Contains(plan.Command, "--session-id "+plan.AgentSessionID) {
		t.Fatalf("command should carry the chosen session id, got %q", plan.Command)
	}
	if len(plan.PendingInputs) != 0 {
		t.Fatalf("an embeddable directive needs no pending input, got %v", plan.PendingInputs)
	}

	deferred := Assemble(flagged, "/compact the notes", true, true)
	if len(deferred.PendingInputs) != 1 || deferred.PendingInputs[0] != DeferredRenameDirective {
		t.Fatalf("slash-command launch should defer the directive, got %v", deferred.PendingInputs)
	}

	sent := config.CLI{Command: "hermes", PromptMode: "send", Adapter: shippedAdapter(t, "hermes")}
	typed := Assemble(sent, "build the api", false, true)
	if typed.Command != "hermes" {
		t.Fatalf("send-mode command = %q", typed.Command)
	}
	if len(typed.PendingInputs) != 1 || !strings.HasSuffix(typed.PendingInputs[0], "build the api") {
		t.Fatalf("send-mode prompt should be typed in, got %v", typed.PendingInputs)
	}
	if typed.AgentSessionID != "" {
		t.Fatalf("a tool without a session-id flag must not get one, got %q", typed.AgentSessionID)
	}
}

func TestAssembleNotesCoordinationOnlyForToolsWithoutMCP(t *testing.T) {
	for _, mode := range []struct {
		proactive bool
		note      string
	}{
		{proactive: true, note: ProactiveCoordinationNote},
		{proactive: false, note: OnRequestCoordinationNote},
	} {
		noClient := config.CLI{Command: "pi", PromptFlag: "-p"}
		carried := Assemble(noClient, "build the api", false, mode.proactive)
		if !strings.Contains(carried.Command, mode.note) {
			t.Fatalf("a tool with no MCP client should be pointed at the subcommands, got %q", carried.Command)
		}
		if len(carried.PendingInputs) != 0 {
			t.Fatalf("a note the prompt carried needs no pending input, got %v", carried.PendingInputs)
		}

		withClient := config.CLI{Command: "claude", PromptFlag: "-p", Adapter: shippedAdapter(t, "claude")}
		if plan := Assemble(withClient, "build the api", false, mode.proactive); strings.Contains(plan.Command, mode.note) {
			t.Fatalf("a tool whose MCP tool descriptions say this already must not repeat it, got %q", plan.Command)
		}

		commandCode := Assemble(config.CLI{Command: "cmd", Adapter: shippedAdapter(t, "command-code")}, "build the api", false, mode.proactive)
		if strings.Contains(commandCode.Command, mode.note) {
			t.Fatalf("command-code registers MCP on spawn, so it must not get the subcommand note, got %q", commandCode.Command)
		}

		deferred := Assemble(noClient, "/compact the notes", true, mode.proactive)
		if len(deferred.PendingInputs) != 2 ||
			deferred.PendingInputs[0] != DeferredRenameDirective || deferred.PendingInputs[1] != mode.note {
			t.Fatalf("a launch needing both should queue them in reading order, got %v", deferred.PendingInputs)
		}

		promptless := Assemble(noClient, "", false, mode.proactive)
		if promptless.Command != noClient.Command {
			t.Fatalf("a promptless launch command should stay clean, got %q", promptless.Command)
		}
		if len(promptless.PendingInputs) != 1 || promptless.PendingInputs[0] != mode.note {
			t.Fatalf("a prompt that cannot carry the note should queue it, got %v", promptless.PendingInputs)
		}
	}
}

func TestReviveCommandResumesTheConversationItHeld(t *testing.T) {
	full := config.CLI{
		Command:           "claude",
		ReviveCommand:     "claude --continue",
		ResumeByIDCommand: "claude --resume {id}",
	}
	picker := full
	picker.ResumePickerCommand = "claude --resume"
	for _, tc := range []struct {
		name           string
		tool           config.CLI
		agentSessionID string
		want           string
	}{
		{"a captured id resumes that conversation", full, "abc-123", "claude --resume 'abc-123'"},
		{"no captured id falls back to the newest one", full, "", "claude --continue"},
		{"no captured id with a picker opens it", picker, "", "claude --resume"},
		{"a captured id wins over the picker", picker, "abc-123", "claude --resume 'abc-123'"},
		{"a tool with no revive of its own starts fresh", config.CLI{Command: "pi"}, "abc-123", "pi"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReviveCommand(tc.tool, tc.agentSessionID); got != tc.want {
				t.Fatalf("ReviveCommand = %q, want %q", got, tc.want)
			}
		})
	}
}

// A conversation id is read from the agent CLI's own store, so it is not
// ours to trust. Spliced raw it would need no quote to break out of: a
// semicolon ends the resume command and starts whatever follows.
func TestReviveCommandQuotesAnIDThatSpellsAnotherCommand(t *testing.T) {
	tool := config.CLI{ResumeByIDCommand: "codex resume {id}"}
	// A POSIX single-quoted string escapes a quote by closing, escaping and
	// reopening; a PowerShell one escapes it by doubling.
	closingQuote := `codex resume 'abc'\''; touch pwned; echo '\'''`
	if runtime.GOOS == "windows" {
		closingQuote = `codex resume 'abc''; touch pwned; echo '''`
	}
	for _, tc := range []struct{ name, id, want string }{
		{"a command after a semicolon", `abc; touch pwned`, `codex resume 'abc; touch pwned'`},
		{"an id closing the quote itself", `abc'; touch pwned; echo '`, closingQuote},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ReviveCommand(tool, tc.id); got != tc.want {
				t.Fatalf("ReviveCommand = %q, want %q", got, tc.want)
			}
		})
	}
}

// The quoting has to hold against a real shell, not just against a string
// comparison: the revive command reaches one through tmux.
func TestReviveCommandKeepsACapturedIDOutOfTheShell(t *testing.T) {
	// The fixture leans on POSIX echo printing its arguments on one line and
	// on touch; PowerShell's echo prints one argument per line.
	testenv.SkipPOSIXShell(t)
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	dir := t.TempDir()
	marker := filepath.Join(dir, "pwned")
	id := `abc; touch ` + marker

	command := ReviveCommand(config.CLI{ResumeByIDCommand: "echo resume {id}"}, id)
	driver, err := tmux.NewWithSocket("amrevivequote")
	if err != nil {
		t.Fatalf("driver: %v", err)
	}
	sessID := "revive-quote-probe"
	// Wide enough that the echoed id lands on one row, since a wrapped
	// capture would split the text the assertion looks for.
	if err := driver.Create(sessID, dir, command, map[string]string{}, 400, 24); err != nil {
		t.Fatalf("create: %v", err)
	}
	t.Cleanup(func() { _ = driver.Kill(sessID) })

	echoed := "resume " + id
	var pane string
	testenv.WaitFor(10*time.Second, func() bool {
		if _, err := os.Stat(marker); err == nil {
			pane, _ = driver.CapturePane(sessID)
			t.Fatalf("the id ran as a shell command: %s was created; pane:\n%s", marker, strings.TrimSpace(pane))
		}
		pane, _ = driver.CapturePane(sessID)
		return strings.Contains(pane, echoed)
	})
	// Echoing the whole id as one argument is what proves the command ran
	// and the shell read the id as text, rather than nothing having run.
	if !strings.Contains(pane, echoed) {
		t.Fatalf("the resume command never echoed the id as one argument; pane:\n%s", strings.TrimSpace(pane))
	}
}

func TestEnvironmentCarriesSessionIDAndHooks(t *testing.T) {
	manager := hooks.NewManager(t.TempDir())

	plain := config.CLI{Command: "cat"}
	command, env, _, err := Environment(manager, "plain", plain, plain.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment: %v", err)
	}
	if env[hooks.EnvSessionID] != "abcd1234" {
		t.Fatalf("plain tool env = %v, want session id", env)
	}
	if env[hooks.EnvStatusFile] != "" {
		t.Fatalf("a tool without claude hooks must not get a status file, got %q", env[hooks.EnvStatusFile])
	}
	if command != agentLaunch(manager, plain.Command) {
		t.Fatalf("a tool with no MCP style should launch untouched, got %q", command)
	}

	hooked := config.CLI{Command: "cat", Adapter: shippedAdapter(t, "claude")}
	command, env, _, err = Environment(manager, "hooked", hooked, hooked.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment hooked: %v", err)
	}
	if env[hooks.EnvSessionID] != "abcd1234" || env[hooks.EnvStatusFile] == "" {
		t.Fatalf("hooked tool env = %v, want session id and status file", env)
	}
	want := agentLaunch(manager, "cat --mcp-config "+tmux.ShellQuote(filepath.Join(manager.Dir(), "mcp-claude.json"))+" --settings "+tmux.ShellQuote(manager.SettingsFile("abcd1234")))
	if command != want {
		t.Fatalf("hooked command = %q, want this session's own settings", command)
	}
}

// agentLaunch is the line a row's first launch runs its agent with.
func agentLaunch(manager *hooks.Manager, command string) string {
	if !tracksConversations {
		return command
	}
	agentFile := manager.AgentFile("abcd1234")
	return "sh -c " + tmux.ShellQuote("export "+hooks.EnvAgentPID+"=$$; "+conversation.RecordCommand(agentFile, 0)+"; exec "+command) + "; " + conversation.EndedCommand(agentFile)
}

// skipUntracked skips a test of the conversation wiring a Windows launch
// leaves out.
func skipUntracked(t *testing.T) {
	t.Helper()
	if !tracksConversations {
		t.Skip("this platform's launches wire no conversation report")
	}
}

// The agent replaces the shell that exported and recorded the pid, so it
// runs under that pid whatever shell the line is typed into, the shell the
// line ran in marks the record once the agent has quit, and a shell-only
// launch stays a plain shell.
func TestEnvironmentRefusesACLIOlderThanItsMinimum(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	cli := filepath.Join(t.TempDir(), "old-cli")
	testenv.Must(t, os.WriteFile(cli, []byte("#!/bin/sh\necho 'old-cli 0.1.0'\n"), 0o755))
	manager := hooks.NewManager(t.TempDir())
	tool := config.CLI{Command: cli, MinimumVersion: "9.0.0"}

	_, _, _, err := Environment(manager, "old", tool, tool.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	var outdated config.OutdatedToolError
	if !errors.As(err, &outdated) || outdated.Installed != "0.1.0" || outdated.Minimum != "9.0.0" {
		t.Fatalf("err = %v, want the launch refused for 0.1.0", err)
	}
}

func TestEnvironmentRunsTheAgentUnderThePIDItExports(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	manager := hooks.NewManager(t.TempDir())
	probe := config.CLI{Command: "sh -c 'echo $$ $" + hooks.EnvAgentPID + "'"}
	command, _, _, err := Environment(manager, "probe", probe, probe.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment: %v", err)
	}
	out, err := exec.Command("bash", "-c", "bash -c "+tmux.ShellQuote(command)).Output()
	if err != nil {
		t.Fatalf("run %q: %v", command, err)
	}
	pids := strings.Fields(string(out))
	if len(pids) != 2 || pids[0] != pids[1] {
		t.Fatalf("agent pid and exported pid = %q, want one pid twice", out)
	}
	if agent, found, err := conversation.ReadAgent(manager.AgentFile("abcd1234")); err != nil || !found || strconv.Itoa(agent.PID) != pids[0] || agent.Launch != 0 || !agent.Ended {
		t.Fatalf("recorded agent = %+v %v %v, want pid %s of launch 0, ended", agent, found, err, pids[0])
	}

	prompt := "it's \"quoted\" $HOME `date` \\n\nsecond line"
	echo := config.CLI{Command: `sh -c 'printf "%s" "$1"' sh`}
	command, _, _, err = Environment(manager, "echo", echo, WithPrompt(echo, echo.Command, prompt), "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment: %v", err)
	}
	if out, err := exec.Command("bash", "-c", command).Output(); err != nil || string(out) != prompt {
		t.Fatalf("the agent got prompt %q, %v; want %q", out, err, prompt)
	}

	shell := config.CLI{Command: ""}
	if command, env, _, err := Environment(manager, "terminal", shell, shell.Command, "abcd1234", t.TempDir(), time.Time{}, nil); err != nil || command != "" || env != nil {
		t.Fatalf("shell launch = %q, %v, %v; want no command and no env, so tmux keeps its login shell", command, env, err)
	}
	profile := map[string]string{"AM_SECRET": "s3cret"}
	if command, env, _, err := Environment(manager, "terminal", shell, shell.Command, "abcd1234", t.TempDir(), time.Time{}, profile); err != nil || command != "" || env[hooks.EnvSessionID] != "abcd1234" || env["AM_SECRET"] != "s3cret" {
		t.Fatalf("profiled shell launch = %q, %v, %v; want no command and the session and profile env", command, env, err)
	}
}

// A model a CLI reads from its environment rides on the launch's own
// environment, beside the session's.
func TestEnvironmentCarriesTheChoicesEnvironment(t *testing.T) {
	manager := hooks.NewManager(t.TempDir())
	tool := config.CLI{Command: "cat", ModelEnv: `PICKED={"model":{model}}`}.WithChoice(config.Choice{Model: "big"})
	command, env, _, err := Environment(manager, "plain", tool, tool.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment: %v", err)
	}
	if env["PICKED"] != `{"model":"big"}` || env[hooks.EnvSessionID] != "abcd1234" || command != agentLaunch(manager, "cat") {
		t.Fatalf("launch = %q %v, want cat with the model in the environment", command, env)
	}
}

// The launch the agent is told it belongs to is the one its row is stamped
// with: 0 for a row's first launch, which leaves agent_launched_at unset.
func TestEnvironmentNamesTheLaunch(t *testing.T) {
	manager := hooks.NewManager(t.TempDir())
	plain := config.CLI{Command: "cat"}
	_, env, _, err := Environment(manager, "plain", plain, plain.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment: %v", err)
	}
	if env[hooks.EnvLaunch] != "0" {
		t.Fatalf("first launch env = %v, want launch 0", env)
	}
	launchedAt := time.Unix(1700000000, 123456789)
	_, env, _, err = Environment(manager, "plain", plain, plain.Command, "abcd1234", t.TempDir(), launchedAt, nil)
	if err != nil {
		t.Fatalf("Environment: %v", err)
	}
	if want := strconv.FormatInt(store.LaunchStamp(launchedAt), 10); env[hooks.EnvLaunch] != want {
		t.Fatalf("relaunch env = %v, want launch %s", env, want)
	}
}

func TestEnvironmentExportsTheProfileUnderTheManagersOwn(t *testing.T) {
	manager := hooks.NewManager(t.TempDir())
	profile := map[string]string{"CLAUDE_CONFIG_DIR": "/home/me/.claude.work", hooks.EnvSessionID: "spoofed"}
	for _, tool := range []struct {
		name string
		tool config.CLI
	}{
		{"plain", config.CLI{Command: "cat"}},
		{"hooked", config.CLI{Command: "cat", Adapter: config.Adapter{StatusHooks: shippedAdapter(t, "claude").StatusHooks}}},
		{"terminal", config.Tool{}.AsCLI()},
	} {
		_, env, _, err := Environment(manager, tool.name, tool.tool, tool.tool.Command, "abcd1234", t.TempDir(), time.Time{}, profile)
		if err != nil {
			t.Fatalf("%s: Environment: %v", tool.name, err)
		}
		if env["CLAUDE_CONFIG_DIR"] != "/home/me/.claude.work" || env[hooks.EnvSessionID] != "abcd1234" {
			t.Fatalf("%s: env = %v, want the profile's variable and the manager's session id", tool.name, env)
		}
	}
	if profile[hooks.EnvSessionID] != "spoofed" {
		t.Fatal("Environment wrote into the profile it was handed")
	}
}

func TestEnvironmentWiresTheSessionReport(t *testing.T) {
	skipUntracked(t)
	t.Setenv("OPENCODE_CLI_CONFIG_CONTENT", "")
	t.Setenv("OPENCODE_CONFIG_DIR", t.TempDir())
	manager := hooks.NewManager(t.TempDir())

	pi := config.CLI{Command: "cat", ModelArgs: "--model {model}", Adapter: config.Adapter{Report: shippedAdapter(t, "pi").Report}}.WithChoice(config.Choice{Model: "big"})
	command, _, _, err := Environment(manager, "pi", pi, pi.Command+" --session-id abc", "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment pi: %v", err)
	}
	if want := agentLaunch(manager, "cat --model 'big' --session-id abc -e "+tmux.ShellQuote(filepath.Join(manager.Dir(), "agent-manager-pi.ts"))); command != want {
		t.Fatalf("pi command = %q, want %q", command, want)
	}

	opencode := config.CLI{Command: "cat", Adapter: config.Adapter{Report: shippedAdapter(t, "opencode").Report}}
	command, env, _, err := Environment(manager, "opencode", opencode, opencode.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment opencode: %v", err)
	}
	plugin := `{"plugins":["file://` + filepath.ToSlash(filepath.Join(manager.Dir(), "agent-manager-opencode")) + `"]}`
	if command != agentLaunch(manager, "cat") || env["OPENCODE_CLI_CONFIG_CONTENT"] != plugin {
		t.Fatalf("opencode launch = %q %v, want the plugin in the environment", command, env)
	}
	source, err := os.ReadFile(filepath.Join(manager.Dir(), "agent-manager-opencode", "tui.ts"))
	testenv.Must(t, err)
	if !strings.Contains(string(source), `"--tool", "opencode"`) {
		t.Fatalf("the plugin does not report under the row's own name:\n%s", source)
	}

	t.Setenv("OPENCODE_CLI_CONFIG_CONTENT", `{"plugins":["theirs"]}`)
	_, env, _, err = Environment(manager, "opencode", opencode, opencode.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment opencode: %v", err)
	}
	if want := strings.Replace(plugin, `["`, `["theirs","`, 1); env["OPENCODE_CLI_CONFIG_CONTENT"] != want {
		t.Fatalf("a user's own plugins must ride along, got %v", env)
	}
}

func TestEnvironmentReportsClaudeConversationsThroughItsSettings(t *testing.T) {
	manager := hooks.NewManager(t.TempDir())
	tool := config.CLI{Command: "cat", Adapter: config.Adapter{StatusHooks: shippedAdapter(t, "claude").StatusHooks}}
	if _, _, _, err := Environment(manager, "claude", tool, tool.Command, "abcd1234", t.TempDir(), time.Unix(5, 0), nil); err != nil {
		t.Fatalf("Environment: %v", err)
	}
	raw, err := os.ReadFile(manager.SettingsFile("abcd1234"))
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	if got := strings.Contains(string(raw), " track-conversation --tool claude --key session_id --source source"); got != tracksConversations {
		t.Fatalf("settings report the conversation = %v, want %v:\n%s", got, tracksConversations, raw)
	}
	if !strings.Contains(string(raw), `"`+hooks.EnvLaunch+`": "5000000000"`) {
		t.Fatalf("settings do not carry the launch:\n%s", raw)
	}
}

func TestEnvironmentLaunchesTheCommandPrepareReturns(t *testing.T) {
	prepared := config.CLI{Command: "cat", Adapter: config.Adapter{Prepare: func(command string) (string, error) {
		return command + " --prepared", nil
	}}}
	manager := hooks.NewManager(t.TempDir())
	command, _, _, err := Environment(manager, "prepared", prepared, "cat --resume abc", "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("Environment: %v", err)
	}
	if command != agentLaunch(manager, "cat --resume abc --prepared") {
		t.Fatalf("command = %q, want every launch line to go through Prepare", command)
	}
}

func TestAssembleCarriesTheDirectiveOverAPastedImagePath(t *testing.T) {
	flagged := config.CLI{Command: "claude", PromptFlag: "-p", Adapter: shippedAdapter(t, "claude")}
	prompt := "/var/folders/_b/T/agent-manager-pastes/paste-268.png why is this session working?"
	plan := Assemble(flagged, prompt, true, true)
	if len(plan.PendingInputs) != 0 {
		t.Fatalf("a prompt led by an image path is no slash command, got %v", plan.PendingInputs)
	}
	if !strings.Contains(plan.Command, RenameDirective) || !strings.Contains(plan.Command, prompt) {
		t.Fatalf("directive should ride the prompt, got %q", plan.Command)
	}
	if DirectiveEmbeddable("/compact") || DirectiveEmbeddable("/land-pr now") {
		t.Fatal("a slash command must still open its own message")
	}
}

// A CLI that stops answering while the manager registers the MCP server must
// not keep the session from starting: it starts without the agent-manager
// tools, with a warning, and the next launch tries to register again.
func TestEnvironmentStartsWithoutMCPWhenRegistrationTimesOut(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fake grok executable is a shell script")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GROK_HOME", "")
	bin := t.TempDir()
	testenv.Must(t, os.WriteFile(filepath.Join(bin, "grok"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755))
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	saved := mcpreg.RegistrationTimeout
	mcpreg.RegistrationTimeout = 300 * time.Millisecond
	t.Cleanup(func() { mcpreg.RegistrationTimeout = saved })

	manager := hooks.NewManager(t.TempDir())
	registering := config.CLI{Command: "cat", Adapter: shippedAdapter(t, "grok")}
	command, env, warning, err := Environment(manager, "grok", registering, registering.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil {
		t.Fatalf("a registration timeout failed the launch: %v", err)
	}
	if !strings.Contains(warning, "grok MCP registration did not finish within 300ms") ||
		!strings.Contains(warning, "without the agent-manager tools") {
		t.Fatalf("warning = %q, want the timeout and what the session lost", warning)
	}
	if env[hooks.EnvSessionID] != "abcd1234" {
		t.Fatalf("env = %v, want the session id", env)
	}
	unregistered := registering
	unregistered.MCP = nil
	want, _, quiet, err := Environment(manager, "grok", unregistered, unregistered.Command, "abcd1234", t.TempDir(), time.Time{}, nil)
	if err != nil || quiet != "" {
		t.Fatalf("Environment without MCP = %q, %v", quiet, err)
	}
	if command != want {
		t.Fatalf("command = %q, want the launch without MCP registration %q", command, want)
	}
	if _, err := os.Stat(filepath.Join(manager.Dir(), "mcp-grok-registered")); !os.IsNotExist(err) {
		t.Fatalf("a timed-out registration left a marker: %v", err)
	}
}

// A manager started through a link, as Homebrew on Linux starts it, names
// the link in what it generates: the versioned target the link points at
// is gone after the next upgrade, while the link lives on.
func TestStableExecutableKeepsTheLinkItWasStartedThrough(t *testing.T) {
	exe, link := executableBehindLink(t)
	if got := stableExecutable(exe, link); got != link {
		t.Fatalf("stableExecutable() = %q, want the link %q", got, link)
	}
}

// A path that names something other than the running binary, as a test
// runner or a wrapper leaves argv, still gives the binary itself.
func TestStableExecutableIgnoresAnUnrelatedArgv(t *testing.T) {
	exe, _ := executableBehindLink(t)
	if got := stableExecutable(exe, filepath.Join(t.TempDir(), "missing")); got != exe {
		t.Fatalf("stableExecutable() = %q, want %q", got, exe)
	}
}

// executableBehindLink lays out a versioned binary and a link to it, the
// way a package manager installs one. The names carry the test binary's
// extension so LookPath takes them on Windows.
func executableBehindLink(t *testing.T) (exe, link string) {
	t.Helper()
	self, err := os.Executable()
	testenv.Must(t, err)
	dir := t.TempDir()
	exe = filepath.Join(dir, "0.1.0", "agent-manager"+filepath.Ext(self))
	testenv.Must(t, os.MkdirAll(filepath.Dir(exe), 0o755))
	testenv.Must(t, os.WriteFile(exe, []byte("binary"), 0o755))
	link = filepath.Join(dir, "agent-manager"+filepath.Ext(self))
	if err := os.Symlink(exe, link); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	return exe, link
}

func TestAssembleResumeQueuesTheNotesASlashCommandCannotCarry(t *testing.T) {
	noClient := config.CLI{Command: "pi", ResumeByIDCommand: "pi --session {id}"}
	named := AssembleResume(noClient, "summarize where we are", "conv-1", true, true)
	if len(named.PendingInputs) != 1 || !strings.Contains(named.PendingInputs[0], RenameDirective) || !strings.Contains(named.PendingInputs[0], ProactiveCoordinationNote) {
		t.Fatalf("an auto-named prompted resume should carry its notes, got %q", named.PendingInputs)
	}
	slash := AssembleResume(noClient, "/compact the notes", "conv-1", true, true)
	want := []string{"/compact the notes", DeferredRenameDirective, ProactiveCoordinationNote}
	if !slices.Equal(slash.PendingInputs, want) {
		t.Fatalf("a slash-command resume = %q, want %q", slash.PendingInputs, want)
	}
}
