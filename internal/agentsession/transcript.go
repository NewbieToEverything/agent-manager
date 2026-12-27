package agentsession

import (
	"encoding/json"
	"os"
	"strings"
)

// Transcript is a CLI's own record of a conversation, which the manager can
// read the last exchange from. Unlike the pane, which such a CLI repaints in
// place, it has the whole exchange.
type Transcript struct {
	// Path is the file holding one conversation of a launch. The error is os.ErrNotExist
	// while the CLI has not written it.
	Path func(launch Launch, id string) (string, error)
	// Tail reads the newest prompt and reply: the last user text cleanUser
	// keeps (it returns the text to use, or "" to step past that entry) and
	// the last assistant text block. ok is false when the file cannot be read
	// at all.
	Tail func(path string, cleanUser func(string) string) (prompt, reply string, ok bool)
}

// tailBytes is how much of a transcript's tail is read for the newest prompt
// and reply; a longer reply than this is quoted from wherever the window
// starts.
const tailBytes = 256 * 1024

type contentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// TailLines is the newest tailBytes of a JSONL file as whole lines, the
// partial first one dropped. ok is false when the file cannot be read.
func TailLines(path string) ([]string, bool) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, false
	}
	offset := int64(0)
	if info.Size() > tailBytes {
		offset = info.Size() - tailBytes
	}
	raw := make([]byte, info.Size()-offset)
	if _, err := file.ReadAt(raw, offset); err != nil {
		return nil, false
	}
	lines := strings.Split(string(raw), "\n")
	if offset > 0 && len(lines) > 0 {
		lines = lines[1:]
	}
	kept := lines[:0]
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			kept = append(kept, line)
		}
	}
	return kept, true
}

// ContentText is the first plain-text block of a message's content: a
// bare string for typed prompts, a text item for replies. Tool results and
// tool calls carry no text block and yield nothing.
func ContentText(content json.RawMessage) string {
	if len(content) == 0 {
		return ""
	}
	var direct string
	if err := json.Unmarshal(content, &direct); err == nil {
		return strings.TrimSpace(direct)
	}
	var items []contentItem
	if err := json.Unmarshal(content, &items); err != nil {
		return ""
	}
	for _, item := range items {
		if item.Type == "text" && strings.TrimSpace(item.Text) != "" {
			return strings.TrimSpace(item.Text)
		}
	}
	return ""
}
