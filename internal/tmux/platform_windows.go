//go:build windows

package tmux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/YoanWai/agent-manager/internal/keybind"
	"github.com/YoanWai/agent-manager/internal/proctree"
	"github.com/YoanWai/agent-manager/internal/pwsh"
)

// Binary is the multiplexer the manager drives: psmux speaks tmux's command
// language on Windows.
const Binary = "psmux"

// psmuxMinimum is the oldest psmux the manager works with: 3.4.0 carries
// the behaviour the suite runs against, a command list run in one
// invocation among it, and is the first tagged release with one (earlier
// winget builds, 3.3.x, misbehave and print no psmux version).
const psmuxMinimum = "3.4.0"

// checkVersion refuses a psmux older than the floor. A pass is cached, since
// tmux.New runs on every subcommand and from the poller; a failure is not,
// so a probe that timed out once does not refuse every later driver.
var (
	versionMu     sync.Mutex
	versionPassed bool
)

func checkVersion(bin string) error {
	versionMu.Lock()
	defer versionMu.Unlock()
	if versionPassed {
		return nil
	}
	if err := probePsmuxVersion(bin); err != nil {
		return err
	}
	versionPassed = true
	return nil
}

// probePsmuxVersion asks psmux -V, which prints a tmux compatibility line
// and, from 3.4.0 on, its own version as a second line.
func probePsmuxVersion(bin string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-V")
	cmd.Env = commandEnv()
	configureBoundedCommand(cmd)
	cmd.WaitDelay = commandTimeout
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	return parsePsmuxVersion(string(out))
}

// parsePsmuxVersion compares the psmux line's version against
// psmuxMinimum. Without a psmux line, or with an unparseable one, the
// build is an older one: refuse as too old rather than guess.
func parsePsmuxVersion(out string) error {
	found := "unknown"
	for _, line := range strings.FieldsFunc(out, func(r rune) bool { return r == '\n' || r == '\r' }) {
		fields := strings.Fields(line)
		if len(fields) < 2 || fields[0] != "psmux" {
			continue
		}
		found = fields[1]
		break
	}
	gotMajor, gotMinor, ok := splitVersion(found)
	wantMajor, wantMinor, _ := splitVersion(psmuxMinimum)
	if ok && (gotMajor > wantMajor || (gotMajor == wantMajor && gotMinor >= wantMinor)) {
		return nil
	}
	return fmt.Errorf("psmux %s is too old; agent-manager needs psmux %s or newer; upgrade it with: winget upgrade --id marlocarlo.psmux -e", found, psmuxMinimum)
}

// splitVersion reads "3.4.0" (any suffix after the first two numbers
// ignored) as major.minor.
func splitVersion(s string) (int, int, bool) {
	dot := strings.Index(s, ".")
	if dot <= 0 {
		return 0, 0, false
	}
	major, err := strconv.Atoi(s[:dot])
	if err != nil {
		return 0, 0, false
	}
	rest := s[dot+1:]
	dot = strings.Index(rest, ".")
	if dot < 0 {
		dot = len(rest)
	}
	minor, err := strconv.Atoi(rest[:dot])
	if err != nil {
		return 0, 0, false
	}
	return major, minor, true
}

// firstWindow is the window spec for a session's first window. psmux reads
// "^" in a target as a window name, so it is named by id instead: each
// session has its own server, whose window ids start at @1 and are never
// reused, so @1 is the window the session opened with.
const firstWindow = "@1"

// hiddenWindowStatus is a window-status format that draws nothing. psmux's
// client keeps its default format for an empty one, so it gets a lone
// style reset instead.
const hiddenWindowStatus = "#[default]"

// pinsSplitPane is off: psmux sizes resize-pane on a detached window
// against the last client's area rather than the window, scaling the pane
// past the size asked for, and drops -y when -x comes with it. A split
// window is sized to the preview whole, the panes keeping their shares.
const pinsSplitPane = false

// pollsWhenControlFails: a psmux session whose client fails to attach or
// answer the write probe is served by forked captures, as every psmux
// session was before 3.4.0 fixed the client's panic on wide lines
// (psmux#712).
const pollsWhenControlFails = true

// controlFlag attaches a control-mode client. psmux's -C echoes every
// command back; -CC answers in the plain block protocol tmux -C speaks.
const controlFlag = "-CC"

