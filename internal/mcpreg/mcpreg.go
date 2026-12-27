// Package mcpreg registers the agent-manager MCP server into the sessions
// the manager spawns. Each CLI's folder says how that CLI takes a server: a
// launch flag, a generated config file, or a one-time global registration.
// Generated artifacts live under the manager's hooks directory and reference
// the running binary, so any install location (homebrew, go install) works
// untouched.
package mcpreg

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ServerName is what every CLI lists the MCP server under.
const ServerName = "agent-manager"

// RegistrationTimeout bounds one whole registration: every command Apply
// runs for a tool shares it, so a tool that registers with several commands
// (Hermes runs up to four) cannot add their delays up. Registration runs on
// the spawn path, so a CLI that stops answering (a network or auth wait)
// would otherwise hold later spawns, kills and other manager actions queued
// behind it for as long as it hangs. It is a variable so tests can shorten it.
var RegistrationTimeout = 2 * time.Minute

// registrationWaitDelay is how long a command's output pipes may stay open
// after it exits: a CLI that leaves a background child holding stdout has
// finished, and waiting for the pipe to close would freeze the manager on
// the child instead.
const registrationWaitDelay = time.Second

// TimeoutError reports a registration that used up RegistrationTimeout. The
// tool is fine and no marker was written, so the next spawn tries again; the
// session can start now without the agent-manager tools.
type TimeoutError struct {
	// Tool is the tool whose registration timed out.
	Tool  string
	Limit time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("%s MCP registration did not finish within %s", e.Tool, formatLimit(e.Limit))
}

func formatLimit(d time.Duration) string {
	switch {
	case d >= time.Minute && d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	case d >= time.Second && d%time.Second == 0:
		return fmt.Sprintf("%ds", d/time.Second)
	default:
		return d.String()
	}
}

// Registrar gives one CLI the MCP server. It may append flags to command, add
// environment variables, write a config file under hooksDir, or run the CLI's
// own registration once. exe is the agent-manager binary the generated configs
// point at.
type Registrar func(ctx context.Context, exe, hooksDir, command string, env map[string]string) (string, error)

// Apply readies a session launch so its CLI sees the MCP server.
func Apply(register Registrar, exe, hooksDir, command string, env map[string]string) (string, error) {
	// Every command a registration runs shares this one deadline.
	ctx, cancel := context.WithTimeout(context.Background(), RegistrationTimeout)
	defer cancel()
	return register(ctx, exe, hooksDir, command, env)
}

// RegisterOnce runs a tool's own mcp-add command once per binary path. The
// marker file records the registered path so upgrades that move the binary
// re-register. The check-then-add window is benign: the add commands update in
// place, so two racing managers just write the same entry twice.
func RegisterOnce(ctx context.Context, tool, exe, hooksDir string, add Command) error {
	marker := filepath.Join(hooksDir, "mcp-"+tool+"-registered")
	if content, err := os.ReadFile(marker); err == nil && string(content) == exe {
		return nil
	}
	if out, err := add.CombinedOutput(ctx); err != nil {
		if TimedOut(err) {
			return WithTool(err, tool)
		}
		return fmt.Errorf("%s mcp add: %v%s", tool, err, OutputSuffix(out))
	}
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(marker, []byte(exe), 0o644)
}

// OutputSuffix appends a command's output to an error message, leaving a
// command that printed nothing without a dangling colon.
func OutputSuffix(out []byte) string {
	if text := strings.TrimSpace(string(out)); text != "" {
		return ": " + text
	}
	return ""
}

// TimedOut reports whether err is a registration that used up its time.
func TimedOut(err error) bool {
	var timeout *TimeoutError
	return errors.As(err, &timeout)
}

// WithTool names the tool on a timeout error from a command that does not
// know which tool it registers.
func WithTool(err error, tool string) error {
	var timeout *TimeoutError
	if errors.As(err, &timeout) {
		timeout.Tool = tool
	}
	return err
}

// Command is one external command a registration runs. It is bounded by the
// registration's shared context and, once it exits, by registrationWaitDelay
// for its output pipes.
type Command struct {
	Name  string
	Args  []string
	Stdin string
	// Env replaces the inherited environment when set.
	Env []string
}

func (c Command) Output(ctx context.Context) ([]byte, error) {
	return c.run(ctx, (*exec.Cmd).Output)
}

func (c Command) CombinedOutput(ctx context.Context) ([]byte, error) {
	return c.run(ctx, (*exec.Cmd).CombinedOutput)
}

func (c Command) run(ctx context.Context, collect func(*exec.Cmd) ([]byte, error)) ([]byte, error) {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Env = c.Env
	if c.Stdin != "" {
		cmd.Stdin = strings.NewReader(c.Stdin)
	}
	cmd.WaitDelay = registrationWaitDelay
	out, err := collect(cmd)
	switch {
	case errors.Is(err, exec.ErrWaitDelay):
		// It exited 0; only a child it left behind still holds the pipe.
		err = nil
	case err != nil && ctx.Err() != nil:
		err = &TimeoutError{Tool: c.Name, Limit: RegistrationTimeout}
	}
	return out, err
}
