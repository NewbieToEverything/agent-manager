package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/remote"
	"github.com/YoanWai/agent-manager/internal/remote/remotetest"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/store"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestGroupsJSONKeepsStoredWorktreeAndBase(t *testing.T) {
	for _, worktree := range []string{"on", "off", ""} {
		t.Run("worktree="+worktree, func(t *testing.T) {
			configDir := t.TempDir()
			st := settingsStore(t, configDir)
			testenv.Must(t, st.AddGroup("project", "", worktree, "main", ""))
			var out bytes.Buffer
			sessions := sessioncmd.NewSessions(configDir, sessioncmd.CLIVocabulary())
			testenv.Must(t, runGroups(&out, sessions, []string{"--json"}, ""))
			var groups []map[string]any
			testenv.Must(t, json.Unmarshal(out.Bytes(), &groups))
			if len(groups) != 1 || groups[0]["path"] != "project" || groups[0]["base"] != "main" {
				t.Fatalf("groups JSON = %s", &out)
			}
			if got, present := groups[0]["worktree"]; worktree == "" {
				if present {
					t.Fatalf("inherited worktree should be omitted: %s", &out)
				}
			} else if got != worktree {
				t.Fatalf("worktree = %v, want %q", got, worktree)
			}
		})
	}
}

type exitStatus int

func (e exitStatus) Error() string { return "exit status " + strconv.Itoa(int(e)) }
func (e exitStatus) ExitCode() int { return int(e) }

// gpuMove is a move layer whose one SSH connection, gpu, answers through
// answer and records the words each call ran there.
func gpuMove(t *testing.T, local *fakeSessions, answer func(words []string) ([]byte, []byte, error)) (moveLayer, *[][]string) {
	t.Helper()
	var calls [][]string
	profile := t.TempDir()
	testenv.RemoveIfNew(t, remote.ControlDir(profile))
	client := remote.New(profile, remote.WithRunner(func(_ context.Context, argv []string) ([]byte, []byte, error) {
		words, err := remotetest.Words(argv)
		if err != nil || words[0] != "agent-manager" {
			t.Fatalf("remote command %q: %v", argv, err)
		}
		calls = append(calls, words[1:])
		stdout, stderr, err := answer(words[1:])
		return remotetest.Answer(stdout), stderr, err
	}))
	client.SetConnections([]remote.Connection{{Name: "gpu", Destination: "me@gpu"}})
	return moveLayer{sessionCommands: local, hosts: func() (*remote.Client, error) { return client, nil }}, &calls
}

