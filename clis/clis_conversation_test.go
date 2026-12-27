package clis

import (
	"errors"
	"testing"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestWhichCLIsKeepATranscript(t *testing.T) {
	cfg, err := Default()
	testenv.Must(t, err)
	for name, keeps := range map[string]bool{"claude": true, "pi": true, "omp": true, "codex": false} {
		if has := cfg.CLIs[name].Transcript != nil; has != keeps {
			t.Errorf("%s keeps a transcript = %v, want %v", name, has, keeps)
		}
	}
}

func TestNothingIsSavedByACLIWithNoStore(t *testing.T) {
	if saved, err := (config.CLI{}).HasSaved("none", "conv-1", agentsession.Launch{Cwd: t.TempDir()}); saved || !errors.Is(err, agentsession.ErrNoStore) {
		t.Fatalf("a tool with no store reader = %v %v, want ErrNoStore", saved, err)
	}
}
