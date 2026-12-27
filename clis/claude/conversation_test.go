package claude

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestClaudeProjectSlug(t *testing.T) {
	if got := projectSlug("/private/tmp/am_work.dir"); got != "-private-tmp-am-work-dir" {
		t.Fatalf("slug = %q", got)
	}
}

// The tail reader returns the newest kept user text and the newest
// assistant text block, stepping over tool results, sidechains and meta
// entries.
func TestClaudeTranscriptTail(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	cwd := t.TempDir()
	dir := filepath.Join(home, ".claude", "projects", projectSlug(agentsession.ResolvePath(cwd)))
	testenv.Must(t, os.MkdirAll(dir, 0o755))
	lines := []string{
		`{"type":"user","message":{"role":"user","content":"first prompt"}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"First reply."}]}}`,
		`{"type":"user","message":{"role":"user","content":"manager directive to skip"}}`,
		`{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"ignored"}]}}`,
		`{"type":"user","isSidechain":true,"message":{"role":"user","content":"sidechain prompt"}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Bash"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Second reply.\nIt spans lines."}]}}`,
	}
	path := filepath.Join(dir, "abc.jsonl")
	testenv.Must(t, os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644))
	keep := func(text string) string {
		if strings.HasPrefix(text, "manager directive") {
			return ""
		}
		return text
	}
	prompt, reply, ok := transcriptTail(path, keep)
	if !ok {
		t.Fatal("transcript should be readable")
	}
	if prompt != "first prompt" {
		t.Fatalf("prompt = %q, want the newest kept user text", prompt)
	}
	if reply != "Second reply.\nIt spans lines." {
		t.Fatalf("reply = %q, want the newest text block", reply)
	}
	if _, _, ok := transcriptTail(filepath.Join(dir, "missing.jsonl"), keep); ok {
		t.Fatal("missing transcript should not read ok")
	}
}

func TestClaudeTranscriptPath(t *testing.T) {
	if _, err := clitest.Load(t, CLI).Transcript.Path(agentsession.Launch{Cwd: t.TempDir()}, "abc"); err != nil {
		t.Fatalf("claude path: %v", err)
	}
}

func TestSavedFindsAConversationOnlyWhereTheToolKeepsIt(t *testing.T) {
	cwd, claudeDir := agentsession.ResolvePath(t.TempDir()), t.TempDir()
	testenv.WriteFile(t, filepath.Join(claudeDir, "projects", projectSlug(cwd), "conv-claude.jsonl"), "{}\n", time.Now())
	clitest.WantSavedOnlyThere(t, CLI, "claude", "conv-claude", agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"CLAUDE_CONFIG_DIR": claudeDir}})
}

func TestSavedReadsTheHomeAndProfileTheLaunchSelects(t *testing.T) {
	cwd, launchHome := agentsession.ResolvePath(t.TempDir()), t.TempDir()
	testenv.WriteFile(t, filepath.Join(launchHome, ".claude", "projects", projectSlug(cwd), "conv-claude.jsonl"), "{}\n", time.Now())
	launch := agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"HOME": launchHome, "USERPROFILE": launchHome}}
	if saved, err := clitest.Load(t, CLI).HasSaved("claude", "conv-claude", launch); err != nil || !saved {
		t.Errorf("conv-claude under %+v = %v %v, want saved", launch, saved, err)
	}
}
