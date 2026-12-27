package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/sqliteuri"
)

func stateDir(env agentsession.Env) string {
	home, err := env.HomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

// candidates reads agy's own conversation index. A row is written when the
// first prompt is sent, with a zero last_modified_time until that turn ends,
// so a conversation becomes a candidate once it has a turn behind it. Subagent
// conversations share the workspace and are left out.
func candidates(root, cwd string, cutoff time.Time, claimed map[string]bool) ([]agentsession.Candidate, error) {
	if root == "" {
		return nil, os.ErrNotExist
	}
	wantCwd := agentsession.ResolvePath(cwd)
	startedInCwd, err := startedIn(root, wantCwd)
	if err != nil {
		return nil, err
	}
	db, err := sqliteuri.OpenReadOnly(filepath.Join(root, "conversation_summaries.db"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, `
		SELECT conversation_id, workspace_uris, last_modified_time
		FROM conversation_summaries
		WHERE parent_conversation_id = '' AND nesting_depth = 0`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var cands []agentsession.Candidate
	for rows.Next() {
		var id, workspaces string
		var modified time.Time
		if err := rows.Scan(&id, &workspaces, &modified); err != nil {
			return nil, err
		}
		if !agentsession.ValidSessionID(id) || claimed[id] || modified.IsZero() || modified.Before(cutoff) {
			continue
		}
		if !ranIn(workspaces, id, wantCwd, startedInCwd) {
			continue
		}
		cands = append(cands, agentsession.Candidate{ID: id, ModTime: modified})
	}
	return cands, rows.Err()
}

// ranIn reports whether a conversation belongs to cwd. A launch records its
// cwd as the only workspace; one given --add-dir lists every directory sorted,
// with nothing marking the cwd, so it matches none. A conversation that
// started behind the trust prompt records no workspace at all, and only agy's
// own map from each directory to the conversation it last started there ties
// it to cwd.
func ranIn(workspaces, id, cwd string, startedInCwd map[string]bool) bool {
	if workspaces == "" {
		return startedInCwd[id]
	}
	var uris []string
	if json.Unmarshal([]byte(workspaces), &uris) != nil || len(uris) != 1 {
		return false
	}
	parsed, err := url.Parse(uris[0])
	if err != nil || parsed.Scheme != "file" {
		return false
	}
	return agentsession.ResolvePath(fileURIPath(parsed)) == cwd
}

// startedIn is the conversation agy last started in cwd, once per spelling of
// the directory agy keyed it under.
func startedIn(root, cwd string) (map[string]bool, error) {
	data, err := os.ReadFile(filepath.Join(root, "cache", "last_conversations.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var byDir map[string]string
	if err := json.Unmarshal(data, &byDir); err != nil {
		return nil, err
	}
	started := map[string]bool{}
	for dir, id := range byDir {
		if agentsession.ResolvePath(dir) == cwd {
			started[id] = true
		}
	}
	return started, nil
}

// heldBy reads the presence lock Antigravity holds for its conversation,
// antigravity-cli/presence/<id>.lock.
func heldBy(path string) string {
	dir := filepath.Dir(path)
	if filepath.Ext(path) == ".lock" && filepath.Base(dir) == "presence" && filepath.Base(filepath.Dir(dir)) == "antigravity-cli" {
		return strings.TrimSuffix(filepath.Base(path), ".lock")
	}
	return ""
}

func conversations(q agentsession.Query) ([]agentsession.Candidate, error) {
	return candidates(stateDir(q.Env), q.Cwd, q.Since, q.Claimed)
}

func current(look conversation.Following) (string, error) {
	return conversation.Held(look.Agent, heldBy)
}