func TestSessionCommandsParseArgumentsAndPrintSentences(t *testing.T) {
	cases := []struct {
		name    string
		run     func(*bytes.Buffer, *fakeSessions, []string) error
		args    []string
		want    string
		inspect func(*testing.T, *fakeSessions)
	}{
		{
			name: "sessions lists every row",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runSessions(out, f, args, "cafe0001")
			},
			want: "- api-worker (id beef1234) running claude in api at /repo; status=working; running=true",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.callerID != "cafe0001" {
					t.Fatalf("caller = %q", f.callerID)
				}
			},
		},
		{
			name: "send takes a target and a message",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runSend(out, f, args, "cafe0001")
			},
			args: []string{"beef1234", "ship it"},
			want: "queued message 7 for session beef1234 at position 1",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.targetID != "beef1234" || f.message != "ship it" {
					t.Fatalf("send got target %q message %q", f.targetID, f.message)
				}
			},
		},
		{
			name: "read prints the pane",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runRead(out, f, args, "cafe0001")
			},
			args: []string{"beef1234"},
			want: "screen text",
		},
		{
			name: "focus opens the session it names",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runFocus(out, f, args)
			},
			args: []string{"beef1234"},
			want: "focused api-worker (id beef1234)",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.targetID != "beef1234" || !f.entered {
					t.Fatalf("focus got target %q enter %v", f.targetID, f.entered)
				}
			},
		},
		{
			name: "select only moves the cursor",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runSelect(out, f, args)
			},
			args: []string{"beef1234"},
			want: "selected api-worker (id beef1234)",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.targetID != "beef1234" || f.entered {
					t.Fatalf("select got target %q enter %v", f.targetID, f.entered)
				}
			},
		},
		{
			name: "kill names what it stopped",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runKill(out, f, args, "cafe0001")
			},
			args: []string{"beef1234"},
			want: "killed api-worker (id beef1234)",
		},
		{
			name: "delete names what it removed",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runDelete(out, f, args, "cafe0001")
			},
			args: []string{"beef1234"},
			want: "deleted api-worker (id beef1234) running claude in api",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.targetID != "beef1234" || f.callerID != "cafe0001" {
					t.Fatalf("delete got target %q as %q", f.targetID, f.callerID)
				}
			},
		},
		{
			name: "revive names what it brought back",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runRevive(out, f, args, "cafe0001")
			},
			args: []string{"beef1234"},
			want: "revived api-worker (id beef1234)",
		},
		{
			name: "move files the session under the group",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runMove(out, moveLayer{sessionCommands: f}, args, "cafe0001")
			},
			args: []string{"beef1234", "api/web"},
			want: "moved api-worker (id beef1234) running claude in api/web",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.targetID != "beef1234" || f.groupPath != "api/web" {
					t.Fatalf("move got target %q group %q", f.targetID, f.groupPath)
				}
			},
		},
		{
			name: "reorder --down steps one row",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runReorder(out, f, args, "cafe0001")
			},
			args: []string{"beef1234", "--down"},
			want: "session beef1234 now at position 0 of 2",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.targetID != "beef1234" || f.delta != 1 || f.to != -1 {
					t.Fatalf("reorder got target %q delta %d to %d", f.targetID, f.delta, f.to)
				}
			},
		},
		{
			name: "reorder --to places a group",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				f.kind = "group"
				return runReorder(out, f, args, "cafe0001")
			},
			args: []string{"api/web", "--to", "2"},
			want: "group api/web now at position 0 of 2",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.targetID != "api/web" || f.delta != 0 || f.to != 2 {
					t.Fatalf("reorder got target %q delta %d to %d", f.targetID, f.delta, f.to)
				}
			},
		},
		{
			name: "archive files a session away by default",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runArchive(out, f, args, "cafe0001")
			},
			args: []string{"beef1234"},
			want: "archived api-worker (id beef1234)",
			inspect: func(t *testing.T, f *fakeSessions) {
				if !f.archived {
					t.Fatal("archive without --restore should archive")
				}
			},
		},
		{
			name: "archive --restore puts it back",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runArchive(out, f, args, "cafe0001")
			},
			args: []string{"beef1234", "--restore"},
			want: "restored api-worker (id beef1234)",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.archived {
					t.Fatal("--restore should unarchive")
				}
			},
		},
		{
			name: "archive-self asks for an archive once the turn ends",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runArchiveSelf(out, f, args, "cafe0001")
			},
			want: "this session is archived once the current turn ends",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.action != store.AfterTurnArchive || f.callerID != "cafe0001" || f.canceled {
					t.Fatalf("archive-self asked for %q as %q, canceled=%v", f.action, f.callerID, f.canceled)
				}
			},
		},
		{
			name: "kill-self asks for a kill once the turn ends",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runKillSelf(out, f, args, "cafe0001")
			},
			want: "this session is killed once the current turn ends",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.action != store.AfterTurnKill {
					t.Fatalf("kill-self asked for %q", f.action)
				}
			},
		},
		{
			name: "kill-self --cancel withdraws instead",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runKillSelf(out, f, args, "cafe0001")
			},
			args: []string{"--cancel"},
			want: "canceled the pending archive",
			inspect: func(t *testing.T, f *fakeSessions) {
				if !f.canceled || f.action != "" {
					t.Fatalf("--cancel reached the layer as canceled=%v action=%q", f.canceled, f.action)
				}
			},
		},
		{
			name: "message-status reads the id back",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runMessageStatus(out, f, args, "cafe0001")
			},
			args: []string{"7"},
			want: "message 7 to session beef is delivered",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.messageID != 7 {
					t.Fatalf("message id = %d", f.messageID)
				}
			},
		},
		{
			name: "groups lists the tree",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runGroups(out, f, args, "cafe0001")
			},
			want: "- api; sessions=2",
		},
		{
			name: "delete-group names what it removed and moved",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runDeleteGroup(out, f, args, "cafe0001")
			},
			args: []string{"fleet"},
			want: "deleted fleet; 1 session(s) moved to the root group: beef1234",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.groupPath != "fleet" || f.callerID != "cafe0001" {
					t.Fatalf("delete-group got %q as %q", f.groupPath, f.callerID)
				}
			},
		},
		{
			name: "delete-group --with-sessions deletes them with the group",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runDeleteGroup(out, f, args, "")
			},
			args: []string{"fleet", "--with-sessions=a1,b2,c3"},
			want: "deleted fleet, fleet/web and the 3 session(s) in them",
			inspect: func(t *testing.T, f *fakeSessions) {
				if !f.deleted || f.groupPath != "fleet" || !slices.Equal(f.confirmed, []string{"a1", "b2", "c3"}) {
					t.Fatalf("delete-group --with-sessions got %q with %q, deleting %v", f.groupPath, f.confirmed, f.deleted)
				}
			},
		},
		{
			name: "create-group takes a path and a directory",
			run: func(out *bytes.Buffer, f *fakeSessions, args []string) error {
				return runCreateGroup(out, f, args, "cafe0001")
			},
			args: []string{"api/web", "--directory", "/repo"},
			want: "created group api/web",
			inspect: func(t *testing.T, f *fakeSessions) {
				if f.groupPath != "api/web" || f.directory != "/repo" {
					t.Fatalf("create-group got %q %q", f.groupPath, f.directory)
				}
			},
		},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			out := &bytes.Buffer{}
			fake := &fakeSessions{session: sampleSession()}
			if err := testCase.run(out, fake, testCase.args); err != nil {
				t.Fatalf("run: %v", err)
			}
			if !strings.Contains(out.String(), testCase.want) {
				t.Fatalf("output = %q, want it to contain %q", out.String(), testCase.want)
			}
			if testCase.inspect != nil {
				testCase.inspect(t, fake)
			}
		})
	}
}

