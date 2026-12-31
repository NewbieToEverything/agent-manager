package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/clis"
	"github.com/YoanWai/agent-manager/internal/app"
	"github.com/YoanWai/agent-manager/internal/cli"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/termseq"
	"github.com/YoanWai/agent-manager/internal/tmux"
	uifocus "github.com/YoanWai/agent-manager/internal/ui/focus"
	uiterminal "github.com/YoanWai/agent-manager/internal/ui/terminal"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestMain(m *testing.M) {
	tmux.ConfigFile = os.DevNull
	os.Exit(m.Run())
}

func prepareMainProcess() bool {
	if os.Getenv("AGENT_MANAGER_MAIN_TEST") != "1" {
		return false
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Args = append([]string{"agent-manager"}, os.Args[i+1:]...)
			return true
		}
	}
	return false
}

func mainTestCommand(t *testing.T, args ...string) *exec.Cmd {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	t.Cleanup(cancel)
	commandArgs := []string{"-test.run=^" + t.Name() + "$"}
	if coverDir := testCoverDir(); coverDir != "" {
		commandArgs = append(commandArgs, "-test.gocoverdir="+coverDir)
	}
	commandArgs = append(commandArgs, "--")
	commandArgs = append(commandArgs, args...)
	cmd := exec.CommandContext(ctx, os.Args[0], commandArgs...)
	cmd.Env = append(os.Environ(), "AGENT_MANAGER_MAIN_TEST=1")
	cmd.WaitDelay = time.Second
	return cmd
}

func replaceEnv(env []string, values ...string) []string {
	replacements := make(map[string]string, len(values)/2)
	for i := 0; i < len(values); i += 2 {
		replacements[values[i]] = values[i+1]
	}
	result := make([]string, 0, len(env)+len(replacements))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if _, replaced := replacements[key]; !replaced && key != "TMUX" {
			result = append(result, entry)
		}
	}
	for key, value := range replacements {
		result = append(result, key+"="+value)
	}
	return result
}

func testCoverDir() string {
	if coverFlag := flag.Lookup("test.gocoverdir"); coverFlag != nil {
		return coverFlag.Value.String()
	}
	return ""
}

func TestHelpReadsCoordinationWithoutUpdatingTheProfile(t *testing.T) {
	if prepareMainProcess() {
		main()
		return
	}
	const proactive = `CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO settings VALUES ('coordination', 'proactive')`
	for _, tc := range []struct {
		name      string
		setup     string
		onRequest bool
	}{
		{name: "before settings", setup: "CREATE TABLE legacy (id INTEGER PRIMARY KEY)", onRequest: true},
		{name: "minimal profile", setup: proactive},
		{name: "live WAL", setup: "PRAGMA journal_mode=WAL; " + proactive},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// The read-only SQLite URI must preserve the literal %20 in this path.
			dir := filepath.Join(t.TempDir(), "profile %20 #1")
			testenv.Must(t, os.Mkdir(dir, 0o700))
			testenv.Must(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte("editor = 'vim'\n"), 0o600))
			db, err := sql.Open("sqlite", filepath.Join(dir, "state.db"))
			testenv.Must(t, err)
			// Keep the writer open so the WAL case has uncheckpointed settings.
			defer db.Close()
			_, err = db.Exec(tc.setup)
			testenv.Must(t, err)

			cmd := mainTestCommand(t, "help")
			cmd.Env = replaceEnv(cmd.Env, "AGENT_MANAGER_CONFIG_DIR", dir)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("help: %v\n%s", err, out)
			}
			onRequest := bytes.Contains(out, []byte("only when the user asks"))
			if !bytes.Contains(out, []byte("Usage: agent-manager")) || onRequest != tc.onRequest {
				t.Fatalf("wrong coordination instructions for this profile:\n%s", out)
			}
			var tables int
			testenv.Must(t, db.QueryRow("SELECT count(*) FROM sqlite_schema WHERE type = 'table'").Scan(&tables))
			if tables != 1 {
				t.Errorf("help migrated the profile: got %d tables, want 1", tables)
			}
			if !tc.onRequest {
				var rows int
				testenv.Must(t, db.QueryRow("SELECT count(*) FROM settings").Scan(&rows))
				if rows != 1 {
					t.Errorf("help imported config.toml: got %d settings, want just coordination", rows)
				}
			}
		})
	}
}

