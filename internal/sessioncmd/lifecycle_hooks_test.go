package sessioncmd

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/lifecyclehook"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func recordingLifecycle(t *testing.T, h *sessionHarness) (*Lifecycle, *lifecyclehook.Recorder) {
	t.Helper()
	rec := &lifecyclehook.Recorder{}
	runtime := harnessRuntime(t, h)
	runtime.Events = rec
	lifecycle, err := NewLifecycle(runtime)
	testenv.Must(t, err)
	return lifecycle, rec
}

func eventNames(events []lifecyclehook.Event) []string {
	names := make([]string, len(events))
	for i, ev := range events {
		names[i] = ev.Name + ":" + ev.Reason
	}
	return names
}

func TestLifecycleHooksCoverSpawnKillForkAndAFailedLaunch(t *testing.T) {
	h := newSessionHarness(t)
	lifecycle, rec := recordingLifecycle(t, h)
	runtime := harnessRuntime(t, h)
	tool := runtime.Config.CLIs["echoer"]
	sess := store.Session{ID: "hooked", Name: "hooked", Tool: "echoer", Cwd: t.TempDir(), Status: status.Starting}
	launched, err := lifecycle.Launch(LaunchRequest{
		Session: sess, Tool: tool, BaseCommand: "sleep 30", Pane: PaneSize{Width: 80, Height: 24}, Reason: lifecyclehook.ReasonSpawn,
	})
	testenv.Must(t, err)
	if got := eventNames(rec.Events()); len(got) != 1 || got[0] != lifecyclehook.EventSessionStart+":"+lifecyclehook.ReasonSpawn {
		t.Fatalf("spawn events = %v", got)
	}
	stored, err := h.store.Get(sess.ID)
	testenv.Must(t, err)
	if stored.SpawnedBy != "" {
		t.Fatalf("a picker launch set spawned_by to %q", stored.SpawnedBy)
	}

	rec.Reset()
	forked := store.Session{ID: "forked", Name: "forked", Tool: "echoer", Cwd: t.TempDir(), Status: status.Starting}
	if _, err := lifecycle.Launch(LaunchRequest{
		Session: forked, Tool: tool, BaseCommand: "sleep 30", Pane: PaneSize{Width: 80, Height: 24}, Reason: lifecyclehook.ReasonFork,
	}); err != nil {
		t.Fatal(err)
	}
	if got := rec.Events(); len(got) != 1 || got[0].Reason != lifecyclehook.ReasonFork {
		t.Fatalf("fork events = %+v", got)
	}
	if row, err := h.store.Get(forked.ID); err != nil || row.SpawnedBy != "" {
		t.Fatalf("fork spawned_by = %q, %v", row.SpawnedBy, err)
	}

	rec.Reset()
	killed, err := lifecycle.Kill(launched.Session)
	testenv.Must(t, err)
	got := rec.Events()
	if len(got) != 2 || got[0].Name != lifecyclehook.EventSessionKill || got[0].Reason != lifecyclehook.ReasonKill || got[1].Name != lifecyclehook.EventSessionState || got[1].Session.Status != status.Dead {
		t.Fatalf("kill events = %+v", got)
	}
	if got[1].PreviousStatus != launched.Session.Status || killed.Status != status.Dead {
		t.Fatalf("previous %q status %q", got[1].PreviousStatus, killed.Status)
	}

	rec.Reset()
	if _, err := lifecycle.Launch(LaunchRequest{
		Session: sess, Tool: tool, BaseCommand: "sleep 30", Pane: PaneSize{Width: 80, Height: 24}, Reason: lifecyclehook.ReasonSpawn,
	}); err == nil {
		t.Fatal("duplicate launch succeeded")
	}
	if extra := rec.Events(); len(extra) != 0 {
		t.Fatalf("a launch that never stored a row emitted %+v", extra)
	}

	rec.Reset()
	shell := store.Session{ID: "shell-hook", Name: "shell", Tool: "terminal", Cwd: t.TempDir(), Status: status.Starting}
	if _, err := lifecycle.Launch(LaunchRequest{
		Session: shell, Tool: runtime.Config.Tools["terminal"].AsCLI(), BaseCommand: "sleep 30", Pane: PaneSize{Width: 80, Height: 24}, Reason: lifecyclehook.ReasonSpawn,
	}); err != nil {
		t.Fatal(err)
	}
	if extra := rec.Events(); len(extra) != 0 {
		t.Fatalf("a shell emitted %+v", extra)
	}
}