// probesControlWrites: psmux 3.4.0 answers send-keys over a control client
// with no block for an empty one and "command timed out" for -H or -l, even
// though the keys land, so a write there reads as possibly lost. Later
// builds answer every form (psmux 5f397605); which kind a server is, only
// asking it tells, since those builds still report 3.4.0.
const probesControlWrites = true

// endsControlOnClose: psmux 3.4.0's client lingers about 2 s after its
// stdin closes, and Close holds the attach gate the next focused session's
// client waits on until it is gone. Nothing reads its goodbye, and psmux has
// no handshake a sudden leave could upset, so Close ends it at once.
const endsControlOnClose = true

// GuardedOverControl is off: psmux runs an if-shell branch inside the
// if-shell's own reply block, where tmux answers the two apart, and 3.4.0
// has no if-shell on a control client at all. Guarded sends fork instead.
const GuardedOverControl = false

// askToLeave reports that the client was not asked: a process here takes
// no signal short of a kill, so a canceled open kills its client at once.
func askToLeave(*exec.Cmd) bool { return false }

// sessionMissingExit reports has-session's answer for a session that is
// gone. psmux runs a server per session, so it finds none to ask and exits
// 1 without saying why.
func sessionMissingExit(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}

// ReportsCursorFlag is off: psmux answers #{cursor_flag} with a constant 0
// whether the pane's application shows its cursor or hides it, so the flag
// says nothing and the reported position is taken as the caret.
const ReportsCursorFlag = false

// commandEnv keeps psmux from parking a warm standby server per namespace:
// every managed session passes its own directory and size, which a warm
// server cannot take, so it would only cost a server and a shell. It also
// lets an attach run from inside a psmux pane. psmux refuses any attach
// from a pane as nesting, where tmux refuses only one into the server
// drawing that pane; a managed session is always another server, so a
// manager started inside the user's own psmux attaches the way it does
// inside tmux.
func commandEnv() []string {
	return append(os.Environ(), "PSMUX_NO_WARM=1", "PSMUX_ALLOW_NESTING=1")
}

// sessionRoute sends a command to the server hosting session id. psmux runs
// one server per session, and a command without a target reaches the one
// $TMUX names or the most recent, so anything server-scoped (global
// options, bindings, buffers) is routed with a -t ahead of the command.
func sessionRoute(id string) []string {
	if id == "" {
		return nil
	}
	return []string{"-t", sessionName(id)}
}

const promptHeadHint = ""

// AttachedPromptHead is false: psmux leaves an attached ← to the agent.
const AttachedPromptHead = false

// promptHeadBinding is nil: a psmux binding cannot hand the key on to the
// pane (see rootBinding), so binding ← would take it from the agent
// everywhere in the prompt.
func promptHeadBinding(string) [][]string {
	return nil
}

// listArgs is a command list as psmux reads it: only a lone ";" separates
// there, and an argument ending in one keeps it, so the \; a value carries
// for tmux's sake is a plain ";" here.
func listArgs(args []string) []string {
	out := make([]string, len(args))
	for i, arg := range args {
		if strings.HasSuffix(arg, `\;`) {
			arg = strings.TrimSuffix(arg, `\;`) + ";"
		}
		out[i] = arg
	}
	return out
}

// displayAndCapture runs the two commands apart. psmux reads a line of a
// list's reply that starts with ERROR as a failed command, so a pane showing
// one would fail the capture and lose the line.
func (d *Driver) displayAndCapture(target, format string) (string, error) {
	expanded, err := d.run("display-message", "-p", "-t", target, format)
	if err != nil {
		return "", err
	}
	pane, err := d.run("capture-pane", "-p", "-e", "-t", target)
	return expanded + pane, err
}

// CapturesAsList is off: a psmux server holds one session, so no command
// list reaches two panes.
const CapturesAsList = false

// captureAll captures one invocation a pane.
func (d *Driver) captureAll(ctx context.Context, ids []string, history int) map[string]string {
	return d.captureEach(ctx, ids, history)
}

// bindingAction is a binding's command as a psmux command list carries it.
// A lone word goes as it is: psmux quotes each argument of a list itself,
// and a second pair of quotes is bound as part of the command, leaving a
// key that is no longer bound to detach-client. An action of several words
// is wire-quoted word by word, since psmux's server splits the bound
// command again and a word with spaces in it would fall apart.
//
// A lone detach-client is safe only behind another command: as the first
// command of an invocation it turns off psmux's -t routing, sending the
// binding to whichever server the namespace used last.
func bindingAction(action ...string) []string {
	if len(action) == 1 {
		return action
	}
	quoted := make([]string, len(action))
	for i, word := range action {
		quoted[i] = `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`).Replace(word) + `"`
	}
	return quoted
}