func TestPrintHelpDoesNotRequireATerminal(t *testing.T) {
	var out bytes.Buffer
	if err := printHelp(&out, t.TempDir()); err != nil {
		t.Fatalf("printHelp: %v", err)
	}
	for _, want := range []string{
		"Usage: agent-manager [command]",
		"Run the interactive manager when no command is given.",
		"-h, --help",
		"-v, --version",
	} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("help text does not contain %q:\n%s", want, out.String())
		}
	}
}

type failingHelpWriter struct{}

func (failingHelpWriter) Write([]byte) (int, error) {
	return 0, errors.New("write failed")
}

func TestPrintHelpReturnsWriteError(t *testing.T) {
	if err := printHelp(failingHelpWriter{}, t.TempDir()); err == nil {
		t.Fatal("printHelp succeeded after the writer failed")
	}
}

const noTerminalNotice = "agent-manager: no terminal attached; run it in a terminal to open the manager"

func TestMainNonInteractiveStartDoesNotNeedMultiplexer(t *testing.T) {
	if prepareMainProcess() {
		main()
		return
	}
	empty := t.TempDir()
	home := t.TempDir()
	cases := []struct {
		name   string
		args   []string
		want   string
		notice bool
	}{
		{name: "no-args", want: "Usage: agent-manager [command]", notice: true},
		{name: "version", args: []string{"--version"}, want: "agent-manager dev"},
		{name: "help", args: []string{"--help"}, want: "Usage: agent-manager [command]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := mainTestCommand(t, tc.args...)
			cmd.Env = replaceEnv(cmd.Env,
				"HOME", home,
				"XDG_CONFIG_HOME", filepath.Join(home, ".config"),
				"PATH", empty,
				"Path", empty,
			)
			devNull, err := os.Open(os.DevNull)
			testenv.Must(t, err)
			t.Cleanup(func() { devNull.Close() })
			cmd.Stdin = devNull
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("exit: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
			}
			if !strings.Contains(stdout.String(), tc.want) {
				t.Fatalf("stdout missing %q:\n%s", tc.want, stdout.String())
			}
			if strings.Contains(stdout.String(), noTerminalNotice) {
				t.Fatalf("stdout included the terminal notice:\n%s", stdout.String())
			}
			if tc.notice {
				if stderr.String() != noTerminalNotice+"\n" {
					t.Fatalf("stderr = %q, want the terminal notice", stderr.String())
				}
			} else if strings.Contains(stderr.String(), noTerminalNotice) || strings.Contains(stderr.String(), "not found") {
				t.Fatalf("stderr = %q", stderr.String())
			}
		})
	}
}

// config.Dir and printHelp both fail closed on this path. Each arm is the
// input os.UserConfigDir and the store actually reject on that OS.
func TestMainNonInteractiveStartReportsHelpFailures(t *testing.T) {
	if prepareMainProcess() {
		main()
		return
	}
	t.Setenv("AGENT_MANAGER_CONFIG_DIR", "")
	t.Run("config dir", func(t *testing.T) {
		home := t.TempDir()
		env, want := nonInteractiveConfigDirFailure(home)
		assertNonInteractiveFailure(t, env, want)
	})
	t.Run("state db", func(t *testing.T) {
		root := t.TempDir()
		env, configDir := nonInteractiveConfigDir(root)
		testenv.Must(t, os.MkdirAll(configDir, 0o755))
		testenv.Must(t, os.WriteFile(filepath.Join(configDir, "state.db"), []byte("not a database"), 0o644))
		// An empty AGENT_MANAGER_CONFIG_DIR makes the child test binary plant its own config dir.
		assertNonInteractiveFailure(t, append(env, "AGENT_MANAGER_CONFIG_DIR", configDir), "not a database")
	})
}

