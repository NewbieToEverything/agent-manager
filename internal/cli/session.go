package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/remote"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/store"
)

const (
	usageSessions      = "sessions [--json]"
	usageSnapshot      = "snapshot --json"
	usageSpawn         = "spawn [--name <name>] [--prompt <text>] [--saved <name>] [--tool <cli>] [--model <model>] [--effort <level>] [--profile <name>] [--env <name>] [--group <path>] [--directory <path>] [--worktree] [--resume <id>] [--json]"
	usageSend          = `send <session-id> ["<message>"] [--saved <name>] [--from <name>] [--json]`
	usageType          = `type <session-id> "<prompt>" [--json]`
	usageRead          = "read <session-id> [--styled] [--json]"
	usageFocus         = "focus <session-id> [--json]"
	usageSelect        = "select <session-id> [--json]"
	usageWait          = "wait <session-id> [--until <state>] [--timeout <duration>] [--json]"
	usageMessageStatus = "message-status <message-id> [--json]"
	usageKill          = "kill <session-id> [--json]"
	usageDelete        = "delete <session-id> [--json]"
	usageRevive        = "revive <session-id> [--resume <conversation-id>] [--json]"
	usageArchive       = "archive <session-id> [--restore|--subtree|--with-sessions=<id,...>] [--json]"
	usageMove          = "move <session-id> <group> [--json]"
	usageReorder       = "reorder <session-id|group-path> (--up | --down | --to <position>) [--json]"
	usageRenameSession = `rename-session <session-id> "<name>" [--json]`
	usageArchiveSelf   = "archive-self [--cancel] [--json]"
	usageKillSelf      = "kill-self [--cancel] [--json]"
	usageGroups        = "groups [--json]"
	usageCreateGroup   = "create-group <path> [--directory <path>] [--json]"
	usageDeleteGroup   = "delete-group <path> [--with-sessions=<id,...>] [--json]"
	usageRenameGroup   = `rename-group <path> "<name>" [--json]`
)

type sessionCommands interface {
	List(sessionID string) ([]sessioncmd.Session, error)
	Snapshot(sessionID string) (sessioncmd.Snapshot, error)
	Create(sessionID string, opts sessioncmd.CreateSessionOptions) (sessioncmd.Session, error)
	Send(sessionID, targetID, message string) (sessioncmd.SendResult, error)
	SendFrom(sessionID, senderName, targetID, message string) (sessioncmd.SendResult, error)
	Type(sessionID, targetID, prompt string) (sessioncmd.Session, error)
	ExpandSaved(name, text string) (string, error)
	Read(sessionID, targetID string) (sessioncmd.SessionScreen, error)
	ReadStyled(sessionID, targetID string) (sessioncmd.SessionScreen, error)
	Focus(targetID string, enter bool) (sessioncmd.Session, error)
	Wait(ctx context.Context, sessionID, targetID string, until []string, timeout time.Duration) (sessioncmd.WaitResult, error)
	MessageStatus(sessionID string, messageID int64) (sessioncmd.MessageState, error)
	Kill(sessionID, targetID string) (sessioncmd.Session, error)
	Delete(sessionID, targetID string) (sessioncmd.Deletion, error)
	Revive(sessionID, targetID string) (sessioncmd.Session, error)
	ReviveConversation(sessionID, targetID, resume string) (sessioncmd.Session, error)
	Archive(sessionID, targetID string, archived bool) (sessioncmd.Session, error)
	Move(sessionID, targetID, group string) (sessioncmd.Session, error)
	Reorder(sessionID, target string, delta, to int) (sessioncmd.Reordered, error)
	RenameSession(sessionID, targetID, name string) (sessioncmd.Session, error)
	EndAfterTurn(sessionID, action string) (sessioncmd.AfterTurn, error)
	CancelAfterTurn(sessionID string) (sessioncmd.AfterTurn, error)
	Groups(sessionID string) ([]sessioncmd.Group, error)
	CreateGroup(sessionID, path, directory string) (sessioncmd.Group, error)
	DeleteGroup(sessionID, path string) (sessioncmd.GroupRemoval, error)
	DeleteGroupWithSessions(sessionID, path string, confirmed []string) (sessioncmd.GroupDeletion, error)
	RenameGroup(sessionID, path, name string) (sessioncmd.Group, error)
}