func TestLifecycleHooksCoverReviveRestartArchiveRestoreDeleteAndAfterTurn(t *testing.T) {
	h := newSessionHarness(t)
	lifecycle, rec := recordingLifecycle(t, h)
	runtime := harnessRuntime(t, h)
	tool := runtime.Config.CLIs["echoer"]
	tool.SessionIDFlag = "--session"
	runtime.Config.CLIs["echoer"] = tool
	lifecycle.runtime.Config.CLIs["echoer"] = tool

	sess := store.Session{ID: "again", Name: "again", Tool: "echoer", Cwd: t.TempDir(), Status: status.Dead, AgentSessionID: "old-conv"}
	testenv.Must(t, h.store.CreateSession(sess))
	if _, err := lifecycle.Revive(sess, PaneSize{Width: 80, Height: 24}); err != nil {
		t.Fatal(err)
	}
	if got := rec.Events(); len(got) != 1 || got[0].Name != lifecyclehook.EventSessionStart || got[0].Reason != lifecyclehook.ReasonRevive {
		t.Fatalf("revive events = %+v", got)
	}

	rec.Reset()
	testenv.Must(t, h.store.UpdateStatus(sess.ID, status.Idle))
	testenv.Must(t, h.store.Flag(sess.ID))
	restarted, err := lifecycle.Restart(sess, PaneSize{Width: 80, Height: 24})
	testenv.Must(t, err)
	if restarted.Session.Flagged {
		t.Fatalf("a restart returned the flag it cleared: %+v", restarted.Session)
	}
	got := rec.Events()
	if len(got) != 3 || got[0].Reason != lifecyclehook.ReasonRestart || got[0].Name != lifecyclehook.EventSessionKill || got[1].Name != lifecyclehook.EventSessionState || got[2].Name != lifecyclehook.EventSessionStart || got[2].Reason != lifecyclehook.ReasonRestart {
		t.Fatalf("restart events = %v", eventNames(got))
	}
	if started := got[2].Session.AgentSessionID; started == "" || started == "old-conv" || started != restarted.Conversation {
		t.Fatalf("restart conversation = %q, result %q", started, restarted.Conversation)
	}

	rec.Reset()
	testenv.Must(t, h.store.UpdateStatus(sess.ID, status.Idle))
	if _, err := lifecycle.ArchiveForHuman(ArchiveSelection{Sessions: []store.Session{sess}, Reason: lifecyclehook.ReasonUser}); err != nil {
		t.Fatal(err)
	}
	got = rec.Events()
	if len(got) != 3 || got[0].Name != lifecyclehook.EventSessionKill || got[0].Reason != lifecyclehook.ReasonArchive || got[2].Name != lifecyclehook.EventSessionArchive || got[2].Reason != lifecyclehook.ReasonUser {
		t.Fatalf("archive events = %v", eventNames(got))
	}

	rec.Reset()
	if _, err := lifecycle.RestoreForHuman(ArchiveSelection{Sessions: []store.Session{sess}, Reason: lifecyclehook.ReasonUser}, PaneSize{Width: 80, Height: 24}); err != nil {
		t.Fatal(err)
	}
	got = rec.Events()
	if len(got) < 2 || got[0].Name != lifecyclehook.EventSessionStart || got[0].Reason != lifecyclehook.ReasonRestore || got[len(got)-1].Name != lifecyclehook.EventSessionRestore || got[len(got)-1].Reason != lifecyclehook.ReasonUser {
		t.Fatalf("restore events = %v", eventNames(got))
	}

	rec.Reset()
	testenv.Must(t, h.store.RequestAfterTurn(sess.ID, store.AfterTurnArchive, time.Now()))
	testenv.Must(t, h.store.UpdateStatus(sess.ID, status.Idle))
	if _, err := lifecycle.EndAfterTurn(sess.ID); err != nil {
		t.Fatal(err)
	}
	got = rec.Events()
	if len(got) == 0 || got[0].Reason != lifecyclehook.ReasonAfterTurn || got[len(got)-1].Name != lifecyclehook.EventSessionArchive || got[len(got)-1].Reason != lifecyclehook.ReasonAfterTurn {
		t.Fatalf("after_turn events = %v", eventNames(got))
	}

	rec.Reset()
	if _, err := lifecycle.SetArchivedForSession(h.caller.ID, sess.ID, false, MCPVocabulary()); err != nil {
		t.Fatal(err)
	}
	got = rec.Events()
	if len(got) < 2 || got[0].Name != lifecyclehook.EventSessionStart || got[0].Reason != lifecyclehook.ReasonRestore || got[len(got)-1].Name != lifecyclehook.EventSessionRestore || got[len(got)-1].Reason != lifecyclehook.ReasonAgent {
		t.Fatalf("agent restore = %v", eventNames(got))
	}

	rec.Reset()
	if _, err := lifecycle.SetArchivedForSession(h.caller.ID, sess.ID, true, MCPVocabulary()); err != nil {
		t.Fatal(err)
	}
	got = rec.Events()
	if len(got) != 3 || got[0].Name != lifecyclehook.EventSessionKill || got[0].Reason != lifecyclehook.ReasonArchive || got[1].Name != lifecyclehook.EventSessionState || got[2].Name != lifecyclehook.EventSessionArchive || got[2].Reason != lifecyclehook.ReasonAgent {
		t.Fatalf("agent archive = %v", eventNames(got))
	}

	rec.Reset()
	if _, err := lifecycle.DeleteForHuman(DeleteSelection{Sessions: []store.Session{sess}}); err != nil {
		t.Fatal(err)
	}
	got = rec.Events()
	if len(got) != 1 || got[0].Name != lifecyclehook.EventSessionKill || got[0].Reason != lifecyclehook.ReasonDelete {
		t.Fatalf("delete events = %v", eventNames(got))
	}
}

