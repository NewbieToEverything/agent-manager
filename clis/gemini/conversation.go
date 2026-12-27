package gemini

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

func tmpDir(env agentsession.Env) string {
	home := env.Get("GEMINI_CLI_HOME")
	if home == "" {
		var err error
		if home, err = env.HomeDir(); err != nil {
			return ""
		}
	}
	return filepath.Join(home, ".gemini", "tmp")
}

// projectHash mirrors gemini's per-project key, the hex sha256 of the
// resolved working directory. Session files record it in their header, so a
// conversation can be matched to its directory without relying on the
// per-project folder name, which gemini does not derive consistently.
func projectHash(cwd string) string {
	sum := sha256.Sum256([]byte(agentsession.ResolvePath(cwd)))
	return hex.EncodeToString(sum[:])
}

// meta reads the session id and project hash from a gemini session file's
// first line.
func meta(path string) (id, projectHash string, err error) {
	first, err := agentsession.FirstLine(path)
	if err != nil {
		return "", "", err
	}
	var header struct {
		SessionID   string `json:"sessionId"`
		ProjectHash string `json:"projectHash"`
	}
	if json.Unmarshal(first, &header) != nil || !agentsession.ValidSessionID(header.SessionID) {
		return "", "", nil
	}
	return header.SessionID, header.ProjectHash, nil
}

// candidates matches the project hash gemini records for cwd among its session
// files. A fork via `gemini --session-file` names its own id, so its file is
// found the same way.
func candidates(root, cwd string, cutoff time.Time, claimed map[string]bool) ([]agentsession.Candidate, error) {
	if root == "" {
		return nil, os.ErrNotExist
	}
	wantHash := projectHash(cwd)
	var cands []agentsession.Candidate
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		name := d.Name()
		if !strings.HasPrefix(name, "session-") || !strings.HasSuffix(name, ".jsonl") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.ModTime().Before(cutoff) {
			return nil
		}
		id, hash, err := meta(path)
		if err != nil {
			return err
		}
		if id == "" || hash != wantHash || claimed[id] {
			return nil
		}
		cands = append(cands, agentsession.Candidate{ID: id, ModTime: info.ModTime()})
		return nil
	})
	return cands, err
}

func sessionFileIn(root, id string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("cannot resolve the gemini home directory")
	}
	prefix := id
	if len(prefix) > 8 {
		prefix = prefix[:8]
	}
	var found string
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || found != "" {
			return nil
		}
		name := d.Name()
		if !strings.HasPrefix(name, "session-") || !strings.HasSuffix(name, ".jsonl") {
			return nil
		}
		if !strings.Contains(name, prefix) {
			return nil
		}
		if sessionID, _, _ := meta(path); sessionID == id {
			found = path
		}
		return nil
	})
	if found == "" {
		return "", fmt.Errorf("no gemini session file found for conversation %s", id)
	}
	return found, nil
}

func conversations(q agentsession.Query) ([]agentsession.Candidate, error) {
	return candidates(tmpDir(q.Env), q.Cwd, q.Since, q.Claimed)
}

// sessionFile locates the on-disk file holding a conversation, so a fork can
// hand it to `gemini --session-file`.
func sessionFile(launch agentsession.Launch, id string) (string, error) {
	return sessionFileIn(tmpDir(launch.Env), id)
}