// rootBinding binds a key straight to its action, one argument per word.
// Every client of a psmux server is attached to that server's one managed
// session, so there is no other session to pass the key through to; and
// psmux's client quits only for a binding whose whole command is
// detach-client, not for one inside an if-shell branch.
func rootBinding(key keybind.Key, action ...string) []string {
	return append([]string{"bind-key", "-n", key.Tmux()}, bindingAction(action...)...)
}

// requestAction leaves the request marker and detaches. psmux runs a
// detach-client that follows another command server-side, where it does not
// end the attached client, so the binding detaches the way a script would:
// a run-shell calls psmux to set the marker on this server and then detach
// every client of the session.
func (d *Driver) requestAction(id, name string) []string {
	// Every argument is quoted: PowerShell reads a bare @am_request as a
	// splatted variable and drops it.
	psmux := "& " + pwsh.Quote(d.bin) + " -L " + pwsh.Quote(d.socket)
	session := pwsh.Quote(sessionName(id))
	script := psmux + " -t " + session + " set-option -g " + pwsh.Quote(requestOption) + " " + pwsh.Quote(name) +
		"; " + psmux + " detach-client -s " + session
	return []string{"run-shell", script}
}

// ownedRootBindings reads the keys an earlier run recorded on the server.
func (d *Driver) ownedRootBindings(id string) ([]string, error) {
	out, err := d.runIn(id, "show-options", "-gqv", rootKeysOption)
	if err != nil {
		return nil, err
	}
	return strings.Fields(out), nil
}

// recordRootBindings stores the keys bound this run for the next to remove.
func recordRootBindings(keys []string) [][]string {
	if len(keys) == 0 {
		return [][]string{{"set-option", "-gu", rootKeysOption}}
	}
	return [][]string{{"set-option", "-g", rootKeysOption, strings.Join(keys, " ")}}
}