func newSessions(configDir string) sessionCommands {
	return sessioncmd.NewSessions(configDir, sessioncmd.CLIVocabulary())
}

func sessionSection() section {
	return sessionSectionWith(newSessions)
}

// moveLayer reaches this host's sessions and, for a host::id, the SSH
// connection it names.
type moveLayer struct {
	sessionCommands
	hosts func() (*remote.Client, error)
}

func storedHosts(configDir string) func() (*remote.Client, error) {
	return func() (*remote.Client, error) {
		st, err := store.Open(filepath.Join(configDir, "state.db"))
		if err != nil {
			return nil, err
		}
		defer st.Close()
		stored, err := st.Connections()
		if err != nil {
			return nil, err
		}
		connections := make([]remote.Connection, len(stored))
		for i, conn := range stored {
			connections[i] = remote.Connection(conn)
		}
		client := remote.New(configDir)
		client.SetConnections(connections)
		return client, nil
	}
}

func sessionSectionWith(open func(string) sessionCommands) section {
	return section{
		title: "Agent sessions",
		commands: []command{
			{name: "sessions", usage: usageSessions, about: "list every agent session with its id, CLI, group, directory and status; call it before delegating anything", run: bind(open, runSessions)},
			{name: "snapshot", usage: usageSnapshot, about: "print every session, terminal and group on this host, archived ones included, and whether a manager is running here, as one JSON document another manager reads over SSH", run: bind(open, runSnapshot)},
			{name: "spawn", usage: usageSpawn, about: "start another agent CLI on a task of its own, so independent work runs beside you instead of queued behind you", run: bind(open, runSpawn)},
			{name: "send", usage: usageSend, about: "queue a message for another agent; it is typed in once that agent is at rest, so it never lands on an approval prompt", run: bind(open, runSend)},
			{name: "type", usage: usageType, about: "type a prompt into an agent's pane and submit it now, as the user's quick bar does; only for a caller with no session here, such as a manager on another machine over SSH", run: bind(open, runType)},
			{name: "read", usage: usageRead, about: "read what another agent's screen currently shows", run: bind(open, runRead)},
			{name: "focus", usage: usageFocus, about: "open a session in the running manager the way enter does, unfolding its groups first; a dialog holding input stays open and the cursor moves under it", run: callerless(open, runFocus)},
			{name: "select", usage: usageSelect, about: "move the running manager's cursor to a session's row without opening it, unfolding its groups first", run: callerless(open, runSelect)},
			{name: "wait", usage: usageWait, about: "park until another session stops working, instead of reading its screen in a loop; exits non-zero when it timed out", run: bind(open, runWait)},
			{name: "message-status", usage: usageMessageStatus, about: "check whether a message you sent is queued, held, submitted, delivered, unsubmitted, dropped or answered", run: bind(open, runMessageStatus)},
			{name: "kill", usage: usageKill, about: "stop another agent's process, ending whatever it is doing; its row keeps the last screen", run: bind(open, runKill)},
			{name: "delete", usage: usageDelete, about: "remove a finished session the way the delete key does, its terminals, worktree and am/ branch included; a worktree with work that exists nowhere else stays, and the notice says so", run: bind(open, runDelete)},
			{name: "revive", usage: usageRevive, about: "bring a dead session back on its old row, resuming the conversation it held; an agent that quit inside a live pane comes back there", run: bind(open, runRevive)},
			{name: "archive", usage: usageArchive, about: "file a finished session out of the active list, or restore it with --restore", run: bind(open, runArchive)},
			{name: "move", usage: usageMove, about: "file a session under another existing group, the way the move key does; an empty group is the root, and a host::id moves it on that SSH connection", run: bind(func(configDir string) moveLayer { return moveLayer{open(configDir), storedHosts(configDir)} }, runMove)},
			{name: "reorder", usage: usageReorder, about: "move a session or a group one row up or down among its siblings, or to a 0-based position, the way K and J do; the order persists", run: bind(open, runReorder)},
			{name: "rename-session", usage: usageRenameSession, about: "rename an agent or a terminal the way the rename key does, its worktree branch included; only for a caller with no session here, such as a manager on another machine over SSH", run: bind(open, runRenameSession)},
			{name: "archive-self", usage: usageArchiveSelf, about: "archive this session once the current turn ends, the way the archive key does; --cancel withdraws a pending archive or kill", run: bind(open, runArchiveSelf)},
			{name: "kill-self", usage: usageKillSelf, about: "stop this session's agent once the current turn ends, keeping its row for revive; --cancel withdraws a pending archive or kill", run: bind(open, runKillSelf)},
			{name: "groups", usage: usageGroups, about: "list the groups sessions and terminals are filed under", run: bind(open, runGroups)},
			{name: "create-group", usage: usageCreateGroup, about: "create a group so a fleet you spawn stays together in the user's list", run: bind(open, runCreateGroup)},
			{name: "delete-group", usage: usageDeleteGroup, about: "remove a group whose work is done; sessions still in it move to the root rather than stopping, unless --with-sessions deletes them with it as the user's delete key does", run: bind(open, runDeleteGroup)},
			{name: "rename-group", usage: usageRenameGroup, about: "rename a group where it stands, its subgroups and sessions moving with it, the way the edit card's name does; only for a caller with no session here", run: bind(open, runRenameGroup)},
		},
	}
}

