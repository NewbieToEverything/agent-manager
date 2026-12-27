package claude

import (
	"encoding/json"
	"path/filepath"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

// transcriptPath is the session transcript Claude Code keeps for one
// conversation: unlike the pane, which Claude repaints in place and tmux
// holds no history for, the transcript has the whole exchange.
func transcriptPath(env agentsession.Env, cwd, sessionID string) (string, error) {
	configDir := env.Get("CLAUDE_CONFIG_DIR")
	if configDir == "" {
		home, err := env.HomeDir()
		if err != nil {
			return "", err
		}
		configDir = filepath.Join(home, ".claude")
	}
	return filepath.Join(configDir, "projects", projectSlug(agentsession.ResolvePath(cwd)), sessionID+".jsonl"), nil
}

// projectSlug names the per-directory folder Claude Code files a
// transcript under: the resolved working directory with every character
// outside [A-Za-z0-9] turned into a dash.
func projectSlug(path string) string {
	slug := []rune(path)
	for i, r := range slug {
		alnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !alnum {
			slug[i] = '-'
		}
	}
	return string(slug)
}

type transcriptEntry struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	IsMeta      bool   `json:"isMeta"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

// transcriptTail reads the newest prompt and reply from a session
// transcript: the last user text cleanUser keeps (it returns the text to
// use, or "" to step past that entry) and the last assistant text block.
// ok is false when the transcript cannot be read at all.
func transcriptTail(path string, cleanUser func(string) string) (prompt, reply string, ok bool) {
	lines, ok := agentsession.TailLines(path)
	if !ok {
		return "", "", false
	}
	for _, line := range lines {
		var entry transcriptEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			continue
		}
		if entry.IsSidechain || entry.IsMeta {
			continue
		}
		text := agentsession.ContentText(entry.Message.Content)
		if text == "" {
			continue
		}
		switch entry.Type {
		case "user":
			if cleaned := cleanUser(text); cleaned != "" {
				prompt = cleaned
			}
		case "assistant":
			reply = text
		}
	}
	return prompt, reply, true
}

func launchTranscriptPath(launch agentsession.Launch, id string) (string, error) {
	return transcriptPath(launch.Env, launch.Cwd, id)
}

func saved(id string, launch agentsession.Launch) (bool, error) {
	return agentsession.FileSaved(transcriptPath(launch.Env, launch.Cwd, id))
}