func nonInteractiveConfigDirFailure(home string) (env []string, want string) {
	switch runtime.GOOS {
	case "windows":
		return []string{"HOME", home, "USERPROFILE", home, "AppData", "", "APPDATA", ""}, "%AppData% is not defined"
	case "darwin", "ios":
		return []string{"HOME", "", "USERPROFILE", ""}, "$HOME is not defined"
	default:
		return []string{"HOME", home, "USERPROFILE", home, "XDG_CONFIG_HOME", "relative"}, "path in $XDG_CONFIG_HOME is relative"
	}
}

func nonInteractiveConfigDir(root string) (env []string, configDir string) {
	switch runtime.GOOS {
	case "windows":
		appData := filepath.Join(root, "AppData")
		return []string{"HOME", root, "USERPROFILE", root, "AppData", appData, "APPDATA", appData}, filepath.Join(appData, "agent-manager")
	case "darwin", "ios":
		return []string{"HOME", root, "USERPROFILE", root}, filepath.Join(root, "Library", "Application Support", "agent-manager")
	default:
		xdg := filepath.Join(root, "xdg")
		return []string{"HOME", root, "USERPROFILE", root, "XDG_CONFIG_HOME", xdg}, filepath.Join(xdg, "agent-manager")
	}
}

func assertNonInteractiveFailure(t *testing.T, env []string, wantErr string) {
	t.Helper()
	cmd := mainTestCommand(t)
	empty := t.TempDir()
	cmd.Env = replaceEnv(cmd.Env, append(env, "PATH", empty, "Path", empty)...)
	devNull, err := os.Open(os.DevNull)
	testenv.Must(t, err)
	t.Cleanup(func() { devNull.Close() })
	cmd.Stdin = devNull
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("exit: %v\nstdout:\n%s\nstderr:\n%s", err, stdout.String(), stderr.String())
	}
	if stdout.Len() != 0 {
		t.Fatalf("stdout = %q, want empty", stdout.String())
	}
	if !strings.HasPrefix(stderr.String(), noTerminalNotice+"\nagent-manager: ") || !strings.Contains(stderr.String(), wantErr) {
		t.Fatalf("stderr = %q, want the terminal notice and %q", stderr.String(), wantErr)
	}
}

func TestMainPrintsHelpWithoutStartingTUI(t *testing.T) {
	if prepareMainProcess() {
		main()
		return
	}
	for _, helpFlag := range []string{"--help", "-h"} {
		t.Run(helpFlag, func(t *testing.T) {
			cmd := mainTestCommand(t, helpFlag)
			home := t.TempDir()
			cmd.Env = replaceEnv(cmd.Env, "HOME", home, "XDG_CONFIG_HOME", filepath.Join(home, ".config"))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("agent-manager %s: %v\n%s", helpFlag, err, out)
			}
			if !strings.Contains(string(out), "Usage: agent-manager [command]") {
				t.Fatalf("agent-manager %s did not print help:\n%s", helpFlag, out)
			}
		})
	}
}

func TestMainRejectsUnknownCommandsBeforeStartingTheManager(t *testing.T) {
	if prepareMainProcess() {
		main()
		return
	}
	for _, arg := range []string{"sessinos", "--hepl", "bad\ncommand"} {
		cmd := mainTestCommand(t, arg)
		empty := t.TempDir()
		cmd.Env = replaceEnv(cmd.Env, "PATH", empty, "Path", empty)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		var exit *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("%q: expected exit 1, got %v", arg, err)
		}
		if stdout.Len() != 0 || !strings.Contains(stderr.String(), fmt.Sprintf("unknown command %q", arg)) ||
			!strings.Contains(stderr.String(), "agent-manager --help") {
			t.Fatalf("%q: stdout = %q, stderr = %q", arg, stdout.String(), stderr.String())
		}
	}
}