func runSessions(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageSessions)
	asJSON := jsonFlag(set)
	if _, err := parseCommand(out, set, args, 0, 0); err != nil {
		return err
	}
	listed, err := sessions.List(sessionID)
	if err != nil {
		return err
	}
	return emit(out, *asJSON, listed, sessioncmd.FormatSessionList(listed))
}

func runSnapshot(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageSnapshot)
	asJSON := jsonFlag(set)
	if _, err := parseCommand(out, set, args, 0, 0); err != nil {
		return err
	}
	if !*asJSON {
		return usageError(usageSnapshot)
	}
	snapshot, err := sessions.Snapshot(sessionID)
	if err != nil {
		return err
	}
	return writeJSON(out, snapshot)
}

func runSpawn(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageSpawn)
	name := set.String("name", "", "kebab-case name naming the work it will do; the new agent names itself when this is empty")
	prompt := set.String("prompt", "", "first task to hand it, written as a full instruction, since it cannot see your conversation")
	saved := set.String("saved", "", "saved prompt to put in front of the first task; resolved when creating the session")
	tool := set.String("tool", "", "agent CLI to run; defaults to the caller's CLI, or to the one picked in settings from a terminal or with no caller")
	model := set.String("model", "", "model to run it on, one the CLI lists; defaults to the CLI's own, and a restart, revive or fork keeps it")
	effort := set.String("effort", "", "reasoning effort, one the model takes; defaults to the CLI's own")
	profile := set.String("profile", "", "profile to launch the CLI under, for a CLI that has them")
	environment := set.String("env", "", "environment profile to launch under; defaults to the group's, else to yours; pass an empty string for none")
	group := set.String("group", "", "existing group path to file it under; pass an empty string for the root group")
	directory := set.String("directory", "", "existing directory it works in; defaults to yours, or to the group's inherited path")
	worktree := set.Bool("worktree", false, "give it its own git worktree and branch, which is what keeps parallel agents off each other's files")
	resume := set.String("resume", "", "conversation id the CLI saved earlier, to open instead of a new one; pass the directory it was saved in")
	asJSON := jsonFlag(set)
	if _, err := parseCommand(out, set, args, 0, 0); err != nil {
		return err
	}
	opts := sessioncmd.CreateSessionOptions{
		Tool:      *tool,
		Name:      *name,
		Directory: *directory,
		Prompt:    *prompt,
		Preset:    *saved,
		Model:     *model,
		Effort:    *effort,
		Profile:   *profile,
		Resume:    *resume,
	}
	// An omitted group inherits this session's, and an omitted worktree the
	// group's default, so only a flag the caller actually typed is passed on.
	set.Visit(func(given *flag.Flag) {
		switch given.Name {
		case "group":
			opts.Group = group
		case "worktree":
			opts.Worktree = worktree
		case "env":
			opts.Environment = environment
		}
	})
	created, err := sessions.Create(sessionID, opts)
	if err != nil {
		return err
	}
	return emit(out, *asJSON, created, "created "+sessioncmd.FormatSession(created))
}