func TestLifecycleHooksArchiveAGroup(t *testing.T) {
	h := newSessionHarness(t)
	testenv.Must(t, h.store.CreateGroup("hooks", t.TempDir()))
	lifecycle, rec := recordingLifecycle(t, h)
	var selected []store.Session
	for _, id := range []string{"g1", "g2"} {
		sess := store.Session{ID: id, Name: id, Tool: "echoer", Cwd: t.TempDir(), Status: status.Dead, Group: "hooks"}
		testenv.Must(t, h.store.CreateSession(sess))
		selected = append(selected, sess)
	}
	if _, err := lifecycle.ArchiveForHuman(ArchiveSelection{Sessions: selected, GroupPath: "hooks", Reason: lifecyclehook.ReasonUser}); err != nil {
		t.Fatal(err)
	}
	var archived int
	for _, ev := range rec.Events() {
		if ev.Name != lifecyclehook.EventSessionArchive || ev.Reason != lifecyclehook.ReasonUser {
			t.Fatalf("group archive emitted %+v", ev)
		}
		archived++
	}
	if archived != 2 {
		t.Fatalf("archived %d sessions, want 2", archived)
	}
}

func TestLifecycleHooksArchiveAGroupSkipsASessionRestoredBeforeTheRead(t *testing.T) {
	h := newSessionHarness(t)
	testenv.Must(t, h.store.CreateGroup("hooks", t.TempDir()))
	lifecycle, rec := recordingLifecycle(t, h)
	var selected []store.Session
	for _, id := range []string{"kept", "restored"} {
		sess := store.Session{ID: id, Name: id, Tool: "echoer", Cwd: t.TempDir(), Status: status.Dead, Group: "hooks"}
		testenv.Must(t, h.store.CreateSession(sess))
		selected = append(selected, sess)
	}
	db, err := sql.Open("sqlite", filepath.Join(h.sessions.configDir, "state.db"))
	testenv.Must(t, err)
	defer db.Close()
	// Stands in for another writer restoring the row before the list after the write.
	if _, err := db.Exec("CREATE TRIGGER restore_again AFTER UPDATE OF archived ON sessions WHEN NEW.id = 'restored' AND NEW.archived = 1 BEGIN UPDATE sessions SET archived = 0 WHERE id = 'restored'; END"); err != nil {
		t.Fatal(err)
	}
	if _, err := lifecycle.ArchiveForHuman(ArchiveSelection{Sessions: selected, GroupPath: "hooks", Reason: lifecyclehook.ReasonUser}); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, ev := range rec.Events() {
		ids = append(ids, ev.Name+":"+ev.Session.ID)
	}
	if len(ids) != 1 || ids[0] != lifecyclehook.EventSessionArchive+":kept" {
		t.Fatalf("events = %q, want only the archive of kept", ids)
	}
}

