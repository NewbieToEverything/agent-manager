package pi

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestPiTranscriptPathAndTail(t *testing.T) {
	sessionDir, cwd := t.TempDir(), t.TempDir()
	t.Setenv("PI_CODING_AGENT_SESSION_DIR", sessionDir)
	t.Setenv("PI_CODING_AGENT_DIR", t.TempDir())
	clitest.WantTranscript(t, CLI, cwd, "019a1b2c-3d4e-7f60-8a9b-0c1d2e3f4a5b", filepath.Join(sessionDir, cwdKey(cwd)))
}

func TestSavedFindsAConversationOnlyWhereTheToolKeepsIt(t *testing.T) {
	cwd, piDir := agentsession.ResolvePath(t.TempDir()), t.TempDir()
	testenv.WriteFile(t, filepath.Join(piDir, "sessions", cwdKey(cwd), "2026-10-29T00-00-00_conv-pi.jsonl"), "{}\n", time.Now())
	clitest.WantSavedOnlyThere(t, CLI, "pi", "conv-pi", agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"PI_CODING_AGENT_DIR": piDir}})
}