func runSend(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageSend)
	saved := set.String("saved", "", "saved prompt to put in front of the message; the message can be omitted when this is set")
	from := set.String("from", "", "name to send as when this runs outside any session on this machine, as an agent on another machine does over SSH; the message says no reply can reach it")
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 2)
	if err != nil {
		return err
	}
	message := ""
	if len(operands) == 2 {
		message = operands[1]
	}
	if message == "" && *saved == "" {
		return usageError(usageSend)
	}
	text, err := sessions.ExpandSaved(*saved, message)
	if err != nil {
		return err
	}
	fromGiven := false
	set.Visit(func(given *flag.Flag) { fromGiven = fromGiven || given.Name == "from" })
	var result sessioncmd.SendResult
	if fromGiven {
		result, err = sessions.SendFrom(sessionID, *from, operands[0], text)
	} else {
		result, err = sessions.Send(sessionID, operands[0], text)
	}
	if err != nil {
		return err
	}
	return emit(out, *asJSON, result, sessioncmd.FormatSendResult(result, operands[0]))
}

func runType(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageType)
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 2, 2)
	if err != nil {
		return err
	}
	typed, err := sessions.Type(sessionID, operands[0], operands[1])
	if err != nil {
		return err
	}
	return emit(out, *asJSON, typed, "typed into "+sessioncmd.FormatSession(typed))
}

func runRead(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageRead)
	styled := styledFlag(set)
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	read := sessions.Read
	if *styled {
		read = sessions.ReadStyled
	}
	screen, err := read(sessionID, operands[0])
	if err != nil {
		return err
	}
	return emit(out, *asJSON, screen, sessioncmd.FormatSessionScreen(screen))
}

// callerless binds a command that acts as no session, so it never asks tmux
// which pane started it.
func callerless(open func(string) sessionCommands, run func(io.Writer, sessionCommands, []string) error) Command {
	return func(args []string, _ func() string, configDir string) error {
		return run(os.Stdout, open(configDir), args)
	}
}

func runFocus(out io.Writer, sessions sessionCommands, args []string) error {
	return runBringForward(out, sessions, args, usageFocus, true)
}

func runSelect(out io.Writer, sessions sessionCommands, args []string) error {
	return runBringForward(out, sessions, args, usageSelect, false)
}

// runBringForward reports a refusal as a JSON object too when --json is
// given, so a script reading stdout sees why nothing moved.
func runBringForward(out io.Writer, sessions sessionCommands, args []string, usage string, enter bool) error {
	set := newFlagSet(usage)
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	target, err := sessions.Focus(operands[0], enter)
	if err != nil {
		if *asJSON {
			if jsonErr := writeJSON(out, map[string]string{"error": err.Error()}); jsonErr != nil {
				return jsonErr
			}
		}
		return err
	}
	verb := "selected "
	if enter {
		verb = "focused "
	}
	return emit(out, *asJSON, target, verb+sessioncmd.FormatSession(target))
}

// runWait exits non-zero when the session never reached an awaited state, so
// `agent-manager wait <id> && next-step` reads the outcome the way a shell
// caller expects. The result still goes out first, JSON included.
func runWait(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageWait)
	var until stringList
	set.Var(&until, "until", "state that ends the wait, repeatable or comma separated; defaults to every state meaning the session stopped working")
	timeout := set.Duration("timeout", 0, "how long to wait before giving up, default "+sessioncmd.DefaultWaitTimeout.String()+", maximum "+sessioncmd.MaxWaitTimeout.String())
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	result, err := sessions.Wait(context.Background(), sessionID, operands[0], until, *timeout)
	if err != nil {
		return err
	}
	human := sessioncmd.FormatWaitResult(result)
	if !result.Reached {
		if *asJSON {
			if err := writeJSON(out, result); err != nil {
				return err
			}
		}
		return errors.New(human)
	}
	return emit(out, *asJSON, result, human)
}

func runMessageStatus(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageMessageStatus)
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	messageID, err := strconv.ParseInt(operands[0], 10, 64)
	if err != nil {
		return fmt.Errorf("message id %q is not a number; agent-manager send prints the id it queued", operands[0])
	}
	state, err := sessions.MessageStatus(sessionID, messageID)
	if err != nil {
		return err
	}
	return emit(out, *asJSON, state, sessioncmd.FormatMessageState(state))
}