func TestMainDispatchesNonInteractiveCommands(t *testing.T) {
	if prepareMainProcess() {
		main()
		return
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"version", []string{"--version"}, "agent-manager dev"},
		{"subcommand help", []string{"sessions", "-h"}, "usage: agent-manager sessions"},
		{"settings verb help", []string{"settings", "set", "-h"}, "usage: agent-manager settings set"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := mainTestCommand(t, tt.args...).CombinedOutput()
			if err != nil {
				t.Fatalf("agent-manager %s: %v\n%s", strings.Join(tt.args, " "), err, out)
			}
			if !strings.Contains(string(out), tt.want) {
				t.Fatalf("agent-manager %s output does not contain %q:\n%s", strings.Join(tt.args, " "), tt.want, out)
			}
		})
	}
}

func TestRestartHandsOffArgumentsStreamsAndExitStatus(t *testing.T) {
	const stage = "AGENT_MANAGER_RESTART_TEST"
	const flag = "--literal-flag"
	switch os.Getenv(stage) {
	case "start":
		t.Setenv(stage, "replacement")
		exe, err := os.Executable()
		testenv.Must(t, err)
		t.Fatalf("restart returned to the old process: %v", restart(exe))
	case "replacement":
		if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintln(os.Stdout, os.Args[len(os.Args)-2:]); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintln(os.Stderr, "replacement diagnostic")
		os.Exit(23)
	}
	if os.Args[len(os.Args)-1] == flag {
		t.Fatal("replacement process lost its environment")
	}

	cmd := mainTestCommand(t, "argument with spaces", flag)
	cmd.Env = append(cmd.Env, stage+"=start")
	cmd.Stdin = strings.NewReader("replacement input\n")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	var exitErr *exec.ExitError
	if err := cmd.Run(); !errors.As(err, &exitErr) || exitErr.ExitCode() != 23 {
		t.Fatalf("restart exit = %v, want status 23\nstdout: %s\nstderr: %s", err, &stdout, &stderr)
	}
	if want := "replacement input\n[argument with spaces --literal-flag]\n"; stdout.String() != want {
		t.Errorf("replacement stdout = %q, want %q", stdout.String(), want)
	}
	if want := "replacement diagnostic\n"; stderr.String() != want {
		t.Errorf("replacement stderr = %q, want %q", stderr.String(), want)
	}
}

// Startup is the only place the alternate-scroll reset goes out. Reading
// the call out of the syntax tree fails if it is dropped, which is what
// would put wheel notches back on the session cursor (#110).
func TestStartupDisablesAlternateScroll(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	var run *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "run" && fn.Recv == nil {
			run = fn
		}
	}
	if run == nil {
		t.Fatal("main.go has no run function")
	}
	found := false
	ast.Inspect(run, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "DisableAlternateScroll" {
			return true
		}
		if pkg, ok := selector.X.(*ast.Ident); ok && pkg.Name == "ui" {
			found = true
		}
		return true
	})
	if !found {
		t.Fatal("run() never calls ui.DisableAlternateScroll")
	}
}

// Startup sampling must not claim the mouse before the model is ready.
// The model enables mouse reporting after sampling, as exercised by the UI tests.
func TestStartupDefersMouseClaim(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	found := false
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		selector, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || selector.Sel.Name != "NewProgram" {
			return true
		}
		for _, arg := range call.Args {
			option, ok := arg.(*ast.CallExpr)
			if !ok {
				continue
			}
			name, ok := option.Fun.(*ast.SelectorExpr)
			if ok && name.Sel.Name == "WithMouseCellMotion" {
				found = true
			}
		}
		return true
	})
	if found {
		t.Fatal("the program claims mouse reporting before color sampling")
	}
}