type scopedArchiveStub struct {
	*fakeSessions
	scopedCalls int
}

func (f *scopedArchiveStub) ArchiveScoped(sessionID, targetID string, archived, subtree bool, ids []string) (sessioncmd.Session, error) {
	f.scopedCalls++
	return f.session, f.failWith
}

func TestArchiveWithSessionsRejectsEmptyConfirmation(t *testing.T) {
	fake := &scopedArchiveStub{fakeSessions: &fakeSessions{session: sampleSession()}}
	err := runArchive(&bytes.Buffer{}, fake, []string{"beef1234", "--with-sessions="}, "cafe0001")
	if err == nil || !strings.Contains(err.Error(), "--with-sessions requires at least one session id") {
		t.Fatalf("error = %v, want an empty confirmation refusal", err)
	}
	if fake.scopedCalls != 0 || fake.targetID != "" || fake.archived {
		t.Fatalf("empty confirmation reached the layer: scoped=%d target=%q archived=%v", fake.scopedCalls, fake.targetID, fake.archived)
	}
}

func TestArchiveWithSessionsRejectsMutuallyExclusiveFlags(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{"restore", []string{"beef1234", "--restore", "--with-sessions="}},
		{"subtree", []string{"beef1234", "--subtree", "--with-sessions="}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			fake := &scopedArchiveStub{fakeSessions: &fakeSessions{session: sampleSession()}}
			err := runArchive(&bytes.Buffer{}, fake, testCase.args, "cafe0001")
			if err == nil || !strings.Contains(err.Error(), "choose only one of --restore, --subtree and --with-sessions") {
				t.Fatalf("error = %v, want the mutual-exclusion refusal", err)
			}
			if fake.scopedCalls != 0 || fake.targetID != "" || fake.archived {
				t.Fatalf("mutually exclusive flags reached the layer: scoped=%d target=%q archived=%v", fake.scopedCalls, fake.targetID, fake.archived)
			}
		})
	}
}

