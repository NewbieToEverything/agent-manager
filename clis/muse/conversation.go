package muse

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/conversation"
)

func sessionsDir(env agentsession.Env) string {
	root := env.Get("XDG_DATA_HOME")
	if root == "" {
		home, err := env.HomeDir()
		if err != nil {
			return ""
		}
		root = filepath.Join(home, ".local", "share")
	}
	return filepath.Join(root, "muse", "sessions")
}

func candidates(root, cwd string, cutoff time.Time, claimed map[string]bool) ([]agentsession.Candidate, error) {
	if root == "" {
		return nil, os.ErrNotExist
	}
	wantCwd := agentsession.ResolvePath(cwd)
	var cands []agentsession.Candidate
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "subagent" {
			return filepath.SkipDir
		}
		if d.IsDir() || d.Name() != "session.jsonl" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			return nil
		}
		id, workspace, created, err := meta(path)
		if err != nil {
			return err
		}
		if id == "" || created.Before(cutoff) || agentsession.ResolvePath(workspace) != wantCwd || claimed[id] {
			return nil
		}
		cands = append(cands, agentsession.Candidate{ID: id, ModTime: info.ModTime()})
		return nil
	})
	return cands, err
}

// Permission records can precede the session metadata.
func meta(path string) (id, cwd string, created time.Time, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", time.Time{}, err
	}
	defer func() {
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
	}()
	scanner := bufio.NewScanner(io.LimitReader(f, 1024*1024))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		var record struct {
			Stream struct {
				Kind string `json:"kind"`
				ID   string `json:"id"`
			} `json:"stream"`
			RecordedAt  int64  `json:"recorded_at"`
			PayloadType string `json:"payload_type"`
			Payload     struct {
				Record struct {
					Workspace string `json:"workspace_root"`
				} `json:"record"`
			} `json:"payload"`
		}
		if json.Unmarshal(scanner.Bytes(), &record) != nil {
			continue
		}
		if record.PayloadType != "runtime.session.metadata" {
			continue
		}
		if record.Stream.Kind != "session" || record.Stream.ID == "" || record.Payload.Record.Workspace == "" || record.RecordedAt <= 0 {
			return "", "", time.Time{}, nil
		}
		return record.Stream.ID, record.Payload.Record.Workspace, time.UnixMicro(record.RecordedAt), nil
	}
	return "", "", time.Time{}, agentsession.ScanErr(scanner)
}

// The session.fork.created record that opens a fork's log carries no time, so
// the cutoff falls on the log's mtime.
func forks(root, sourceID string, cutoff time.Time) ([]string, error) {
	if root == "" {
		return nil, os.ErrNotExist
	}
	var forks []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "subagent" {
			return filepath.SkipDir
		}
		if d.IsDir() || d.Name() != "session.jsonl" {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			return nil
		}
		first, err := agentsession.FirstLine(path)
		if err != nil {
			return err
		}
		var record struct {
			PayloadType string `json:"payload_type"`
			Payload     struct {
				Fork   string `json:"fork_session_id"`
				Source string `json:"source_session_id"`
			} `json:"payload"`
		}
		if json.Unmarshal(first, &record) != nil || record.PayloadType != "session.fork.created" ||
			record.Payload.Source != sourceID || record.Payload.Fork == "" {
			return nil
		}
		forks = append(forks, record.Payload.Fork)
		return nil
	})
	return forks, err
}

// heldBy reads the files Muse holds open for its current session alone: the
// session's entry in its local registry, muse/sessions/<id>.json, or, when
// that registry is unavailable, the lock in the session's own directory,
// sessions/<date>/<id>/.session.lock.
func heldBy(path string) string {
	dir := filepath.Dir(path)
	if filepath.Base(path) == ".session.lock" && strings.Contains(path, "/muse/sessions/") {
		return filepath.Base(dir)
	}
	if filepath.Ext(path) == ".json" && filepath.Base(dir) == "sessions" && filepath.Base(filepath.Dir(dir)) == "muse" {
		return strings.TrimSuffix(filepath.Base(path), ".json")
	}
	return ""
}

func conversations(q agentsession.Query) ([]agentsession.Candidate, error) {
	return candidates(sessionsDir(q.Env), q.Cwd, q.Since, q.Claimed)
}

func forksOf(launch agentsession.Launch, id string, since time.Time) ([]string, error) {
	return forks(sessionsDir(launch.Env), id, since)
}

func current(look conversation.Following) (string, error) {
	return conversation.Held(look.Agent, heldBy)
}
