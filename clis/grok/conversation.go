package grok

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/conversation"
)

func homeDir(env agentsession.Env) string {
	if home := env.Get("GROK_HOME"); home != "" {
		return home
	}
	home, err := env.HomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".grok")
}

// savedIn matches the cwd summary.json records, not its folder's encoding.
func savedIn(home, cwd, id string) (bool, error) {
	if home == "" {
		return false, errors.New("cannot find the grok home")
	}
	summaries, err := filepath.Glob(filepath.Join(home, "sessions", "*", id, "summary.json"))
	if err != nil {
		return false, err
	}
	wantCwd := agentsession.ResolvePath(cwd)
	for _, path := range summaries {
		data, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		var summary struct {
			Info struct {
				ID  string `json:"id"`
				Cwd string `json:"cwd"`
			} `json:"info"`
		}
		if err := json.Unmarshal(data, &summary); err != nil {
			return false, fmt.Errorf("%s: %w", path, err)
		}
		if summary.Info.ID == id && agentsession.ResolvePath(summary.Info.Cwd) == wantCwd {
			return true, nil
		}
	}
	return false, nil
}

// log follows grok's unified log, where every line a session writes
// carries the process's pid and the conversation's sid. The last sid a pid
// wrote is the conversation it is on: grok logs a new or cleared
// conversation, a fork and a cold resume as it switches, and a warm resume
// at the next turn.
type log struct {
	path   string
	file   os.FileInfo
	offset int64
	last   string
}

func logPath(env agentsession.Env) (string, error) {
	home := homeDir(env)
	if home == "" {
		return "", errors.New("cannot find the grok home")
	}
	return filepath.Join(home, "logs", "unified.jsonl"), nil
}

func (g *log) conversation(env agentsession.Env, agent conversation.Agent, since time.Time) (string, error) {
	if !agent.Ended && conversation.Alive(agent.PID) {
		running, err := agent.Running()
		if err != nil || !running {
			return "", err
		}
	}
	path, err := logPath(env)
	if err != nil {
		return "", err
	}
	file, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if path != g.path || g.file == nil || !os.SameFile(g.file, info) || info.Size() < g.offset {
		*g = log{path: path}
	}
	g.file = info
	if _, err := file.Seek(g.offset, io.SeekStart); err != nil {
		return "", err
	}
	unread, err := io.ReadAll(file)
	if err != nil {
		return "", err
	}
	// A line grok is still writing is read whole on a later poll.
	complete := bytes.LastIndexByte(unread, '\n') + 1
	g.offset += int64(complete)
	for line := range bytes.SplitSeq(unread[:complete], []byte("\n")) {
		var entry struct {
			Time time.Time `json:"ts"`
			PID  int       `json:"pid"`
			SID  string    `json:"sid"`
		}
		if json.Unmarshal(line, &entry) != nil || entry.PID != agent.PID || entry.SID == "" || entry.Time.IsZero() || entry.Time.Before(since) {
			continue
		}
		if agent.Ended && entry.Time.After(agent.Recorded) {
			continue
		}
		g.last = entry.SID
	}
	return g.last, nil
}

func saved(id string, launch agentsession.Launch) (bool, error) {
	return savedIn(homeDir(launch.Env), launch.Cwd, id)
}

// readFrom is the launch a log is read for, so each keeps its own place in it.
type readFrom struct {
	pid   int
	since int64
}

func current(look conversation.Following) (string, error) {
	kept := conversation.Kept[log](look.Reader, readFrom{look.Agent.PID, look.Since.UnixNano()})
	return kept.conversation(look.Env, look.Agent, look.Since)
}
