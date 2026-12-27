package opencode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

// scanLimit caps how many of the most-recent sessions we inspect per
// capture. `opencode session list` is newest-first, so a just-launched
// session sits near the top; scanning further only spends process spawns.
const scanLimit = 40

// cliTimeout bounds each opencode subprocess so a hung CLI cannot stall the
// poll loop.
const cliTimeout = 15 * time.Second

// run runs an opencode subcommand from cwd and returns its stdout.
// Reading ids and metadata from opencode's own CLI keeps capture working
// when opencode changes its private on-disk storage layout between releases,
// which a hardcoded store path does not survive. The command runs in cwd
// because `opencode session list` is scoped to the calling directory's
// project, so a session's own conversations only surface from its cwd.
func run(cwd string, env agentsession.Env, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	cmd := env.Command(ctx, "opencode", args...)
	cmd.Dir = cwd
	return cmd.Output()
}

// listEntry is one row of `opencode session list --format json`, newest first,
// which carries every field capture, snapshot and recapture read in one
// subprocess. The rows are the same from OpenCode 1.0 through 2.x, where
// `export` moved under `session` and its info block changed shape. Created and
// Updated are Unix timestamps in milliseconds, verified against the real CLI.
type listEntry struct {
	ID        string `json:"id"`
	Directory string `json:"directory"`
	Created   int64  `json:"created"`
	Updated   int64  `json:"updated"`
}

// A package variable so tests substitute canned output.
var sessionList = func(cwd string, env agentsession.Env) ([]listEntry, error) {
	out, err := run(cwd, env, "session", "list", "--format", "json", "--standalone")
	if err != nil {
		return nil, agentsession.ListError(err, out)
	}
	var entries []listEntry
	if err := json.Unmarshal(out, &entries); err != nil {
		return nil, agentsession.ListError(err, out)
	}
	return entries, nil
}

// capture finds the conversation opencode minted for a session launched in
// cwd, reading ids and metadata from opencode's public CLI rather than its
// private storage. It inspects the most-recent sessions, keeps those whose
// directory matches and that were created at or after launch, and returns the
// earliest such conversation not already claimed.
func capture(cwd string, env agentsession.Env, launchedAt time.Time, claimed map[string]bool) (string, bool) {
	entries, err := sessionList(cwd, env)
	if err != nil {
		return "", false
	}
	cutoff := launchedAt.Add(-agentsession.ClockSlack)
	wantCwd := agentsession.ResolvePath(cwd)
	var cands []agentsession.Candidate
	for i, e := range entries {
		if i >= scanLimit {
			break
		}
		created := time.UnixMilli(e.Created)
		if !agentsession.ValidSessionID(e.ID) || claimed[e.ID] || agentsession.ResolvePath(e.Directory) != wantCwd || created.Before(cutoff) {
			continue
		}
		cands = append(cands, agentsession.Candidate{ID: e.ID, ModTime: created})
	}
	return agentsession.Earliest(cands)
}

func snapshot(cwd string, env agentsession.Env) (map[string]int64, error) {
	entries, err := sessionList(cwd, env)
	if err != nil {
		return nil, err
	}
	wantCwd := agentsession.ResolvePath(cwd)
	snapshot := map[string]int64{}
	for _, e := range entries {
		if e.ID == "" || agentsession.ResolvePath(e.Directory) != wantCwd {
			continue
		}
		snapshot[e.ID] = e.Updated * int64(time.Millisecond)
	}
	return snapshot, nil
}

// recapture is the snapshot's counterpart: the same one-subprocess list,
// admitting the conversation whose update time outran the snapshot.
func recapture(cwd string, env agentsession.Env, snapshot map[string]int64, claimed map[string]bool) []agentsession.Candidate {
	entries, err := sessionList(cwd, env)
	if err != nil {
		return nil
	}
	wantCwd := agentsession.ResolvePath(cwd)
	var cands []agentsession.Candidate
	for _, e := range entries {
		if e.ID == "" || claimed[e.ID] || agentsession.ResolvePath(e.Directory) != wantCwd {
			continue
		}
		updated := e.Updated * int64(time.Millisecond)
		if !agentsession.AfterSnapshot(snapshot, e.ID, updated) {
			continue
		}
		cands = append(cands, agentsession.Candidate{ID: e.ID, ModTime: time.Unix(0, updated)})
	}
	return cands
}

// store reads opencode's conversations through its own session list, which has
// each one's creation apart from its last update.
type store struct{}

func (store) Capture(launch agentsession.Launch, launchedAt time.Time, claimed map[string]bool, _ string) (string, bool) {
	return capture(launch.Cwd, launch.Env, launchedAt, claimed)
}

func (store) Snapshot(launch agentsession.Launch) (map[string]int64, error) {
	return snapshot(launch.Cwd, launch.Env)
}

func (store) Recapture(launch agentsession.Launch, snapshot map[string]int64, claimed map[string]bool) (string, bool) {
	return agentsession.Only(recapture(launch.Cwd, launch.Env, snapshot, claimed))
}

// A package variable so tests can substitute a timeout.
var sessionGet = func(cwd string, env agentsession.Env, id string) ([]byte, error) {
	return run(cwd, env, "api", "--standalone", "session.get", "--param", "sessionID="+id)
}

// saved asks for the conversation by id, since the list leaves out those of
// other projects and the global one.
func saved(id string, launch agentsession.Launch) (bool, error) {
	found, err := savedIn(launch.Cwd, launch.Env, id)
	if err != nil {
		return false, fmt.Errorf("cannot read the conversations opencode saved: %w", err)
	}
	return found, nil
}

func savedIn(cwd string, env agentsession.Env, id string) (bool, error) {
	out, err := sessionGet(cwd, env, id)
	if err != nil {
		if sessionNotFound(err, out) {
			return false, nil
		}
		return false, agentsession.ListError(err, out)
	}
	var answer struct {
		Data *struct {
			ID       string `json:"id"`
			Location *struct {
				Directory string `json:"directory"`
			} `json:"location"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &answer); err != nil {
		return false, agentsession.ListError(err, out)
	}
	if answer.Data == nil || answer.Data.ID == "" || answer.Data.Location == nil || answer.Data.Location.Directory == "" {
		return false, agentsession.ListError(errors.New("session.get returned an unexpected response"), nil)
	}
	return answer.Data.ID == id && agentsession.ResolvePath(answer.Data.Location.Directory) == agentsession.ResolvePath(cwd), nil
}

func sessionNotFound(err error, out []byte) bool {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	var answer struct {
		Tag string `json:"_tag"`
	}
	return json.Unmarshal(out, &answer) == nil && answer.Tag == "SessionNotFoundError"
}

// fork copies a conversation through opencode's API, since its interactive
// command cannot fork, and the launch opens the copy by id.
func fork(launch agentsession.Launch, sourceID string) (string, error) {
	out, err := run(launch.Cwd, launch.Env, "api", "session.fork", "--standalone", "--param", "sessionID="+sourceID, "--data", "{}")
	if err != nil {
		return "", fmt.Errorf("opencode could not fork %s: %w", sourceID, err)
	}
	var answer struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(out, &answer); err != nil {
		return "", fmt.Errorf("opencode answered the fork of %s with %q: %w", sourceID, strings.TrimSpace(string(out)), err)
	}
	if !strings.HasPrefix(answer.Data.ID, "ses_") || !agentsession.ValidSessionID(answer.Data.ID) {
		return "", fmt.Errorf("opencode named the fork of %s %q", sourceID, answer.Data.ID)
	}
	return answer.Data.ID, nil
}