// eachServer runs fn for every managed session's server, visiting all of
// them before reporting the first failure. No server at all is no work.
func (d *Driver) eachServer(fn func(id string) error) error {
	out, err := d.run("list-sessions", "-F", "#{session_name}")
	if err != nil {
		if noServer(commandOutput(err)) {
			return nil
		}
		return err
	}
	var first error
	for _, name := range strings.Split(out, "\n") {
		name = strings.TrimSpace(name)
		if !strings.HasPrefix(name, prefix) {
			continue
		}
		if err := fn(strings.TrimPrefix(name, prefix)); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// SocketPath identifies the psmux namespace this driver talks to. psmux has
// no socket file: -L names registry files under its data directory, so the
// directory plus the namespace is what tells two managers' servers apart,
// the way TMUX_TMPDIR plus the socket name does for tmux.
func (d *Driver) SocketPath() string {
	if cached := d.socketPath.Load(); cached != nil {
		return *cached
	}
	path := filepath.Join(psmuxDir(), d.socket)
	d.socketPath.Store(&path)
	return path
}

// FocusEndpoint is the Unix socket the manager running this namespace
// answers focus requests on, beside the registry psmux keeps for it.
func (d *Driver) FocusEndpoint() string {
	return d.SocketPath() + ".focus"
}

// psmuxDir is where psmux keeps its registry: PSMUX_DATA_DIR when it is an
// absolute path, else ~\.psmux, and \.psmux with no home, as psmux does.
func psmuxDir() string {
	if custom := strings.TrimRight(os.Getenv("PSMUX_DATA_DIR"), `\/`); custom != "" && filepath.IsAbs(custom) {
		return custom
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return `\.psmux`
	}
	return filepath.Join(home, ".psmux")
}

// startSession creates the detached session. psmux runs the program after
// -- directly with its arguments intact, so the launch script goes to
// PowerShell as a file; -NoExit leaves that same shell at a prompt once the
// agent exits. The pane theme goes to the new server once it exists; the
// pane itself already has COLORFGBG through -e and the script.
func (d *Driver) startSession(id, cwd string, width, height int, scriptPath string, theme *PaneTheme) error {
	args := []string{"new-session", "-d", "-s", sessionName(id), "-c", cwd}
	if width > 0 && height > 0 {
		args = append(args, "-x", strconv.Itoa(width), "-y", strconv.Itoa(height))
	}
	if theme != nil {
		args = append(args, "-e", "COLORFGBG="+theme.ColorFgBg)
	}
	if scriptPath != "" {
		shell, err := pwsh.Path()
		if err != nil {
			return err
		}
		args = append(args, "--", shell, "-NoLogo", "-NoExit", "-ExecutionPolicy", "Bypass", "-File", scriptPath)
	}
	if _, err := d.run(args...); err != nil {
		return err
	}
	if theme != nil {
		// A session Create reports as failed must not be left running.
		if _, err := d.runIn(id, paneThemeArgs(*theme)...); err != nil {
			_, _ = d.run("kill-session", "-t", sessionName(id))
			return err
		}
	}
	return nil
}

// ShellQuote renders a string as a PowerShell literal, the pane shell here.
func ShellQuote(s string) string {
	return pwsh.Quote(s)
}

// ShellInvoke is a pane shell command line running the program at path:
// PowerShell reads a quoted path as a string, and & runs it.
func ShellInvoke(path string) string {
	return "& " + ShellQuote(path)
}

// writeEnvFile writes the session environment for a pane whose shell does
// not carry it. PowerShell dot-sources the file, which removes itself, so a
// value such as a token is never typed into the pane, where it would show on
// screen and land in the shell's history.
func writeEnvFile(id string, env map[string]string) (string, error) {
	file, err := os.CreateTemp("", "am-env-"+id+"-*.ps1")
	if err != nil {
		return "", fmt.Errorf("environment file: %w", err)
	}
	path := file.Name()
	_, err = file.Write(pwsh.ScriptFile("Remove-Item -LiteralPath $PSCommandPath\n" + launchEnvironmentLines(env, "")))
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return "", fmt.Errorf("environment file: %w", err)
	}
	return path, nil
}

// RunInPane types a command into the PowerShell a pane already holds, with
// the session environment set in that shell first. The command runs from a
// script, as Create's does, since send-keys stops around 1024 bytes. The
// script gets a fresh name and removes itself once PowerShell has read it.
func (d *Driver) RunInPane(id string, env map[string]string, command string) error {
	if err := d.syncEnvironmentForSession(id); err != nil {
		return err
	}
	script, err := os.CreateTemp("", "am-relaunch-"+id+"-*.ps1")
	if err != nil {
		return fmt.Errorf("relaunch script: %w", err)
	}
	path := script.Name()
	_, err = script.Write(pwsh.ScriptFile("Remove-Item -LiteralPath $PSCommandPath\n" + standardArgumentPassing + command + "\n"))
	if closeErr := script.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		os.Remove(path)
		return fmt.Errorf("relaunch script: %w", err)
	}
	envPath, err := writeEnvFile(id, env)
	if err != nil {
		os.Remove(path)
		return err
	}
	if err := d.SendKeys(id, ". "+ShellQuote(envPath)+"; "+ShellInvoke(path), "Enter"); err != nil {
		os.Remove(path)
		os.Remove(envPath)
		return err
	}
	return nil
}

// clearExportedEnvLines removes the keys the previous launch in the pane set,
// so one a profile has dropped since is not kept at its old value.
func clearExportedEnvLines() string {
	return "foreach ($key in -split $env:" + envKeysVar + ") { if ($key) { Remove-Item -LiteralPath \"Env:$key\" -ErrorAction Ignore } }\n"
}

// exportEnvLines sets env in the pane's shell, so it outlives the launch
// command. It records the keys set this time for the next launch to remove.
func exportEnvLines(env map[string]string) string {
	var lines strings.Builder
	keys := sortedKeys(env)
	for _, key := range keys {
		lines.WriteString("$env:" + key + " = " + ShellQuote(env[key]) + "\n")
	}
	lines.WriteString("$env:" + envKeysVar + " = " + ShellQuote(strings.Join(keys, " ")) + "\n")
	return lines.String()
}

// exportLines removes the keys the previous launch in the pane set and then
// exports env.
func exportLines(env map[string]string) string {
	return clearExportedEnvLines() + exportEnvLines(env)
}

// standardArgumentPassing opens every pane script. PowerShell 7.3+ escapes
// a double quote inside an argument it passes to a native program, but its
// default mode drops back to the old unescaped form for .cmd and .bat
// files, the shims npm installs a CLI behind, so a prompt holding `"` would
// still split into several arguments there.
const standardArgumentPassing = "$PSNativeCommandArgumentPassing = 'Standard'\n"

