package cursor

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

// Cursor stores a chat under chats/<md5(path)>/<id>/meta.json. path is
// path.resolve of the process cwd, which does not walk symlinks, while the
// cwd a process inherits on macOS is already the real path. Both spellings
// are hashed so a session launched through /tmp still finds a store recorded
// under /private/tmp.
func configDir(env agentsession.Env) string {
	if dir := strings.TrimSpace(env.Get("CURSOR_CONFIG_DIR")); dir != "" {
		return dir
	}
	if dir := strings.TrimSpace(env.Get("XDG_CONFIG_HOME")); dir != "" {
		return filepath.Join(dir, "cursor")
	}
	home, err := env.HomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".cursor")
}

func chatBucket(path string) string {
	sum := md5.Sum([]byte(path))
	return hex.EncodeToString(sum[:])
}

func spellings(cwd string) []string {
	var paths []string
	add := func(path string) {
		if path == "" {
			return
		}
		for _, have := range paths {
			if have == path {
				return
			}
		}
		paths = append(paths, path)
	}
	add(cwd)
	if abs, err := filepath.Abs(cwd); err == nil {
		add(abs)
	}
	if resolved, err := filepath.EvalSymlinks(cwd); err == nil {
		add(resolved)
	}
	return paths
}

func buckets(cwd string) []string {
	seen := map[string]bool{}
	var buckets []string
	for _, path := range spellings(cwd) {
		bucket := chatBucket(path)
		if seen[bucket] {
			continue
		}
		seen[bucket] = true
		buckets = append(buckets, bucket)
	}
	return buckets
}

type chatMeta struct {
	CreatedAtMs int64  `json:"createdAtMs"`
	UpdatedAtMs int64  `json:"updatedAtMs"`
	Cwd         string `json:"cwd"`
}

var errMalformedMeta = errors.New("meta.json is not the object cursor-agent writes")

func readMeta(path string) (chatMeta, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return chatMeta{}, err
	}
	var meta chatMeta
	if err := json.Unmarshal(data, &meta); err != nil {
		return chatMeta{}, errMalformedMeta
	}
	return meta, nil
}

// byUpdate ranks a chat by updatedAtMs, which is what a resume touches.
// A launch ranks by createdAtMs so the first chat written after it wins.
func candidates(root, cwd string, cutoff time.Time, claimed map[string]bool, byUpdate bool) ([]agentsession.Candidate, error) {
	if root == "" {
		return nil, os.ErrNotExist
	}
	want := agentsession.ResolvePath(cwd)
	chats := filepath.Join(root, "chats")
	var cands []agentsession.Candidate
	for _, bucket := range buckets(cwd) {
		entries, err := os.ReadDir(filepath.Join(chats, bucket))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}
			id := entry.Name()
			if !agentsession.ValidSessionID(id) || claimed[id] {
				continue
			}
			meta, err := readMeta(filepath.Join(chats, bucket, id, "meta.json"))
			if errors.Is(err, fs.ErrNotExist) || errors.Is(err, errMalformedMeta) {
				continue
			}
			if err != nil {
				return nil, err
			}
			if meta.Cwd == "" || meta.CreatedAtMs <= 0 || agentsession.ResolvePath(meta.Cwd) != want {
				continue
			}
			created := time.UnixMilli(meta.CreatedAtMs)
			when := created
			if byUpdate && meta.UpdatedAtMs > 0 {
				when = time.UnixMilli(meta.UpdatedAtMs)
			}
			if !byUpdate && created.Before(cutoff) {
				continue
			}
			cands = append(cands, agentsession.Candidate{ID: id, ModTime: when})
		}
	}
	return cands, nil
}

func conversations(q agentsession.Query) ([]agentsession.Candidate, error) {
	return candidates(configDir(q.Env), q.Cwd, q.Since, q.Claimed, q.Since.IsZero())
}
