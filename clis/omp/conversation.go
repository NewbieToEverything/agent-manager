package omp

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/clis/pi"
	"github.com/YoanWai/agent-manager/internal/agentsession"
)

// sessionsDir is where omp keeps one directory of session files per working
// directory: ~/.omp/agent/sessions, or $PI_CODING_AGENT_DIR/sessions.
func sessionsDir(env agentsession.Env) string {
	agentDir := env.Get("PI_CODING_AGENT_DIR")
	if agentDir == "" {
		home, err := env.HomeDir()
		if err != nil {
			return ""
		}
		agentDir = filepath.Join(home, ".omp", "agent")
	}
	return filepath.Join(agentDir, "sessions")
}

// capture reads the breadcrumb omp keeps for the terminal it runs in,
// terminal-sessions/<tty> next to the sessions root ("/dev/pts/3" is
// "pts-3"): the cwd, then the session file, then "fresh" until that file is
// written. omp writes a session file only once the first reply lands, so in
// a shared directory the first file to appear can belong to a later launch;
// the breadcrumb names this pane's own. It counts only when written at or
// after launch, with no clock slack: a pane can inherit a tty number from one
// that just closed, and that pane's breadcrumb predates this launch. omp
// writes it after the manager stamps the launch, on the same clock. The
// session it names may be older than the launch, when the user opened an
// existing conversation. Without a usable breadcrumb nothing is bound, and
// revive falls back to omp's picker.
func capture(root, cwd, terminal string, launchedAt time.Time, claimed map[string]bool) (string, bool) {
	name, ok := strings.CutPrefix(terminal, "/dev/")
	if root == "" || !ok || name == "" {
		return "", false
	}
	crumb := filepath.Join(filepath.Dir(root), "terminal-sessions", strings.ReplaceAll(name, "/", "-"))
	info, err := os.Stat(crumb)
	if err != nil || info.ModTime().Before(launchedAt) {
		return "", false
	}
	data, err := os.ReadFile(crumb)
	if err != nil {
		return "", false
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) < 2 || agentsession.ResolvePath(lines[0]) != agentsession.ResolvePath(cwd) || lines[1] == "" {
		return "", false
	}
	for _, extra := range lines[2:] {
		if extra == "fresh" {
			return "", false
		}
	}
	id, sessionCwd, _, err := meta(lines[1])
	if err != nil || id == "" || agentsession.ResolvePath(sessionCwd) != agentsession.ResolvePath(cwd) || claimed[id] {
		return "", false
	}
	return id, true
}

// candidates reads the session files one level under each directory in
// root. The directory next to each file with the same stem holds that
// session's artifacts, subagent logs included, so it is not descended into.
// omp writes a session file only once the first reply lands, so a fresh
// launch has nothing to capture until then.
func candidates(root, cwd string, cutoff time.Time, claimed map[string]bool) ([]agentsession.Candidate, error) {
	if root == "" {
		return nil, os.ErrNotExist
	}
	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	wantCwd := agentsession.ResolvePath(cwd)
	var cands []agentsession.Candidate
	for _, dir := range dirs {
		if !dir.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, dir.Name()))
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".jsonl") {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return nil, err
			}
			if info.ModTime().Before(cutoff) {
				continue
			}
			id, sessionCwd, created, err := meta(filepath.Join(root, dir.Name(), entry.Name()))
			if err != nil {
				return nil, err
			}
			if id == "" || created.Before(cutoff) || agentsession.ResolvePath(sessionCwd) != wantCwd || claimed[id] {
				continue
			}
			cands = append(cands, agentsession.Candidate{ID: id, ModTime: info.ModTime()})
		}
	}
	return cands, nil
}

// meta reads the session header. omp 18 opens every file with a fixed
// title slot record and writes the header second, so the first two lines
// are read and the one typed "session" wins.
func meta(path string) (id, cwd string, created time.Time, err error) {
	file, err := os.Open(path)
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer func() {
		if closeErr := file.Close(); err == nil {
			err = closeErr
		}
	}()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for i := 0; i < 2 && scanner.Scan(); i++ {
		var header struct {
			Type      string `json:"type"`
			ID        string `json:"id"`
			Cwd       string `json:"cwd"`
			Timestamp string `json:"timestamp"`
		}
		if json.Unmarshal(scanner.Bytes(), &header) != nil || header.Type != "session" {
			continue
		}
		stamp, parseErr := time.Parse(time.RFC3339Nano, header.Timestamp)
		if parseErr != nil || !agentsession.ValidSessionID(header.ID) || header.Cwd == "" {
			return "", "", time.Time{}, nil
		}
		return header.ID, header.Cwd, stamp, nil
	}
	return "", "", time.Time{}, agentsession.ScanErr(scanner)
}

// store lists omp's session files, and captures from the breadcrumb of the
// session's own terminal instead.
type store struct{ agentsession.Listing }

func (store) Capture(launch agentsession.Launch, launchedAt time.Time, claimed map[string]bool, terminal string) (string, bool) {
	return capture(sessionsDir(launch.Env), launch.Cwd, terminal, launchedAt, claimed)
}

func conversations(q agentsession.Query) ([]agentsession.Candidate, error) {
	return candidates(sessionsDir(q.Env), q.Cwd, q.Since, q.Claimed)
}

func transcriptPath(launch agentsession.Launch, id string) (string, error) {
	return pi.SessionFile(sessionsDir(launch.Env), launch.Cwd, id)
}

func transcriptTail(path string, cleanUser func(string) string) (prompt, reply string, ok bool) {
	return pi.TranscriptTail(path, cleanUser, injected)
}

// injected reports a user message omp wrote itself: the steering it attributes
// to the agent, and synthetic ones.
func injected(record []byte) bool {
	var entry struct {
		Message struct {
			Attribution string `json:"attribution"`
			Synthetic   bool   `json:"synthetic"`
		} `json:"message"`
	}
	return json.Unmarshal(record, &entry) == nil && (entry.Message.Attribution == "agent" || entry.Message.Synthetic)
}