func runKill(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageKill)
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	killed, err := sessions.Kill(sessionID, operands[0])
	if err != nil {
		return err
	}
	return emit(out, *asJSON, killed, "killed "+sessioncmd.FormatSession(killed))
}

func runDelete(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageDelete)
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	deleted, err := sessions.Delete(sessionID, operands[0])
	if err != nil {
		return err
	}
	return emit(out, *asJSON, deleted, sessioncmd.FormatDeletion(deleted))
}

func runRevive(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageRevive)
	resume := set.String("resume", "", "conversation id to resume instead of the one the session holds; later revives keep it")
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	revived, err := sessions.ReviveConversation(sessionID, operands[0], *resume)
	if err != nil {
		return err
	}
	return emit(out, *asJSON, revived, "revived "+sessioncmd.FormatSession(revived))
}

func runArchive(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageArchive)
	restore := set.Bool("restore", false, "put an archived session back on the active list")
	subtree := set.Bool("subtree", false, "archive nested agents too, without stopping their panes")
	confirmed := set.String("with-sessions", "", "exact IDs of the session and descendants confirmed for archive")
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	hasConfirmed := false
	set.Visit(func(given *flag.Flag) {
		hasConfirmed = hasConfirmed || given.Name == "with-sessions"
	})
	if *restore && (*subtree || hasConfirmed) || *subtree && hasConfirmed {
		return fmt.Errorf("choose only one of --restore, --subtree and --with-sessions")
	}
	if hasConfirmed && strings.TrimSpace(*confirmed) == "" {
		return fmt.Errorf("--with-sessions requires at least one session id")
	}
	var updated sessioncmd.Session
	if scoped, ok := sessions.(interface {
		ArchiveScoped(string, string, bool, bool, []string) (sessioncmd.Session, error)
	}); ok {
		var ids []string
		if *confirmed != "" {
			ids = strings.Split(*confirmed, ",")
		}
		updated, err = scoped.ArchiveScoped(sessionID, operands[0], !*restore, *subtree, ids)
	} else if *subtree || hasConfirmed {
		return fmt.Errorf("scoped archive is unavailable")
	} else {
		updated, err = sessions.Archive(sessionID, operands[0], !*restore)
	}
	if err != nil {
		return err
	}
	return emit(out, *asJSON, updated, sessioncmd.FormatArchiveState(updated))
}

func runMove(out io.Writer, layer moveLayer, args []string, sessionID string) error {
	set := newFlagSet(usageMove)
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 2, 2)
	if err != nil {
		return err
	}
	var moved sessioncmd.Session
	if ref, ok := remote.ParseRef(operands[0]); ok {
		moved, err = moveOnHost(layer, ref, operands[1], sessionID)
	} else {
		moved, err = layer.Move(sessionID, operands[0], operands[1])
	}
	if err != nil {
		return err
	}
	return emit(out, *asJSON, moved, "moved "+sessioncmd.FormatSession(moved))
}

// moveOnHost runs the host's own move, which checks the group there. Like
// the MCP tools, it reaches a host only for a caller inside Agent Manager.
func moveOnHost(layer moveLayer, ref remote.Ref, group, sessionID string) (sessioncmd.Session, error) {
	if err := sessioncmd.RequireCaller(sessionID); err != nil {
		return sessioncmd.Session{}, err
	}
	client, err := layer.hosts()
	if err != nil {
		return sessioncmd.Session{}, err
	}
	moved, err := client.Move(context.Background(), ref, group)
	if err != nil {
		return sessioncmd.Session{}, err
	}
	moved.ID = remote.Ref{Host: ref.Host, ID: moved.ID}.String()
	if moved.SpawnedBy != "" {
		moved.SpawnedBy = remote.Ref{Host: ref.Host, ID: moved.SpawnedBy}.String()
	}
	return moved, nil
}

