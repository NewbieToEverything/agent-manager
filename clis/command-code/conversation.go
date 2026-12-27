package commandcode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

func projectsDir(env agentsession.Env) string {
	home, err := env.HomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".commandcode", "projects")
}

// candidates walks the per-project folders. Each transcript's first line is a
// session record carrying the id and the working directory, which saves
// guessing cmd's project folder naming.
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
		if !strings.HasSuffix(name, ".jsonl") || strings.Contains(name, ".checkpoints.") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			return nil
		}
		id, sessionCwd, err := meta(path)
		if err != nil {
			return err
		}
		if id == "" || agentsession.ResolvePath(sessionCwd) != wantCwd || claimed[id] {
			return nil
		}
		cands = append(cands, agentsession.Candidate{ID: id, ModTime: info.ModTime()})
		return nil
	})
	return cands, err
}

func meta(path string) (id, cwd string, err error) {
	first, err := agentsession.FirstLine(path)
	if err != nil {
		return "", "", err
	}
	var line struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		SessionID string `json:"sessionId"`
		Cwd       string `json:"cwd"`
	}
	if json.Unmarshal(first, &line) != nil || line.Type != "session" {
		return "", "", nil
	}
	// A forked transcript keeps the parent's id in "id" and mints its own in
	// "sessionId" (cmd 1.32.2); prefer it so a fork is never mistaken for its
	// parent, whose id is already claimed.
	if agentsession.ValidSessionID(line.SessionID) {
		return line.SessionID, line.Cwd, nil
	}
	if !agentsession.ValidSessionID(line.ID) {
		return "", "", nil
	}
	return line.ID, line.Cwd, nil
}

func conversations(q agentsession.Query) ([]agentsession.Candidate, error) {
	return candidates(projectsDir(q.Env), q.Cwd, q.Since, q.Claimed)
}