// The flag itself opts in, so an empty value is a group the user confirmed
// holding nothing, not a plain delete-group that moves sessions to the root.
func TestDeleteGroupWithSessionsTakesTheConfirmedIDs(t *testing.T) {
	fake := &fakeSessions{}
	if err := runDeleteGroup(&bytes.Buffer{}, fake, []string{"fleet", "--with-sessions="}, ""); err != nil || !fake.deleted || len(fake.confirmed) != 0 {
		t.Fatalf("--with-sessions= = %v, deleting %v with %q", err, fake.deleted, fake.confirmed)
	}
	fake = &fakeSessions{}
	var out bytes.Buffer
	if err := runDeleteGroup(&out, fake, []string{"fleet"}, ""); err != nil || fake.deleted || !strings.Contains(out.String(), "moved") {
		t.Fatalf("delete-group without the flag = %v, deleting %v, printing %q", err, fake.deleted, out.String())
	}
}

// A delete that kept a shared worktree says so on its own line, and --json
// carries the same notice for a script to read.
func TestDeletePrintsTheNoticeAndTheRecord(t *testing.T) {
	notice := "worktree kept (used by another session): /repo"
	out := &bytes.Buffer{}
	if err := runDelete(out, &fakeSessions{session: sampleSession(), notice: notice}, []string{"beef1234"}, "cafe0001"); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); len(lines) != 2 ||
		!strings.HasPrefix(lines[0], "deleted api-worker (id beef1234)") || lines[1] != notice {
		t.Fatalf("delete printed %q", out.String())
	}

	out.Reset()
	if err := runDelete(out, &fakeSessions{session: sampleSession(), notice: notice}, []string{"beef1234", "--json"}, "cafe0001"); err != nil {
		t.Fatalf("delete --json: %v", err)
	}
	var deleted sessioncmd.Deletion
	if err := json.Unmarshal(out.Bytes(), &deleted); err != nil {
		t.Fatalf("delete --json is not JSON: %v (%q)", err, out.String())
	}
	if deleted.ID != "beef1234" || deleted.Name != "api-worker" || deleted.Notice != notice {
		t.Fatalf("delete --json = %+v", deleted)
	}
}

// Only a flag the caller typed may reach the layer: a zero value passed
// anyway would silently override the group and worktree a spawn inherits.
func TestSpawnPassesOnlyTheFlagsGiven(t *testing.T) {
	out := &bytes.Buffer{}
	fake := &fakeSessions{session: sampleSession()}
	args := []string{"--name", "api-worker", "--prompt", "build the api", "--tool", "claude", "--directory", "/repo", "--model", "sonnet", "--effort", "high", "--profile", "work", "--resume", "conv-1"}
	if err := runSpawn(out, fake, args, "cafe0001"); err != nil {
		t.Fatalf("spawn: %v", err)
	}
	if fake.opts.Resume != "conv-1" {
		t.Fatalf("spawn resume = %q", fake.opts.Resume)
	}
	if fake.opts.Name != "api-worker" || fake.opts.Prompt != "build the api" || fake.opts.Tool != "claude" || fake.opts.Directory != "/repo" {
		t.Fatalf("spawn opts = %+v", fake.opts)
	}
	if fake.opts.Model != "sonnet" || fake.opts.Effort != "high" || fake.opts.Profile != "work" {
		t.Fatalf("spawn choice = %+v", fake.opts)
	}
	if fake.opts.Group != nil || fake.opts.Worktree != nil || fake.opts.Environment != nil {
		t.Fatalf("untyped flags should stay inherited, got group=%v worktree=%v environment=%v", fake.opts.Group, fake.opts.Worktree, fake.opts.Environment)
	}
	if !strings.HasPrefix(out.String(), "created api-worker (id beef1234)") {
		t.Fatalf("spawn output = %q", out.String())
	}

	explicit := &fakeSessions{session: sampleSession()}
	if err := runSpawn(&bytes.Buffer{}, explicit, []string{"--group", "", "--worktree", "--env", ""}, "cafe0001"); err != nil {
		t.Fatalf("spawn explicit: %v", err)
	}
	if explicit.opts.Group == nil || *explicit.opts.Group != "" {
		t.Fatalf("an explicit empty group targets the root, got %v", explicit.opts.Group)
	}
	if explicit.opts.Worktree == nil || !*explicit.opts.Worktree {
		t.Fatalf("--worktree should be passed on, got %v", explicit.opts.Worktree)
	}
	if explicit.opts.Environment == nil || *explicit.opts.Environment != "" {
		t.Fatalf("an explicit empty --env launches under none, got %v", explicit.opts.Environment)
	}
}