func TestLifecycleHooksRollBackTheConversationTheStartAnnounced(t *testing.T) {
	h := newSessionHarness(t)
	lifecycle, rec := recordingLifecycle(t, h)
	sess := store.Session{ID: "restarted", Name: "restarted", Tool: "echoer", Cwd: t.TempDir(), Status: status.Dead, AgentSessionID: "old-conversation"}
	testenv.Must(t, h.store.CreateSession(sess))
	db, err := sql.Open("sqlite", filepath.Join(h.sessions.configDir, "state.db"))
	testenv.Must(t, err)
	defer db.Close()
	if _, err := db.Exec("CREATE TRIGGER refuse_ack BEFORE UPDATE OF acked ON sessions WHEN NEW.id = 'restarted' BEGIN SELECT RAISE(ABORT, 'ack write refused'); END"); err != nil {
		t.Fatal(err)
	}
	tool := lifecycle.runtime.Config.CLIs[sess.Tool]
	bind := func(time.Time) error { return nil }
	if _, err := lifecycle.launchExisting(sess, tool, "sleep 30", PaneSize{Width: 80, Height: 24}, false, false, lifecyclehook.ReasonRestart, "new-conversation", bind); err == nil {
		t.Fatal("a launch whose ack write failed succeeded")
	}
	var got []string
	for _, ev := range rec.Events() {
		got = append(got, ev.Name+":"+ev.Reason+":"+ev.Session.AgentSessionID)
	}
	want := []string{"session_start:restart:new-conversation", "session_kill:rollback:new-conversation"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestLifecycleHooksRollBackAConversationSwitchThatFailed(t *testing.T) {
	h := newSessionHarness(t)
	lifecycle, rec := recordingLifecycle(t, h)
	sess := store.Session{ID: "revived", Name: "revived", Tool: "echoer", Cwd: t.TempDir(), Status: status.Dead,
		AgentSessionID: "old-conversation", PendingInputs: []string{"original note"}}
	testenv.Must(t, h.store.CreateSession(sess))
	tool := lifecycle.runtime.Config.CLIs[sess.Tool]
	tool.ResumeByIDCommand = "echo resumed {id}"
	lifecycle.runtime.Config.CLIs[sess.Tool] = tool
	db, err := sql.Open("sqlite", filepath.Join(h.sessions.configDir, "state.db"))
	testenv.Must(t, err)
	defer db.Close()
	_, err = db.Exec(`CREATE TRIGGER refuse_switch BEFORE UPDATE OF agent_session_id ON sessions
		WHEN NEW.agent_session_id = 'new-conversation' BEGIN SELECT RAISE(ABORT, 'switch refused'); END`)
	testenv.Must(t, err)
	if _, err := lifecycle.ReviveConversation(sess, PaneSize{Width: 80, Height: 24}, "new-conversation"); err == nil {
		t.Fatal("a launch whose conversation switch failed succeeded")
	}
	row, err := h.store.Get(sess.ID)
	testenv.Must(t, err)
	if h.driver.Exists(sess.ID) || row.AgentSessionID != sess.AgentSessionID || !slices.Equal(row.PendingInputs, sess.PendingInputs) {
		t.Fatalf("rolled back switch: conversation=%q inputs=%q", row.AgentSessionID, row.PendingInputs)
	}
	var got []string
	for _, ev := range rec.Events() {
		got = append(got, ev.Name+":"+ev.Reason+":"+ev.Session.AgentSessionID)
	}
	want := []string{"session_start:revive:new-conversation", "session_kill:rollback:new-conversation"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestLifecycleHooksKillReportsTheStoredPreviousStatus(t *testing.T) {
	h := newSessionHarness(t)
	lifecycle, rec := recordingLifecycle(t, h)
	listed := store.Session{ID: "listed", Name: "listed", Tool: "echoer", Cwd: t.TempDir(), Status: status.Working}
	testenv.Must(t, h.store.CreateSession(listed))
	testenv.Must(t, h.store.UpdateStatus(listed.ID, status.Finished))
	if _, err := lifecycle.Kill(listed); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, ev := range rec.Events() {
		got = append(got, ev.Name+":"+ev.PreviousStatus+">"+ev.Session.Status)
	}
	want := []string{"session_kill:finished>dead", "session_state:finished>dead"}
	if !slices.Equal(got, want) {
		t.Fatalf("events = %q, want %q", got, want)
	}
}

func TestLifecycleHooksRollBackAnAnnouncedGroupRestore(t *testing.T) {
	h := newSessionHarness(t)
	lifecycle, rec := recordingLifecycle(t, h)
	gone := t.TempDir()
	first := store.Session{ID: "keep", Name: "keep", Tool: "echoer", Cwd: t.TempDir(), Status: status.Dead, Archived: true, Group: "backend"}
	second := store.Session{ID: "gone", Name: "gone", Tool: "echoer", Cwd: gone, Status: status.Dead, Archived: true, Group: "backend"}
	for _, sess := range []store.Session{first, second} {
		testenv.Must(t, h.store.CreateSession(sess))
	}
	testenv.Must(t, os.RemoveAll(gone))
	if _, err := lifecycle.RestoreForHuman(ArchiveSelection{Sessions: []store.Session{first, second}, GroupPath: "backend"}, PaneSize{Width: 80, Height: 24}); err == nil {
		t.Fatal("restore of a missing directory succeeded")
	}
	var rollback, start int
	for _, ev := range rec.Events() {
		switch {
		case ev.Name == lifecyclehook.EventSessionStart && ev.Session.ID == first.ID && ev.Reason == lifecyclehook.ReasonRestore:
			start++
		case ev.Name == lifecyclehook.EventSessionKill && ev.Session.ID == first.ID && ev.Reason == lifecyclehook.ReasonRollback:
			rollback++
		case ev.Session.ID == second.ID:
			t.Fatalf("the unannounced session emitted %+v", ev)
		}
	}
	if start != 1 || rollback != 1 {
		t.Fatalf("start %d rollback %d in %+v", start, rollback, eventNames(rec.Events()))
	}
}

func TestSessionCreateRecordsTheCallerAndAnEmptyCallerRecordsNone(t *testing.T) {
	h := newSessionHarness(t)
	rec := &lifecyclehook.Recorder{}
	h.sessions.events = rec
	created, err := h.sessions.Create(h.caller.ID, CreateSessionOptions{Name: "child", Directory: t.TempDir()})
	testenv.Must(t, err)
	stored, err := h.store.Get(created.ID)
	testenv.Must(t, err)
	if stored.SpawnedBy != h.caller.ID {
		t.Fatalf("spawned_by = %q, want %s", stored.SpawnedBy, h.caller.ID)
	}
	if got := rec.Events(); len(got) != 1 || got[0].Reason != lifecyclehook.ReasonSpawn || got[0].Session.SpawnedBy != h.caller.ID {
		t.Fatalf("create events = %+v", got)
	}

	rec.Reset()
	scripted, err := h.sessions.Create("", CreateSessionOptions{Name: "scripted", Directory: t.TempDir(), Tool: "echoer"})
	testenv.Must(t, err)
	stored, err = h.store.Get(scripted.ID)
	testenv.Must(t, err)
	if stored.SpawnedBy != "" {
		t.Fatalf("a script spawn set spawned_by to %q", stored.SpawnedBy)
	}
}

func TestTaskAndReservationHooksFollowTheWrite(t *testing.T) {
	h := newSessionHarness(t)
	rec := &lifecyclehook.Recorder{}
	h.sessions.events = rec
	created, err := h.sessions.CreateTask(h.caller.ID, "ship it", "the body stays out of the event", nil)
	testenv.Must(t, err)
	if extra := rec.Events(); len(extra) != 0 {
		t.Fatalf("creating a task emitted %+v", extra)
	}
	claimed, err := h.sessions.ClaimTask(h.caller.ID, created.ID)
	testenv.Must(t, err)
	got := rec.Events()
	if len(got) != 1 || got[0].Name != lifecyclehook.EventTaskClaim || got[0].Task == nil || got[0].Task.ID != created.ID || got[0].Task.Title != "ship it" || got[0].Task.Owner != h.caller.ID {
		t.Fatalf("claim = %+v", got)
	}
	rec.Reset()
	if _, err := h.sessions.ClaimTask(h.caller.ID, created.ID); err == nil {
		t.Fatal("a second claim succeeded")
	}
	if extra := rec.Events(); len(extra) != 0 {
		t.Fatalf("a refused claim emitted %+v", extra)
	}
	rec.Reset()
	if _, err := h.sessions.ReleaseTask(h.caller.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	if extra := rec.Events(); len(extra) != 0 {
		t.Fatalf("releasing a task emitted %+v", extra)
	}
	if _, err := h.sessions.ClaimTask(h.caller.ID, created.ID); err != nil {
		t.Fatal(err)
	}
	rec.Reset()
	if _, err := h.sessions.FinishTask(h.caller.ID, claimed.ID); err != nil {
		t.Fatal(err)
	}
	got = rec.Events()
	if len(got) != 1 || got[0].Name != lifecyclehook.EventTaskFinish || got[0].Task == nil || got[0].Task.Title != "ship it" {
		t.Fatalf("finish = %+v", got)
	}

	rec.Reset()
	if _, err := h.sessions.Reserve(h.caller.ID, []string{"internal/ui/*.go"}, "exclusive", "editing", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := h.sessions.Reserve(h.caller.ID, []string{"internal/ui/*.go"}, "exclusive", "editing", 0); err != nil {
		t.Fatal(err)
	}
	got = rec.Events()
	if len(got) != 2 || got[0].Reservation == nil || got[1].Reservation == nil || got[0].Reservation.Action != lifecyclehook.ReservationReserve || got[1].Reservation.ExpiresAt.Before(got[0].Reservation.ExpiresAt) {
		t.Fatalf("renew = %+v", got)
	}
	rec.Reset()
	if _, err := h.sessions.ReleaseFiles(h.caller.ID, []string{"internal/ui/*.go"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.sessions.ReleaseFiles(h.caller.ID, nil); err != nil {
		t.Fatal(err)
	}
	got = rec.Events()
	if len(got) != 2 || got[0].Reservation.Action != lifecyclehook.ReservationRelease || got[0].Reservation.Pattern != filepath.Join(h.caller.Cwd, "internal/ui/*.go") || got[1].Reservation.Action != lifecyclehook.ReservationRelease || got[1].Reservation.Pattern != "" {
		t.Fatalf("release = %+v %+v", got[0].Reservation, got[1].Reservation)
	}
}

func TestTerminalCreateAndCloseEmitNothing(t *testing.T) {
	h := newSessionHarness(t)
	rec := &lifecyclehook.Recorder{}
	h.terminals.events = rec
	created, err := h.terminals.Create(h.caller.ID, CreateTerminalOptions{})
	testenv.Must(t, err)
	testenv.Must(t, h.terminals.Close(h.caller.ID, created.ID))
	if extra := rec.Events(); len(extra) != 0 {
		t.Fatalf("a terminal emitted %+v", extra)
	}
}
