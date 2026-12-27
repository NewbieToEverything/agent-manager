package grok

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/clitest"
	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

// The last sid each pid wrote is its conversation, read as the log grows,
// a line still being written waits for its end, and a log that starts over
// is read from the top.
func TestGrokFollowsTheLastConversationEachProcessLogged(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GROK_HOME", home)
	log := filepath.Join(home, "logs", "unified.jsonl")
	var reader conversation.Reader
	latest := func(pid int) string {
		t.Helper()
		id, err := current(conversation.Following{Reader: &reader, Agent: conversation.Agent{PID: pid, Ended: true, Recorded: time.Now()}})
		if err != nil {
			t.Fatalf("Current(%d) = %q, %v", pid, id, err)
		}
		return id
	}
	if id := latest(88360); id != "" {
		t.Fatalf("no log = %q", id)
	}
	clitest.AppendFile(t, log, `{"ts":"2026-10-08T00:00:00Z","pid":88360,"sid":"a1","msg":"session created"}
{"ts":"2026-10-08T00:00:00Z","pid":88394,"sid":"b1","msg":"session created"}
{"pid":88360,"msg":"no session"}
not json
`)
	if a, b := latest(88360), latest(88394); a != "a1" || b != "b1" {
		t.Fatalf("conversations = %q %q, want a1 b1", a, b)
	}
	clitest.AppendFile(t, log, `{"ts":"2026-10-08T00:00:00Z","pid":88360,"sid":"a2","msg":"session.load.done"}`)
	if id := latest(88360); id != "a1" {
		t.Fatalf("a line still being written moved the pid to %q", id)
	}
	clitest.AppendFile(t, log, "\n")
	if id := latest(88360); id != "a2" {
		t.Fatalf("after the switch = %q, want a2", id)
	}
	testenv.Must(t, os.Remove(log))
	clitest.AppendFile(t, log, `{"ts":"2026-10-08T00:00:00Z","pid":88394,"sid":"b2"}`+"\n")
	if a, b := latest(88360), latest(88394); a != "" || b != "b2" {
		t.Fatalf("after the log started over = %q %q, want none and b2", a, b)
	}
}

func logRecord(pid int, id string, at time.Time) string {
	return fmt.Sprintf("{\"ts\":%q,\"pid\":%d,\"sid\":%q}\n", at.Format(time.RFC3339Nano), pid, id)
}

func TestGrokOnlyReadsRecordsFromTheAgentsLifetime(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	path, err := logPath(agentsession.ManagerEnv)
	testenv.Must(t, err)
	since := time.Now().Add(-time.Minute)
	ended := since.Add(30 * time.Second)
	agent := conversation.Agent{PID: 88360, Ended: true, Recorded: ended}
	clitest.AppendFile(t, path, logRecord(agent.PID, "previous-process", since.Add(-time.Second))+
		logRecord(agent.PID, "own-conversation", since.Add(time.Second))+
		logRecord(agent.PID, "reused-process", ended.Add(time.Second)))
	reader := &conversation.Reader{}
	if id, err := current(conversation.Following{Reader: reader, Agent: agent, Since: since}); err != nil || id != "own-conversation" {
		t.Fatalf("ended agent conversation = %q, %v", id, err)
	}
	clitest.AppendFile(t, path, logRecord(agent.PID, "later-process", ended.Add(2*time.Second)))
	if id, err := current(conversation.Following{Reader: reader, Agent: agent, Since: since}); err != nil || id != "own-conversation" {
		t.Fatalf("after pid reuse = %q, %v", id, err)
	}
	newSince := ended.Add(time.Second)
	later := conversation.Agent{PID: agent.PID, Ended: true, Recorded: ended.Add(3 * time.Second)}
	if id, err := current(conversation.Following{Reader: reader, Agent: later, Since: newSince}); err != nil || id != "later-process" {
		t.Fatalf("new launch conversation = %q, %v", id, err)
	}
}

func TestGrokDoesNotReadAnUnmarkedAgentWhosePIDWasReused(t *testing.T) {
	t.Setenv("GROK_HOME", t.TempDir())
	path, err := logPath(agentsession.ManagerEnv)
	testenv.Must(t, err)
	clitest.AppendFile(t, path, logRecord(os.Getpid(), "unrelated", time.Now()))
	agent := conversation.Agent{PID: os.Getpid(), Recorded: time.Now().Add(-time.Hour)}
	if id, err := current(conversation.Following{Reader: &conversation.Reader{}, Agent: agent, Since: agent.Recorded}); err != nil || id != "" {
		t.Fatalf("reused pid conversation = %q, %v", id, err)
	}
}

func TestSavedFindsAConversationOnlyWhereTheToolKeepsIt(t *testing.T) {
	cwd, grokDir := agentsession.ResolvePath(t.TempDir()), t.TempDir()
	testenv.WriteFile(t, filepath.Join(grokDir, "sessions", url.QueryEscape(cwd), "conv-grok", "summary.json"), `{"info":{"id":"conv-grok","cwd":`+testenv.JSONString(cwd)+`}}`, time.Now())
	launch := agentsession.Launch{Cwd: cwd, Env: agentsession.Env{"GROK_HOME": grokDir}}
	clitest.WantSavedOnlyThere(t, CLI, "grok", "conv-grok", launch)
	testenv.WriteFile(t, filepath.Join(grokDir, "sessions", "x", "conv-torn", "summary.json"), "{", time.Now())
	if _, err := clitest.Load(t, CLI).HasSaved("grok", "conv-torn", launch); err == nil {
		t.Error("a summary.json grok left unreadable reported no error")
	}
}

func TestGrokLogFollowsTheLaunchEnvironment(t *testing.T) {
	home := t.TempDir()
	path, err := logPath(agentsession.Env{"GROK_HOME": home})
	if err != nil || path != filepath.Join(home, "logs", "unified.jsonl") {
		t.Fatalf("log path = %q, %v", path, err)
	}
}