type extendedKeyRecorder struct {
	got     []uifocus.ExtendedKeyMsg
	schemes []uiterminal.SchemeMsg
}

func (r *extendedKeyRecorder) Init() tea.Cmd { return nil }

func (r *extendedKeyRecorder) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case uifocus.ExtendedKeyMsg:
		r.got = append(r.got, msg)
		return r, tea.Quit
	case uiterminal.SchemeMsg:
		r.schemes = append(r.schemes, msg)
	}
	return r, nil
}

func (r *extendedKeyRecorder) View() string { return "" }

// Bubble Tea hands Shift+Enter over as a sequence it cannot read, so the
// program's filter is what turns it into a key focus mode forwards.
func TestStartupFilterReadsShiftEnter(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatalf("parse main.go: %v", err)
	}
	wired := false
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if selector, ok := call.Fun.(*ast.SelectorExpr); !ok || selector.Sel.Name != "NewProgram" {
			return true
		}
		for _, arg := range call.Args {
			option, ok := arg.(*ast.CallExpr)
			if !ok || len(option.Args) != 1 {
				continue
			}
			name, ok := option.Fun.(*ast.SelectorExpr)
			filter, isIdent := option.Args[0].(*ast.Ident)
			if ok && name.Sel.Name == "WithFilter" && isIdent && filter.Name == "programFilter" {
				wired = true
			}
		}
		return true
	})
	if !wired {
		t.Fatal("the program starts without programFilter")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	recorder := &extendedKeyRecorder{}
	program := tea.NewProgram(recorder,
		tea.WithContext(ctx),
		tea.WithInput(strings.NewReader("\x1b[13;2u")),
		tea.WithOutput(io.Discard),
		tea.WithoutRenderer(),
		tea.WithoutSignalHandler(),
		tea.WithFilter(programFilter),
	)
	if _, err := program.Run(); err != nil {
		t.Fatalf("Run: %v, got %v", err, recorder.got)
	}
	if len(recorder.got) != 1 || recorder.got[0].Name != "S-Enter" {
		t.Fatalf("program read %v, want S-Enter", recorder.got)
	}
}

// The filter the program starts with reads scheme reports as well as the
// keys, so composing the two never drops one.
func TestStartupFilterReadsSchemeReports(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	recorder := &extendedKeyRecorder{}
	program := tea.NewProgram(recorder,
		tea.WithContext(ctx),
		tea.WithInput(strings.NewReader("\x1b[?997;2n\x1b[13;2u")),
		tea.WithOutput(io.Discard),
		tea.WithoutRenderer(),
		tea.WithoutSignalHandler(),
		tea.WithFilter(programFilter),
	)
	if _, err := program.Run(); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(recorder.schemes) != 1 || !recorder.schemes[0].Light {
		t.Fatalf("program read schemes %v, want one light report", recorder.schemes)
	}
	if len(recorder.got) != 1 || recorder.got[0].Name != "S-Enter" {
		t.Fatalf("program read %v, want S-Enter", recorder.got)
	}
}

