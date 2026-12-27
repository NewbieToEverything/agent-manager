// Package catalog asks each agent CLI, through the interface it offers
// programs, for the models, efforts and profiles a session can launch with.
// Every value comes from the CLI, so a model it ships next week shows up
// without a release.
package catalog

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/YoanWai/agent-manager/internal/catalog/value"
)

// Model is one model a CLI offers.
type Model = value.Model

// Profile is a named setup a CLI launches under, with the models it offers.
type Profile = value.Profile

// Catalog is what one CLI answered.
type Catalog = value.Catalog

// Match returns the model whose Key is key, else every model with that id.
func Match(models []Model, key string) []Model { return value.Match(models, key) }

// Default is the model the CLI starts on when none is given, if it says.
func Default(models []Model) (Model, bool) { return value.Default(models) }

// The slowest CLI, reading its providers' own catalogs, took about 20s.
const fetchTimeout = 45 * time.Second

// Reader asks a CLI what it offers. It starts command in dir, with an
// environment profile's vars over the manager's own.
type Reader = value.Reader

// Fetch starts command in dir, with an environment profile's vars over the
// process's own, and asks it with read.
func Fetch(ctx context.Context, read Reader, command, dir string, vars map[string]string) (Catalog, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	cat, err := read(ctx, command, dir, vars)
	if errors.Is(err, context.DeadlineExceeded) {
		return Catalog{}, fmt.Errorf("no answer within %s", fetchTimeout)
	}
	return cat, hideValues(err, vars)
}

// PrintedRows runs command to its end and returns the lines row matches. The
// other lines are what it said, which name the failure when it exits nonzero.
func PrintedRows(ctx context.Context, command, dir string, vars map[string]string, row *regexp.Regexp) ([]string, error) {
	proc, err := Start(command, dir, true, vars)
	if err != nil {
		return nil, err
	}
	defer proc.Stop()
	var rows, said []string
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case line, ok := <-proc.lines:
			if !ok {
				if proc.waitErr != nil {
					return nil, fmt.Errorf("%w: %s", proc.waitErr, strings.Join(said, " "))
				}
				return rows, nil
			}
			text := strings.TrimSpace(string(line))
			if row.MatchString(text) {
				rows = append(rows, text)
			} else if text != "" {
				said = append(said, text)
			}
		}
	}
}

// hiddenLength is the shortest value hideValues takes for a secret; a shorter
// one, such as "1" or "true", would garble the reason.
const hiddenLength = 8

// hideValues puts a profile variable's name where err holds its value, as a
// CLI may print a token it was refused with. It also looks for the value
// quoted, line by line, and with its lines joined the way PrintedRows joins
// what was said.
func hideValues(err error, vars map[string]string) error {
	if err == nil {
		return nil
	}
	names := map[string]string{}
	for _, name := range slices.Sorted(maps.Keys(vars)) {
		value := vars[name]
		quoted := strconv.Quote(value)
		lines := strings.Split(value, "\n")
		var said []string
		for _, line := range lines {
			if line = strings.TrimSpace(line); line != "" {
				said = append(said, line)
			}
		}
		for _, form := range append(lines, value, quoted[1:len(quoted)-1], strings.Join(said, " ")) {
			if form = strings.TrimSpace(form); utf8.RuneCountInString(form) >= hiddenLength {
				names[form] = "$" + name
			}
		}
	}
	// The longest goes first, so a value that starts with another is hidden whole.
	forms := slices.SortedFunc(maps.Keys(names), func(a, b string) int { return len(b) - len(a) })
	var pairs []string
	for _, form := range forms {
		pairs = append(pairs, form, names[form])
	}
	text := err.Error()
	if hidden := strings.NewReplacer(pairs...).Replace(text); hidden != text {
		return errors.New(hidden)
	}
	return err
}

// Process is a CLI asked for its catalog. It runs in a group of its own, so
// the servers and MCP children it starts leave with it.
type Process struct {
	cmd      *exec.Cmd
	tree     tree
	stdin    io.WriteCloser
	lines    chan []byte
	quit     chan struct{}
	exited   chan struct{}
	waitErr  error
	stopOnce sync.Once
}

// running lets a caller exiting mid-answer stop CLIs its signals never reach.
var running = struct {
	sync.Mutex
	procs map[*Process]struct{}
}{procs: map[*Process]struct{}{}}

// StopAll ends every CLI still answering.
func StopAll() {
	running.Lock()
	procs := make([]*Process, 0, len(running.procs))
	for proc := range running.procs {
		procs = append(procs, proc)
	}
	running.Unlock()
	for _, proc := range procs {
		proc.Stop()
	}
}

// Start reads a server's stderr too, since it may announce its address there.
func Start(command, dir string, server bool, vars map[string]string, probe ...string) (*Process, error) {
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return nil, errors.New("empty catalog command")
	}
	return StartArgs(fields[0], fields[1:], dir, server, vars, probe...)
}

// StartArgs is Start for a program path that may itself hold a space. probe
// goes last, so a profile cannot replace what the reader itself sets.
func StartArgs(name string, args []string, dir string, server bool, vars map[string]string, probe ...string) (*Process, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = os.Environ()
	for _, key := range slices.Sorted(maps.Keys(vars)) {
		cmd.Env = append(cmd.Env, key+"="+vars[key])
	}
	cmd.Env = append(cmd.Env, probe...)
	prepareTree(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if server {
		cmd.Stderr = cmd.Stdout
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	tree, err := adoptTree(cmd)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, err
	}
	proc := &Process{cmd: cmd, tree: tree, stdin: stdin, lines: make(chan []byte, 64), quit: make(chan struct{}), exited: make(chan struct{})}
	running.Lock()
	running.procs[proc] = struct{}{}
	running.Unlock()
	go proc.readLines(bufio.NewReaderSize(stdout, 1<<20))
	return proc, nil
}

func (p *Process) readLines(out *bufio.Reader) {
	for {
		line, err := out.ReadBytes('\n')
		if len(line) > 0 {
			select {
			case p.lines <- line:
			case <-p.quit:
			}
		}
		if err != nil {
			p.waitErr = p.cmd.Wait()
			close(p.lines)
			close(p.exited)
			return
		}
	}
}

func (p *Process) Next(ctx context.Context) ([]byte, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case line, ok := <-p.lines:
		if ok {
			return line, nil
		}
		if p.waitErr != nil {
			return nil, fmt.Errorf("exited before answering: %w", p.waitErr)
		}
		return nil, errors.New("exited before answering")
	}
}

func (p *Process) Send(line []byte) error {
	_, err := p.stdin.Write(append(line, '\n'))
	return err
}

func (p *Process) Stop() {
	p.stopOnce.Do(func() {
		close(p.quit)
		_ = p.stdin.Close()
		p.tree.term()
		p.awaitExit()
		// Whether or not the server went, a child it left can still be
		// running, so the whole tree ends here.
		p.tree.close()
		// The kill returns before the process is gone.
		p.awaitExit()
		running.Lock()
		delete(running.procs, p)
		running.Unlock()
	})
}

// awaitExit is bounded, since a child that left the tree can hold stdout open.
func (p *Process) awaitExit() {
	select {
	case <-p.exited:
	case <-time.After(2 * time.Second):
	}
}