func TestWaitCollectsStatesAndFailsOnTimeout(t *testing.T) {
	reached := &fakeSessions{wait: sessioncmd.WaitResult{
		Session: sampleSession(), Reached: true, Outcome: sessioncmd.WaitReached, Waited: "3s", ManagerAwake: true,
	}}
	out := &bytes.Buffer{}
	if err := runWait(out, reached, []string{"beef1234", "--until", "idle,finished", "--timeout", "10s"}, "cafe0001"); err != nil {
		t.Fatalf("wait: %v", err)
	}
	if len(reached.until) != 2 || reached.until[0] != "idle" || reached.until[1] != "finished" {
		t.Fatalf("until = %v", reached.until)
	}
	if reached.timeout != 10*time.Second {
		t.Fatalf("timeout = %s", reached.timeout)
	}
	if !strings.Contains(out.String(), "is working after 3s") {
		t.Fatalf("wait output = %q", out.String())
	}

	timedOut := &fakeSessions{wait: sessioncmd.WaitResult{
		Session: sampleSession(), Outcome: sessioncmd.WaitTimedOut, Waited: "50s", ManagerAwake: true,
	}}
	err := runWait(&bytes.Buffer{}, timedOut, []string{"beef1234"}, "cafe0001")
	if err == nil || !strings.HasPrefix(err.Error(), "timed out:") {
		t.Fatalf("a timeout should fail the command, got %v", err)
	}
}

func TestMessageStatusRefusesANonNumericID(t *testing.T) {
	err := runMessageStatus(&bytes.Buffer{}, &fakeSessions{}, []string{"seven"}, "cafe0001")
	if err == nil || !strings.Contains(err.Error(), "agent-manager send prints the id it queued") {
		t.Fatalf("error = %v, want it to say where the id comes from", err)
	}
}

func TestSendFromReachesTheLayerOnlyWhenGiven(t *testing.T) {
	plain := &fakeSessions{}
	if err := runSend(&bytes.Buffer{}, plain, []string{"beef1234", "ship it"}, "cafe0001"); err != nil {
		t.Fatalf("send: %v", err)
	}
	if plain.from != nil {
		t.Fatalf("a send without --from went out as %q", *plain.from)
	}

	out := &bytes.Buffer{}
	remote := &fakeSessions{}
	if err := runSend(out, remote, []string{"beef1234", "ship it", "--from", "laptop-agent", "--json"}, ""); err != nil {
		t.Fatalf("send --from: %v", err)
	}
	if remote.from == nil || *remote.from != "laptop-agent" || remote.callerID != "" || remote.targetID != "beef1234" || remote.message != "ship it" {
		t.Fatalf("send --from reached the layer as from=%v caller=%q target=%q message=%q", remote.from, remote.callerID, remote.targetID, remote.message)
	}
	var result sessioncmd.SendResult
	if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.MessageID != 8 {
		t.Fatalf("send --from --json = %q (%v)", out.String(), err)
	}

	// The SSH client puts every flag first and the operands after a bare --,
	// so a message that starts with a dash stays the message.
	routed := &fakeSessions{}
	if err := runSend(&bytes.Buffer{}, routed, []string{"--from=laptop-agent", "--json", "--", "beef1234", "--force it"}, ""); err != nil {
		t.Fatalf("send --from=X --json -- id text: %v", err)
	}
	if routed.from == nil || *routed.from != "laptop-agent" || routed.targetID != "beef1234" || routed.message != "--force it" {
		t.Fatalf("routed send reached the layer as from=%v target=%q message=%q", routed.from, routed.targetID, routed.message)
	}

	// An empty name is the layer's to refuse, not a flag to drop silently.
	blank := &fakeSessions{}
	if err := runSend(&bytes.Buffer{}, blank, []string{"beef1234", "ship it", "--from="}, ""); err != nil {
		t.Fatalf("send --from=: %v", err)
	}
	if blank.from == nil || *blank.from != "" {
		t.Fatalf("an empty --from did not reach the layer: %v", blank.from)
	}
}

