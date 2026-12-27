package pi

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

// sessionsDir is where pi keeps one directory of session files per working
// directory: $PI_CODING_AGENT_SESSION_DIR, else sessions under
// $PI_CODING_AGENT_DIR or ~/.pi/agent, as pi --help documents them.
func sessionsDir(env agentsession.Env) string {
	if dir := env.Get("PI_CODING_AGENT_SESSION_DIR"); dir != "" {
		return dir
	}
	agentDir := env.Get("PI_CODING_AGENT_DIR")
	if agentDir == "" {
		home, err := env.HomeDir()
		if err != nil {
			return ""
		}
		agentDir = filepath.Join(home, ".pi", "agent")
	}
	return filepath.Join(agentDir, "sessions")
}

// cwdKey is the directory pi and omp file one working directory under.
// Pi strips one leading separator, then turns /, \ and : into dashes, so a
// Windows drive letter does not stay a colon in the name.
func cwdKey(cwd string) string {
	resolved := agentsession.ResolvePath(cwd)
	resolved = strings.TrimPrefix(resolved, "/")
	resolved = strings.TrimPrefix(resolved, `\`)
	encoded := strings.NewReplacer("/", "-", `\`, "-", ":", "-").Replace(resolved)
	return "--" + encoded + "--"
}

// SessionFile is the session file pi or omp wrote for sessionID: under
// root, a directory named for the resolved working directory
// ("--private-tmp-work--"), holding <timestamp>_<id>.jsonl.
func SessionFile(root, cwd, sessionID string) (string, error) {
	if root == "" {
		return "", os.ErrNotExist
	}
	dir := filepath.Join(root, cwdKey(cwd))
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), "_"+sessionID+".jsonl") {
			return filepath.Join(dir, entry.Name()), nil
		}
	}
	return "", os.ErrNotExist
}

// fileEntry is one record of the session file pi and omp share: messages
// carry a role and a content list.
type fileEntry struct {
	Type    string `json:"type"`
	Message struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

func transcriptTail(path string, cleanUser func(string) string) (prompt, reply string, ok bool) {
	return TranscriptTail(path, cleanUser, func([]byte) bool { return false })
}

// TranscriptTail reads the newest prompt and reply, for pi and the CLIs built
// on it. untyped picks out the user records nobody typed.
func TranscriptTail(path string, cleanUser func(string) string, untyped func(record []byte) bool) (prompt, reply string, ok bool) {
	lines, ok := agentsession.TailLines(path)
	if !ok {
		return "", "", false
	}
	for _, line := range lines {
		var entry fileEntry
		if err := json.Unmarshal([]byte(line), &entry); err != nil || entry.Type != "message" {
			continue
		}
		text := agentsession.ContentText(entry.Message.Content)
		if text == "" {
			continue
		}
		switch entry.Message.Role {
		case "user":
			if untyped([]byte(line)) {
				continue
			}
			if cleaned := cleanUser(text); cleaned != "" {
				prompt = cleaned
			}
		case "assistant":
			reply = text
		}
	}
	return prompt, reply, true
}

func transcriptPath(launch agentsession.Launch, id string) (string, error) {
	return SessionFile(sessionsDir(launch.Env), launch.Cwd, id)
}

func saved(id string, launch agentsession.Launch) (bool, error) {
	return agentsession.FileSaved(SessionFile(sessionsDir(launch.Env), launch.Cwd, id))
}
