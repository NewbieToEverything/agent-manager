package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

func sessionsDir(env agentsession.Env) string {
	if home := env.Get("CODEX_HOME"); home != "" {
		return filepath.Join(home, "sessions")
	}
	home, err := env.HomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex", "sessions")
}

// candidates scans rollout-*.jsonl files, each whose first line is a
// session_meta record carrying the session id and the directory it ran in. A
// file older than the launch cannot be this session's.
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
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			return nil
		}
		id, metaCwd, err := meta(path)
		if err != nil {
			return err
		}
		if id == "" || agentsession.ResolvePath(metaCwd) != wantCwd || claimed[id] {
			return nil
		}
		cands = append(cands, agentsession.Candidate{ID: id, ModTime: info.ModTime()})
		return nil
	})
	return cands, err
}

// meta reads the session id and cwd from a rollout's first line.
func meta(path string) (id, cwd string, err error) {
	first, err := agentsession.FirstLine(path)
	if err != nil {
		return "", "", err
	}
	var line struct {
		Type    string `json:"type"`
		Payload struct {
			SessionID string `json:"session_id"`
			Cwd       string `json:"cwd"`
		} `json:"payload"`
	}
	if json.Unmarshal(first, &line) != nil || line.Type != "session_meta" || !agentsession.ValidSessionID(line.Payload.SessionID) {
		return "", "", nil
	}
	return line.Payload.SessionID, line.Payload.Cwd, nil
}

func conversations(q agentsession.Query) ([]agentsession.Candidate, error) {
	return candidates(sessionsDir(q.Env), q.Cwd, q.Since, q.Claimed)
}