// The SSH client's form: flags first, then the id and the prompt after a
// bare --, so a prompt that starts with a dash stays the prompt.
func TestTypeReachesTheLayerWithItsPrompt(t *testing.T) {
	out := &bytes.Buffer{}
	fake := &fakeSessions{session: sampleSession()}
	if err := runType(out, fake, []string{"--json", "--", "beef1234", "--yes"}, ""); err != nil {
		t.Fatalf("type --json -- id prompt: %v", err)
	}
	if fake.callerID != "" || fake.targetID != "beef1234" || fake.message != "--yes" {
		t.Fatalf("type reached the layer as caller=%q target=%q prompt=%q", fake.callerID, fake.targetID, fake.message)
	}
	var typed sessioncmd.Session
	if err := json.Unmarshal(out.Bytes(), &typed); err != nil || typed.ID != "beef1234" {
		t.Fatalf("type --json = %q (%v)", out.String(), err)
	}
	if err := runType(&bytes.Buffer{}, &fakeSessions{}, []string{"beef1234"}, ""); err == nil {
		t.Fatal("type without a prompt should print its usage")
	}
}

// The SSH client's form, like type's: the id and the name after a bare --,
// so a name that starts with a dash stays the name.
func TestRenameSessionReachesTheLayerWithItsName(t *testing.T) {
	out := &bytes.Buffer{}
	fake := &fakeSessions{session: sampleSession()}
	if err := runRenameSession(out, fake, []string{"--json", "--", "beef1234", "-new name"}, ""); err != nil {
		t.Fatalf("rename-session --json -- id name: %v", err)
	}
	if fake.callerID != "" || fake.targetID != "beef1234" || fake.message != "-new name" {
		t.Fatalf("rename-session reached the layer as caller=%q target=%q name=%q", fake.callerID, fake.targetID, fake.message)
	}
	var renamed sessioncmd.Session
	if err := json.Unmarshal(out.Bytes(), &renamed); err != nil || renamed.ID != "beef1234" {
		t.Fatalf("rename-session --json = %q (%v)", out.String(), err)
	}
	if err := runRenameSession(&bytes.Buffer{}, &fakeSessions{}, []string{"beef1234"}, ""); err == nil || err.Error() != "usage: agent-manager "+usageRenameSession {
		t.Fatalf("rename-session without a name = %v, want the usage", err)
	}
}

func TestRenameGroupReachesTheLayerWithItsName(t *testing.T) {
	out := &bytes.Buffer{}
	fake := &fakeSessions{}
	if err := runRenameGroup(out, fake, []string{"--json", "--", "-team/a", "b c"}, ""); err != nil {
		t.Fatalf("rename-group --json -- path name: %v", err)
	}
	if fake.callerID != "" || fake.groupPath != "-team/a" || fake.message != "b c" {
		t.Fatalf("rename-group reached the layer as caller=%q path=%q name=%q", fake.callerID, fake.groupPath, fake.message)
	}
	var renamed sessioncmd.Group
	if err := json.Unmarshal(out.Bytes(), &renamed); err != nil || renamed.Path != "renamed" {
		t.Fatalf("rename-group --json = %q (%v)", out.String(), err)
	}
	if err := runRenameGroup(&bytes.Buffer{}, &fakeSessions{}, []string{"web"}, ""); err == nil || err.Error() != "usage: agent-manager "+usageRenameGroup {
		t.Fatalf("rename-group without a name = %v, want the usage", err)
	}
}

func TestSnapshotPrintsOnlyJSON(t *testing.T) {
	fake := &fakeSessions{session: sampleSession()}
	fake.session.SpawnedBy = "a123"
	err := runSnapshot(&bytes.Buffer{}, fake, nil, "")
	if err == nil || err.Error() != "usage: agent-manager "+usageSnapshot {
		t.Fatalf("snapshot without --json = %v, want the usage", err)
	}
	if fake.callCount != 0 {
		t.Fatal("a refused snapshot should not reach the layer")
	}
	out := &bytes.Buffer{}
	if err := runSnapshot(out, fake, []string{"--json"}, ""); err != nil {
		t.Fatalf("snapshot --json: %v", err)
	}
	var snapshot sessioncmd.Snapshot
	if err := json.Unmarshal(out.Bytes(), &snapshot); err != nil {
		t.Fatalf("snapshot --json is not JSON: %v (%q)", err, out.String())
	}
	if snapshot.Version != 1 || !snapshot.ManagerAwake || len(snapshot.Sessions) != 1 || fake.callerID != "" || snapshot.Sessions[0].SpawnedBy != "a123" {
		t.Fatalf("snapshot = %+v, caller %q", snapshot, fake.callerID)
	}
}

