package kiro

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

const cliTimeout = 15 * time.Second

// workspaceSessions is one envelope of `kiro-cli chat --list-sessions -f json`:
// the sessions Kiro keeps for one working directory.
type workspaceSessions struct {
	Cwd      string    `json:"cwd"`
	Sessions []session `json:"sessions"`
}

type session struct {
	SessionID string    `json:"sessionId"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// The list is scoped to the calling directory, so it runs in the session's
// cwd. A package variable so tests substitute canned output.
var sessionList = func(cwd string, env agentsession.Env) ([]workspaceSessions, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	cmd := env.Command(ctx, "kiro-cli", "chat", "--list-sessions", "-f", "json")
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("kiro-cli chat --list-sessions: %w", agentsession.ListError(err, out))
	}
	workspaces, err := parseSessions(out)
	if err != nil {
		return nil, fmt.Errorf("kiro-cli chat --list-sessions: %w", agentsession.ListError(err, out))
	}
	return workspaces, nil
}

func parseSessions(out []byte) ([]workspaceSessions, error) {
	var workspaces []workspaceSessions
	if err := json.Unmarshal(out, &workspaces); err != nil {
		return nil, fmt.Errorf("printed no session list: %w", err)
	}
	return workspaces, nil
}

// candidates ranks each session by updatedAt, which Kiro sets when it
// lists a new session and moves with every turn. The list carries no
// creation time.
func candidates(cwd string, env agentsession.Env, cutoff time.Time, claimed map[string]bool) ([]agentsession.Candidate, error) {
	workspaces, err := sessionList(cwd, env)
	if err != nil {
		return nil, err
	}
	want := agentsession.ResolvePath(cwd)
	var cands []agentsession.Candidate
	for _, workspace := range workspaces {
		if agentsession.ResolvePath(workspace.Cwd) != want {
			continue
		}
		for _, session := range workspace.Sessions {
			if !agentsession.ValidSessionID(session.SessionID) || claimed[session.SessionID] || session.UpdatedAt.Before(cutoff) {
				continue
			}
			cands = append(cands, agentsession.Candidate{ID: session.SessionID, ModTime: session.UpdatedAt})
		}
	}
	return cands, nil
}

func conversations(q agentsession.Query) ([]agentsession.Candidate, error) {
	return candidates(q.Cwd, q.Env, q.Since, q.Claimed)
}
