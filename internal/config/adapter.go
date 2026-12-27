package config

import (
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/catalog/value"
	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/mcpreg"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
)

// Adapter is what a CLI's folder does in code, where its definition cannot
// say it. The manager asks for a step by its field and never by the CLI's
// name, and a nil field is a step the CLI does not have. A CLI that needs
// something no field covers gets a new field here, so the rest of the manager
// stays free of any one CLI.
type Adapter struct {
	// Screen turns a captured pane, escape sequences included, into the plain
	// text the rules read, for a CLI whose screen needs more than its escapes
	// taken out.
	Screen func(pane string) string

	// Prepare readies the CLI for a launch and returns the command to run. It
	// comes before the steps below, on every OS.
	Prepare func(command string) (string, error)
	// MCP gives the CLI the agent-manager MCP server. Without it the agent is
	// told of the manager's subcommands instead.
	MCP mcpreg.Registrar
	// Report wires a launch so the agent reports each conversation it
	// switches to.
	Report func(target sessionreport.Target, command string, env map[string]string) (string, error)
	// StatusHooks wires the CLI's own lifecycle hooks to write its state to
	// the session's status file, which outranks what the rules read. Hooks that
	// name the conversation report it as well, and such a CLI has no Report.
	StatusHooks func(target sessionreport.Target, command string) (string, error)

	// Conversations finds the conversation a launch started, for a CLI that
	// mints its own id.
	Conversations agentsession.Store
	// Saved reports whether the CLI holds a conversation, for one without
	// Conversations or whose listing can leave it out.
	Saved func(id string, launch agentsession.Launch) (bool, error)
	// Follow reads which conversation a running agent is on, for a CLI that
	// reports no switch itself.
	Follow conversation.Follower
	// Closing reads the conversation a CLI names only as it quits: the one the
	// agent wrote between since and until, where a zero until sets no bound.
	Closing func(agent conversation.Agent, since, until time.Time, launch agentsession.Launch) (string, error)
	// Transcript reads the last exchange from the CLI's own record of a
	// conversation.
	Transcript *agentsession.Transcript

	// Models asks CatalogCommand for the models, efforts and profiles a
	// session can launch with.
	Models value.Reader

	// SessionFile locates the file a fork_command loads through {session_file}.
	SessionFile func(launch agentsession.Launch, id string) (string, error)
	// Fork copies a conversation through the CLI and returns the copy's id,
	// which a fork_command opens through {new_id}.
	Fork func(launch agentsession.Launch, id string) (string, error)
	// Forks lists the forks of a conversation the CLI recorded at or after
	// since, for one that forks only through fork_keys.
	Forks func(launch agentsession.Launch, id string, since time.Time) ([]string, error)
}

// HasSaved reports whether the CLI called name saved conversation id where
// launch starts it.
func (cli CLI) HasSaved(name, id string, launch agentsession.Launch) (bool, error) {
	switch {
	case cli.Saved != nil:
		return cli.Saved(id, launch)
	case cli.Conversations != nil:
		return agentsession.SavedIn(cli.Conversations, name, id, launch)
	}
	return false, agentsession.ErrNoStore
}

// SetupError stops a launch that one command, run once, unblocks.
type SetupError struct {
	Binary string
	// Reason is the line an agent or a status row reads.
	Reason string
	// Explained is what the launch card says.
	Explained string
	// Command unblocks the launch, empty when the manager cannot name it.
	Command string
}

func (e SetupError) Error() string { return e.Reason }