func TestSpawnAcceptsSessionPreset(t *testing.T) {
	out := &bytes.Buffer{}
	fake := &fakeSessions{session: sampleSession()}
	if err := runSpawn(out, fake, []string{"--saved", "project/reviewer", "--prompt", " task "}, "cafe0001"); err != nil {
		t.Fatalf("spawn with preset: %v", err)
	}
	if fake.opts.Preset != "project/reviewer" || fake.opts.Prompt != " task " || fake.opts.Group != nil || fake.opts.Worktree != nil {
		t.Fatalf("preset options changed: %+v", fake.opts)
	}
	if !strings.Contains(usageSpawn, "[--saved <name>]") || !strings.Contains(Help("test", false), "[--saved <name>]") {
		t.Fatalf("spawn usage omits preset: %s", usageSpawn)
	}
}

func TestMoveRunsAHostIDOnThatHost(t *testing.T) {
	local := &fakeSessions{session: sampleSession()}
	layer, calls := gpuMove(t, local, func([]string) ([]byte, []byte, error) {
		return []byte(`{"id":"r1","name":"remote-worker","tool":"claude","group":"work","directory":"/srv","running":true,"spawned_by":"creator"}`), nil, nil
	})
	var out bytes.Buffer
	testenv.Must(t, runMove(&out, layer, []string{"--json", "gpu::r1", "work"}, "cafe0001"))
	if len(*calls) != 1 || !slices.Equal((*calls)[0], []string{"move", "--json", "--", "r1", "work"}) {
		t.Fatalf("remote calls = %q", *calls)
	}
	var moved map[string]any
	if err := json.Unmarshal(out.Bytes(), &moved); err != nil || moved["id"] != "gpu::r1" || moved["spawned_by"] != "gpu::creator" || moved["group"] != "work" {
		t.Fatalf("output = %q (%v)", out.String(), err)
	}
	if local.targetID != "" {
		t.Fatalf("a remote move also ran here: %+v", local)
	}
}

func TestARemoteMoveRefusalNamesTheHostAndMovesNothingHere(t *testing.T) {
	local := &fakeSessions{session: sampleSession()}
	layer, _ := gpuMove(t, local, func([]string) ([]byte, []byte, error) {
		return nil, []byte("agent-manager: group \"nope\" does not exist; call agent-manager groups for the existing ones or agent-manager create-group to add it\n"), exitStatus(1)
	})
	err := runMove(&bytes.Buffer{}, layer, []string{"gpu::r1", "nope"}, "cafe0001")
	if err == nil || err.Error() != `gpu: group "nope" does not exist; call agent-manager groups for the existing ones or agent-manager create-group to add it` {
		t.Fatalf("err = %v", err)
	}
	if local.targetID != "" {
		t.Fatalf("a refused remote move ran here: %+v", local)
	}
}