func TestResolveVersion(t *testing.T) {
	cases := []struct {
		label         string
		embedded      string
		moduleVersion string
		hasInfo       bool
		want          string
	}{
		{"ldflags win", "0.11.0", "v0.11.0", true, "0.11.0"},
		{"ldflags win over missing info", "0.11.0", "", false, "0.11.0"},
		{"git describe stamp", "v0.11.0-3-g1656b508-dirty", "v0.11.1-0.20260730153639-1656b508abcd+dirty", true, "0.11.0-3-g1656b508-dirty"},
		{"go install at a tag", devVersion, "v0.11.0", true, "0.11.0"},
		{"pseudo-version", devVersion, "v0.10.6-0.20260730153639-3b5b8a9a5649", true, devVersion},
		{"go run", devVersion, "(devel)", true, devVersion},
		{"empty module version", devVersion, "", true, devVersion},
		{"no build info", devVersion, "", false, devVersion},
		{"two components", devVersion, "v0.11", true, devVersion},
		{"non-numeric", devVersion, "vX.Y.Z", true, devVersion},
	}
	for _, tc := range cases {
		t.Run(tc.label, func(t *testing.T) {
			var info *debug.BuildInfo
			if tc.hasInfo {
				info = &debug.BuildInfo{Main: debug.Module{Version: tc.moduleVersion}}
			}
			if got := resolveVersion(tc.embedded, info, tc.hasInfo); got != tc.want {
				t.Fatalf("resolveVersion(%q, %q) = %q, want %q", tc.embedded, tc.moduleVersion, got, tc.want)
			}
		})
	}
}

