package connections

import (
	"slices"
	"strings"

	remote "github.com/YoanWai/agent-manager/internal/remote/value"
	uirail "github.com/YoanWai/agent-manager/internal/ui/rail"
)

// Kind is which of a connection's rows a target names.
type Kind uint8

const (
	ConnectionRow Kind = iota
	GroupRow
	SessionRow
)

// Target is a row on a connection as the rail names it: the connection
// itself, one of its groups, or an agent or terminal by ID.
type Target struct {
	Kind  Kind
	Host  string
	Group string
	ID    string
}

type Row struct {
	Kind     Kind
	Host     string
	Group    string
	Ref      remote.Ref
	Name     string
	Status   string
	Terminal bool
	Archived bool
	Queued   int
	// Terminals counts the host's terminals nested under an agent, which
	// its delete takes with it.
	Terminals int
}

// Row finds the target's row; an agent or terminal the last snapshot does
// not list has none.
func (c *Connections) Row(target Target) (Row, bool) {
	row := Row{Kind: target.Kind, Host: target.Host, Group: target.Group}
	if target.Kind != SessionRow {
		return row, true
	}
	host := c.hosts[target.Host]
	for _, sess := range host.Sessions {
		if sess.ID == target.ID {
			row = row.of(sess, false)
			for _, term := range host.Terminals {
				if term.ParentID == sess.ID {
					row.Terminals++
				}
			}
			return row, true
		}
	}
	for _, term := range host.Terminals {
		if term.ID == target.ID {
			return row.of(term, true), true
		}
	}
	return Row{}, false
}

// Nested are the ids of the host's terminals nested under an agent, which
// its delete takes with it.
func (c *Connections) Nested(host, id string) []string {
	var ids []string
	for _, term := range c.hosts[host].Terminals {
		if term.ParentID == id {
			ids = append(ids, term.ID)
		}
	}
	return ids
}

// Subtree is what deleting a group on a host takes, from its last snapshot:
// how many groups are nested under it, and the ids of every agent and
// terminal filed in it or them, archived ones included, as the host's
// delete-group selects them.
func (c *Connections) Subtree(host, path string) (subgroups int, sessions []string) {
	state := c.hosts[host]
	for _, group := range state.Groups {
		if strings.HasPrefix(group.Path, path+"/") {
			subgroups++
		}
	}
	for _, sess := range slices.Concat(state.Sessions, state.Terminals) {
		if uirail.InGroupSubtree(sess.Group, path) {
			sessions = append(sessions, sess.ID)
		}
	}
	return subgroups, sessions
}

func (r Row) of(sess Session, terminal bool) Row {
	r.Ref = remote.Ref{Host: r.Host, ID: sess.ID}
	r.Name, r.Status, r.Group, r.Archived, r.Queued = sess.Name, sess.Status, sess.Group, sess.Archived, sess.Queued
	r.Terminal = terminal
	return r
}

// TroubleLabel names a failed refresh in a few words for the connection's
// row, telling a host ssh cannot reach from one it reaches where
// agent-manager is missing or on another version.
func TroubleLabel(trouble remote.Trouble) string {
	switch trouble {
	case remote.TroubleUnreachable:
		return "unreachable"
	case remote.TroubleMissing:
		return "agent-manager missing"
	case remote.TroubleOutdated:
		return "agent-manager too old"
	case remote.TroubleNewer:
		return "agent-manager newer"
	}
	return "error"
}