func TestAMoveToAnUnknownConnectionNeverReachesSSH(t *testing.T) {
	layer, calls := gpuMove(t, &fakeSessions{session: sampleSession()}, func([]string) ([]byte, []byte, error) {
		t.Error("an unknown connection reached ssh")
		return nil, nil, nil
	})
	err := runMove(&bytes.Buffer{}, layer, []string{"box::r1", "work"}, "cafe0001")
	if err == nil || !strings.Contains(err.Error(), "no connection has that name") {
		t.Fatalf("err = %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("remote calls = %q", *calls)
	}
}

func TestStoredHostsReadsTheConnectionsSavedInTheManager(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.db"))
	testenv.Must(t, err)
	testenv.Must(t, st.AddConnection(store.Connection{Name: "gpu", Destination: "me@gpu", Binary: "~/bin/agent-manager"}))
	st.Close()
	client, err := storedHosts(dir)()
	testenv.Must(t, err)
	want := []remote.Connection{{Name: "gpu", Destination: "me@gpu", Binary: "~/bin/agent-manager"}}
	if got := client.Connections(); !slices.Equal(got, want) {
		t.Fatalf("connections = %+v, want %+v", got, want)
	}
}

func TestARemoteMoveNeedsACallerInsideAgentManager(t *testing.T) {
	layer, calls := gpuMove(t, &fakeSessions{session: sampleSession()}, func([]string) ([]byte, []byte, error) {
		t.Error("a caller outside Agent Manager reached ssh")
		return nil, nil, nil
	})
	err := runMove(&bytes.Buffer{}, layer, []string{"gpu::r1", "work"}, "")
	if err == nil || !strings.HasPrefix(err.Error(), "not inside an Agent Manager session or terminal") {
		t.Fatalf("err = %v", err)
	}
	if len(*calls) != 0 {
		t.Fatalf("remote calls = %q", *calls)
	}
}

func TestReorderNeedsExactlyOneDirection(t *testing.T) {
	for _, args := range [][]string{{"beef1234"}, {"beef1234", "--up", "--down"}, {"beef1234", "--up", "--to", "1"}, {"beef1234", "--up", "--to", "-2"}, {"beef1234", "--to", "-1"}, {"gpu::beef1234", "--up"}} {
		fake := &fakeSessions{}
		if err := runReorder(&bytes.Buffer{}, fake, args, "cafe0001"); err == nil || fake.targetID != "" {
			t.Fatalf("reorder %v = %v, reached the layer with %q", args, err, fake.targetID)
		}
	}
}

func TestReviveResumeFlagReachesTheSessionCommand(t *testing.T) {
	for _, args := range [][]string{
		{"beef1234", "--resume", "conv-new"},
		{"--resume=conv-new", "beef1234"},
		{"beef1234", "--resume=conv-new", "--json"},
	} {
		fake := &fakeSessions{session: sessioncmd.Session{ID: "beef1234", Name: "api-worker", AgentSessionID: "conv-new"}}
		var out bytes.Buffer
		if err := runRevive(&out, fake, args, "cafe0001"); err != nil {
			t.Fatalf("revive %q: %v", args, err)
		}
		if fake.resume != "conv-new" || fake.targetID != "beef1234" || fake.callerID != "cafe0001" {
			t.Fatalf("revive %q got resume %q target %q caller %q", args, fake.resume, fake.targetID, fake.callerID)
		}
		if strings.Contains(strings.Join(args, " "), "--json") {
			var got map[string]any
			if err := json.Unmarshal(out.Bytes(), &got); err != nil {
				t.Fatalf("revive JSON %q: %v", out.String(), err)
			}
			if got["agent_session_id"] != "conv-new" {
				t.Fatalf("revive JSON = %s, want agent_session_id conv-new", out.String())
			}
			continue
		}
		if !strings.Contains(out.String(), "on conversation conv-new") {
			t.Fatalf("revive text = %q, want the resumed conversation named", out.String())
		}
	}

	fake := &fakeSessions{session: sessioncmd.Session{ID: "beef1234", Name: "api-worker"}}
	var out bytes.Buffer
	if err := runRevive(&out, fake, []string{"beef1234"}, "cafe0001"); err != nil {
		t.Fatalf("plain revive: %v", err)
	}
	if fake.resume != "" {
		t.Fatalf("plain revive passed resume %q", fake.resume)
	}
}

func TestReviveHelpNamesTheResumeFlag(t *testing.T) {
	fake := &fakeSessions{session: sessioncmd.Session{ID: "beef1234"}}
	var out bytes.Buffer
	if err := runRevive(&out, fake, []string{"--help"}, "cafe0001"); err != ErrUsageShown {
		t.Fatalf("revive --help = %v, want usage shown", err)
	}
	if !strings.Contains(out.String(), "usage: agent-manager revive <session-id> [--resume <conversation-id>] [--json]") || !strings.Contains(out.String(), "-resume") {
		t.Fatalf("revive help = %q", out.String())
	}
	out.Reset()
	if err := runRevive(&out, fake, []string{"beef1234", "--resume"}, "cafe0001"); err == nil {
		t.Fatal("revive --resume without a value succeeded")
	}
}