// clientEnvironmentLines exports the calling client's non-empty display
// variables into the pane's PowerShell and, for a local client, removes SSH
// markers left by an older server environment. ShellQuote keeps spaces,
// quotes, semicolons and dollar signs literal.
func clientEnvironmentLines() string {
	set, unsetSSH := clientEnvironment()
	var lines strings.Builder
	if unsetSSH {
		for _, name := range clientSSHVariables {
			lines.WriteString("Remove-Item -LiteralPath \"Env:" + name + "\" -ErrorAction Ignore\n")
		}
	}
	for _, variable := range set {
		lines.WriteString("$env:" + variable.name + " = " + ShellQuote(variable.value) + "\n")
	}
	return lines.String()
}

// launchEnvironmentLines builds the pane environment setup in order: keys
// from the previous launch are removed, the pane theme header and the
// calling client's display defaults (plus a local client's SSH cleanup) are
// written, then the explicit profile/launch env is applied so it wins, and
// the keys exported this time are recorded. A profile that explicitly sets
// an SSH_* variable therefore keeps that value even for a local client.
func launchEnvironmentLines(env map[string]string, header string) string {
	return clearExportedEnvLines() + header + clientEnvironmentLines() + exportEnvLines(env)
}

func launchScriptPath(id string) string {
	return filepath.Join(os.TempDir(), "am-launch-"+id+".ps1")
}

// writeLaunchScript writes the PowerShell script the pane shell runs with
// -NoExit: once the agent exits, that shell stays as the user's prompt,
// the way the POSIX script execs $SHELL. With no command, as for a
// terminal, the shell reaches its prompt once env is set.
func (d *Driver) writeLaunchScript(id string, env map[string]string, command, colorFgBg string) (string, error) {
	path := launchScriptPath(id)
	var header string
	if colorFgBg != "" {
		header = "$env:COLORFGBG = " + ShellQuote(colorFgBg) + "\n"
	}
	// The script removes itself once PowerShell has read it, so the
	// environment it sets, a profile's tokens among it, is not left on disk.
	body := "Remove-Item -LiteralPath $PSCommandPath\n" + standardArgumentPassing + launchEnvironmentLines(env, header)
	if command != "" {
		body += command + "\nWrite-Host " + ShellQuote(relaunchHint) + "\n"
	}
	if err := os.WriteFile(path, pwsh.ScriptFile(body), 0o600); err != nil {
		return "", fmt.Errorf("launch script: %w", err)
	}
	return path, nil
}

// serverDirPattern is the directory psmux puts in $TMUX, psmux-<server pid>.
var serverDirPattern = regexp.MustCompile(`^psmux-([0-9]+)$`)

// SessionOfPane names the managed session a psmux pane belongs to, for a
// caller that knows which pane it sits in but not which session it is.
//
// tmuxEnv is the caller's $TMUX, which psmux writes as
// /tmp/psmux-<server pid>/<namespace>,<port>,0. A pane in another namespace
// answers empty. Pane ids repeat across psmux's per-session servers, so the
// server pid is what picks the session, and it also refuses an environment
// inherited from a server that has since exited.
func (d *Driver) SessionOfPane(tmuxEnv, paneID string) (string, error) {
	if !paneIDPattern.MatchString(paneID) {
		return "", nil
	}
	socket, _, ok := socketAndPid(tmuxEnv)
	if !ok {
		return "", nil
	}
	socket = strings.ReplaceAll(socket, `\`, "/")
	if path.Base(socket) != d.socket {
		return "", nil
	}
	match := serverDirPattern.FindStringSubmatch(path.Base(path.Dir(socket)))
	if match == nil {
		return "", nil
	}
	serverPid := match[1]
	out, err := d.run("list-panes", "-a", "-F", "#{pid} #{pane_id} #{session_name}")
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != serverPid || fields[1] != paneID {
			continue
		}
		if !strings.HasPrefix(fields[2], prefix) {
			return "", nil
		}
		return strings.TrimPrefix(fields[2], prefix), nil
	}
	return "", nil
}

func processParents() (map[int]int, error) {
	entries, err := proctree.Snapshot()
	if err != nil {
		return nil, fmt.Errorf("list processes: %w", err)
	}
	parents := make(map[int]int, len(entries))
	for _, entry := range entries {
		parents[entry.PID] = entry.PPID
	}
	return parents, nil
}