func runReorder(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageReorder)
	up := set.Bool("up", false, "move one row up")
	down := set.Bool("down", false, "move one row down")
	to := set.Int("to", -1, "move to this 0-based position among its siblings")
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	delta, picked := 0, 0
	if *up {
		delta, picked = -1, picked+1
	}
	if *down {
		delta, picked = 1, picked+1
	}
	set.Visit(func(f *flag.Flag) {
		if f.Name == "to" {
			picked++
		}
	})
	if picked != 1 || (delta == 0 && *to < 0) {
		return fmt.Errorf("pick exactly one of --up, --down or --to; usage: agent-manager %s", usageReorder)
	}
	if _, ok := remote.ParseRef(operands[0]); ok {
		return errors.New("reorder works on this host's sessions and groups only")
	}
	result, err := sessions.Reorder(sessionID, operands[0], delta, *to)
	if err != nil {
		return err
	}
	return emit(out, *asJSON, result, sessioncmd.FormatReordered(result))
}

func runRenameSession(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageRenameSession)
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 2, 2)
	if err != nil {
		return err
	}
	renamed, err := sessions.RenameSession(sessionID, operands[0], operands[1])
	if err != nil {
		return err
	}
	return emit(out, *asJSON, renamed, "renamed "+sessioncmd.FormatSession(renamed))
}

func runArchiveSelf(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	return runEndSelf(out, sessions, args, sessionID, usageArchiveSelf, store.AfterTurnArchive)
}

func runKillSelf(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	return runEndSelf(out, sessions, args, sessionID, usageKillSelf, store.AfterTurnKill)
}

func runEndSelf(out io.Writer, sessions sessionCommands, args []string, sessionID, usage, action string) error {
	set := newFlagSet(usage)
	cancel := set.Bool("cancel", false, "withdraw the archive or kill this session has pending")
	asJSON := jsonFlag(set)
	if _, err := parseCommand(out, set, args, 0, 0); err != nil {
		return err
	}
	var result sessioncmd.AfterTurn
	var err error
	if *cancel {
		result, err = sessions.CancelAfterTurn(sessionID)
	} else {
		result, err = sessions.EndAfterTurn(sessionID, action)
	}
	if err != nil {
		return err
	}
	return emit(out, *asJSON, result, sessioncmd.FormatAfterTurn(result))
}

func runGroups(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageGroups)
	asJSON := jsonFlag(set)
	if _, err := parseCommand(out, set, args, 0, 0); err != nil {
		return err
	}
	listed, err := sessions.Groups(sessionID)
	if err != nil {
		return err
	}
	return emit(out, *asJSON, listed, sessioncmd.FormatGroupList(listed))
}

func runCreateGroup(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageCreateGroup)
	directory := set.String("directory", "", "default working directory sessions created in this group inherit")
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	created, err := sessions.CreateGroup(sessionID, operands[0], *directory)
	if err != nil {
		return err
	}
	return emit(out, *asJSON, created, "created group "+created.Path)
}

func runDeleteGroup(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageDeleteGroup)
	var withSessions bool
	var confirmed []string
	set.Func("with-sessions", "delete the sessions in the group too, as the delete key does; the ids are the ones the user confirmed, empty for none, and any other set there refuses", func(value string) error {
		withSessions = true
		if value != "" {
			confirmed = strings.Split(value, ",")
		}
		return nil
	})
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 1, 1)
	if err != nil {
		return err
	}
	if withSessions {
		deletion, err := sessions.DeleteGroupWithSessions(sessionID, operands[0], confirmed)
		if err != nil {
			return err
		}
		return emit(out, *asJSON, deletion, sessioncmd.FormatGroupDeletion(deletion))
	}
	removal, err := sessions.DeleteGroup(sessionID, operands[0])
	if err != nil {
		return err
	}
	return emit(out, *asJSON, removal, sessioncmd.FormatGroupRemoval(removal))
}

func runRenameGroup(out io.Writer, sessions sessionCommands, args []string, sessionID string) error {
	set := newFlagSet(usageRenameGroup)
	asJSON := jsonFlag(set)
	operands, err := parseCommand(out, set, args, 2, 2)
	if err != nil {
		return err
	}
	renamed, err := sessions.RenameGroup(sessionID, operands[0], operands[1])
	if err != nil {
		return err
	}
	return emit(out, *asJSON, renamed, "renamed group "+operands[0]+" to "+renamed.Path)
}
