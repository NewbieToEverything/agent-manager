package mcpserver

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/YoanWai/agent-manager/internal/sessioncmd"
)

func TestListSessionsExposesAnOptionalCreator(t *testing.T) {
	fake := &fakeSessionCommands{listed: []sessioncmd.Session{
		{ID: "a1", Name: "lead", Tool: "claude", Directory: "/work", Status: "idle"},
		{ID: "b1", Name: "worker", Tool: "codex", Directory: "/work", Status: "idle", SpawnedBy: "a1"},
	}, screen: sessioncmd.SessionScreen{Session: sessioncmd.Session{ID: "b1", SpawnedBy: "a1"}, Output: "pane output"}}
	session := connectServer(t, newServer(t.TempDir(), "a1", "test", true, &fakeTerminalCommands{}, fake, &fakeReporter{}))

	listed := callTool(t, session, "list_sessions", map[string]any{})
	var wire struct {
		Sessions []map[string]any
	}
	structured(t, listed, &wire)
	if len(wire.Sessions) != 2 || wire.Sessions[1]["spawned_by"] != "a1" {
		t.Fatalf("list rows = %+v", wire.Sessions)
	}
	if _, ok := wire.Sessions[0]["spawned_by"]; ok {
		t.Fatalf("unrecorded creator was serialized: %+v", wire.Sessions[0])
	}
	wantText := "- lead (id a1) running claude in root at /work; status=idle; running=false\n" +
		"- worker (id b1) running codex in root at /work; spawned by a1; status=idle; running=false"
	if got := resultText(listed); got != wantText {
		t.Fatalf("list text = %q, want %q", got, wantText)
	}

	read := callTool(t, session, "read_session", map[string]any{"session_id": "b1"})
	var screen sessioncmd.SessionScreen
	structured(t, read, &screen)
	if screen.Session.SpawnedBy != "a1" || resultText(read) != "pane output" {
		t.Fatalf("read session = %+v, text = %q", screen, resultText(read))
	}

	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if tool.Name != "list_sessions" {
			continue
		}
		raw, err := json.Marshal(tool.OutputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties struct {
				Sessions struct {
					Items struct {
						Required   []string
						Properties map[string]struct{ Type string }
					}
				}
			}
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		items := schema.Properties.Sessions.Items
		if items.Properties["spawned_by"].Type != "string" {
			t.Fatalf("output schema lacks a string creator: %s", raw)
		}
		for _, field := range items.Required {
			if field == "spawned_by" {
				t.Fatalf("output schema requires the creator: %s", raw)
			}
		}
		return
	}
	t.Fatal("list_sessions schema missing")
}