// isolateTmux points the manager's socket at an empty server, so a test run
// from inside a managed pane cannot find that pane.
func isolateTmux(t *testing.T) {
	t.Helper()
	// psmux keeps its servers' registry under its data directory.
	if runtime.GOOS == "windows" {
		t.Setenv("PSMUX_DATA_DIR", t.TempDir())
		return
	}
	// Short on purpose: tmux silently falls back to the default socket once
	// TMUX_TMPDIR/tmux-<uid>/<socket> passes 104 characters.
	tmpdir, err := os.MkdirTemp("/tmp", "amcaller")
	if err != nil {
		t.Fatalf("socket dir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(tmpdir) })
	t.Setenv("TMUX_TMPDIR", tmpdir)
}

func clearConversationEnv(t *testing.T) {
	t.Helper()
	cfg, err := clis.Default()
	testenv.Must(t, err)
	for _, tool := range cfg.CLIs {
		if tool.ConversationEnv != "" {
			t.Setenv(tool.ConversationEnv, "")
		}
	}
}

// A process no managed pane started is no session's caller, though it
// carries a session's variable and pane: Claude Code's daemon, started from
// one session, hands both to the conversations it serves for every other.
func TestCallerSessionIgnoresWhatAProcessOutsideThePanesInherited(t *testing.T) {
	if _, err := exec.LookPath(tmux.Binary); err != nil {
		t.Skip(tmux.Binary + " not installed")
	}
	isolateTmux(t)

	driver, err := tmux.New()
	if err != nil {
		t.Fatalf("tmux driver: %v", err)
	}
	id := "ca11ab1e"
	if err := driver.Create(id, os.TempDir(), "", nil, 80, 24); err != nil {
		t.Fatalf("create the terminal pane: %v", err)
	}
	t.Cleanup(func() { driver.Kill(id) })
	// The $TMUX a pane carries: tmux names its socket, psmux a directory
	// named for the session's server pid.
	format := "#{socket_path},#{pid},0 #{pane_id}"
	if runtime.GOOS == "windows" {
		format = "/tmp/psmux-#{pid}/" + driver.SocketName() + ",0,0 #{pane_id}"
	}
	out, err := exec.CommandContext(t.Context(), tmux.Binary, "-L", driver.SocketName(), "display-message", "-p", "-t", tmux.PaneTarget(id), format).CombinedOutput()
	if err != nil {
		t.Fatalf("pane id: %v: %s", err, out)
	}
	tmuxEnv, pane, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
	t.Setenv("TMUX", tmuxEnv)
	t.Setenv("TMUX_PANE", pane)

	t.Setenv(hooks.EnvSessionID, id)
	clearConversationEnv(t)
	if got := callerSession(t.TempDir()); got != "" {
		t.Fatalf("callerSession outside every pane, with its variable and pane inherited = %q, want none", got)
	}
}

// A pane above the process decides first. Without one, the session that
// owns the process's conversation answers, and a conversation no session
// owns has no caller. Only a hidden ancestry, as inside a sandbox's PID
// namespace, leaves an unowned conversation to the variable. There a stale
// variable still wins: the sandbox shows nothing to check it against, and
// refusing would leave every sandboxed agent without a caller.
func TestCallerSessionFallsBackToTheVariableOnlyWhenTheAncestryIsHidden(t *testing.T) {
	isolateTmux(t)
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv(hooks.EnvSessionID, "deadbeef")
	for _, tc := range []struct {
		name     string
		ancestry string
		seen     bool
		owner    string
		want     string
	}{
		{"pane above the process", "ca11ab1e", true, "", "ca11ab1e"},
		{"pane above an owned conversation", "ca11ab1e", true, "0a11ed00", "ca11ab1e"},
		{"owned conversation outside every pane", "", true, "0a11ed00", "0a11ed00"},
		{"unowned conversation outside every pane", "", true, "", ""},
		{"owned conversation, ancestry hidden", "", false, "0a11ed00", "0a11ed00"},
		{"unowned conversation, ancestry hidden", "", false, "", "deadbeef"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			savedAncestry, savedOwner := callerAncestry, callerConversationOwner
			t.Cleanup(func() { callerAncestry, callerConversationOwner = savedAncestry, savedOwner })
			callerAncestry = func() (string, bool) { return tc.ancestry, tc.seen }
			callerConversationOwner = func(string) string { return tc.owner }
			if got := callerSession(t.TempDir()); got != tc.want {
				t.Fatalf("callerSession = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestWithConfigDirResolvesCallerOnlyWhenAsked(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AGENT_MANAGER_CONFIG_DIR", dir)
	savedAncestry := callerAncestry
	t.Cleanup(func() { callerAncestry = savedAncestry })
	var caller string
	lookups := 0
	callerAncestry = func() (string, bool) {
		lookups++
		return caller, true
	}

	command := withConfigDir(func(args []string, resolveCaller func() string, configDir string) error {
		if configDir != dir {
			t.Fatalf("config dir = %q, want %q", configDir, dir)
		}
		if args[0] == "global" {
			return nil
		}
		for range 2 {
			if got := resolveCaller(); got != args[0] {
				t.Fatalf("caller = %q, want %q", got, args[0])
			}
		}
		return nil
	})
	if err := command([]string{"global"}); err != nil || lookups != 0 {
		t.Fatalf("global command: %v, caller lookups = %d, want 0", err, lookups)
	}
	for i, id := range []string{"ca11ab1e", "0a11ed00"} {
		caller = id
		if err := command([]string{id}); err != nil || lookups != i+1 {
			t.Fatalf("command for %q: %v, caller lookups = %d, want %d", id, err, lookups, i+1)
		}
	}
}

// A subcommand run outside tmux, or on a machine without it, has no pane to
// ask, and says which of the two ways to identify a caller failed.
func TestCallerSessionOutsideTmuxLeavesTheCommandToExplainIt(t *testing.T) {
	isolateTmux(t)
	t.Setenv(hooks.EnvSessionID, "")
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	clearConversationEnv(t)
	if got := callerSession(t.TempDir()); got != "" {
		t.Fatalf("callerSession outside tmux = %q, want empty", got)
	}
	_, err := sessioncmd.ReviewScope(t.TempDir(), callerSession(t.TempDir()), "branch")
	if err == nil {
		t.Fatal("a command with no caller succeeded")
	}
	for _, want := range []string{"session or terminal", "AGENT_MANAGER_SESSION_ID is unset", "pane Agent Manager runs"} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not mention %q", err, want)
		}
	}
}

// A second serve on one profile leaves the first alone and exits cleanly,
// so a supervisor that starts one on every login does not see a failure.
func TestServeExitsWhenAnotherServeHoldsTheProfile(t *testing.T) {
	dir := t.TempDir()
	release, acquired, err := app.LockServe(dir)
	if err != nil || !acquired {
		t.Fatalf("LockServe = %v, %v", acquired, err)
	}
	defer release()
	out := &bytes.Buffer{}
	start := func([]string, string) (int, error) { t.Fatal("serve started a manager"); return 0, nil }
	if err := runServe(out, &bytes.Buffer{}, nil, dir, start); err != nil {
		t.Fatalf("serve beside a running one: %v", err)
	}
	if !strings.Contains(out.String(), "already running") {
		t.Fatalf("serve printed %q", out.String())
	}
}

func TestServeReleasesProfileLockAfterStartupFailure(t *testing.T) {
	dir := t.TempDir()
	empty := t.TempDir()
	t.Chdir(empty)
	t.Setenv("PATH", empty)
	previous := termseq.Out
	t.Cleanup(func() { termseq.Out = previous })
	if err := runServe(io.Discard, io.Discard, nil, dir, nil); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("serve without %s = %v, want missing executable error", tmux.Binary, err)
	}
	release, acquired, err := app.LockServe(dir)
	if err != nil || !acquired {
		t.Fatalf("another serve could not lock the profile after startup failed: acquired=%v, err=%v", acquired, err)
	}
	defer release()
}

// The SSH client runs `serve --background` with no --json and reads the
// line it prints as JSON.
func TestServeBackgroundPrintsWhetherItStartedOne(t *testing.T) {
	var args []string
	start := func(given []string, _ string) (int, error) { args = given; return 4242, nil }
	out := &bytes.Buffer{}
	if err := runServe(out, &bytes.Buffer{}, []string{"--background"}, t.TempDir(), start); err != nil {
		t.Fatalf("serve --background: %v", err)
	}
	if got := out.String(); got != `{"started":true,"pid":4242}`+"\n" {
		t.Fatalf("serve --background printed %q", got)
	}
	if strings.Join(args, " ") != "serve" {
		t.Fatalf("started %v", args)
	}
	if err := runServe(&bytes.Buffer{}, &bytes.Buffer{}, []string{"--background", "extra"}, t.TempDir(), start); err == nil ||
		!strings.Contains(err.Error(), "usage: agent-manager serve [--background]") {
		t.Fatalf("serve with an operand = %v", err)
	}
	if err := runServe(&bytes.Buffer{}, &bytes.Buffer{}, []string{"-h"}, t.TempDir(), start); !errors.Is(err, cli.ErrUsageShown) {
		t.Fatalf("serve -h = %v", err)
	}
}

func TestServeSendsTerminalSequencesToStderr(t *testing.T) {
	previous := termseq.Out
	t.Cleanup(func() { termseq.Out = previous })
	dir := t.TempDir()
	release, acquired, err := app.LockServe(dir)
	if err != nil || !acquired {
		t.Fatalf("LockServe = %v, %v", acquired, err)
	}
	defer release()
	out, errs := &bytes.Buffer{}, &bytes.Buffer{}
	start := func([]string, string) (int, error) { t.Fatal("serve started a manager"); return 0, nil }
	testenv.Must(t, runServe(out, errs, nil, dir, start))
	testenv.Must(t, termseq.Emit("\a"))
	if strings.Contains(out.String(), "\a") || !strings.Contains(errs.String(), "\a") {
		t.Fatalf("serve stdout %q, stderr %q: the bell belongs on stderr", out.String(), errs.String())
	}
}

func TestACommandSendsTerminalSequencesToStderr(t *testing.T) {
	previous := termseq.Out
	t.Cleanup(func() { termseq.Out = previous })
	termseq.Out = os.Stdout
	err := withBackend(t.TempDir(), "kill", func(*sessioncmd.Backend) error {
		if termseq.Out != os.Stderr {
			t.Fatal("a command's stdout carries its answer, so the bell fallback belongs on stderr")
		}
		return nil
	})
	testenv.Must(t, err)
}
