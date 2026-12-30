// Package connections is the SSH connections in the UI: the stored list,
// what each host's last refresh left, which refreshes are in flight, the
// row a selection names, the selected row's screen and the add and edit
// dialog. It works on copied values; the root adapters run the SSH client,
// the store and the effect lane, and paint the rows into the rail.
package connections

import (
	"slices"
	"time"

	remote "github.com/YoanWai/agent-manager/internal/remote/value"
)

// Host is what the last refreshes of one connection left, copied from the
// client. The rows are the last good snapshot's, kept while the host is
// unreachable.
type Host struct {
	OK       bool
	Err      string
	Trouble  remote.Trouble
	Failures int
	// Attempted is when the last refresh ran, successful or not.
	Attempted    time.Time
	ManagerAwake bool
	Groups       []Group
	Sessions     []Session
	Terminals    []Session
}

type Group struct {
	Path     string
	Archived bool
}

type Session struct {
	ID, Name, Tool, Directory, Group, Status, ParentID string
	Branch, AgentSessionID                             string
	Archived                                           bool
	Queued                                             int
}

// pollEvery and slowestPoll bound the time between two polls of a
// reachable host: the first after rows that changed, the second once they
// have stayed the same.
const (
	pollEvery   = 2 * time.Second
	slowestPoll = 8 * time.Second
	// pollSlack lets a workspace pass that lands early count. Passes vary
	// by hundreds of milliseconds, and one missed costs a whole pass.
	pollSlack = pollEvery / 2
)

// poll is when a host's last refresh started and how long the host rests
// before its next poll.
type poll struct {
	started time.Time
	wait    time.Duration
}

// Connections holds the list and each host's state. gen counts list
// changes, so a refresh of a connection since removed or repointed cannot
// land on the list that replaced it.
type Connections struct {
	list []remote.Connection
	gen  uint64
	// Unchanged destinations can accept refreshes from an earlier list generation.
	since   map[string]uint64
	hosts   map[string]Host
	polling map[string]bool
	polls   map[string]poll
	owed    map[string]bool
	Preview Preview
}

// SetList adopts the stored connections. A host no longer listed, or
// listed with another destination or path, loses its last refresh.
func (c *Connections) SetList(list []remote.Connection) {
	c.gen++
	previous := c.list
	c.list = slices.Clone(list)
	kept := map[string]Host{}
	for _, conn := range c.list {
		if host, ok := c.hosts[conn.Name]; ok && slices.Contains(previous, conn) {
			kept[conn.Name] = host
		}
	}
	c.hosts = kept
	c.since = make(map[string]uint64, len(list))
	for _, conn := range list {
		c.since[conn.Name] = c.gen
	}
	c.polling = map[string]bool{}
	c.polls = map[string]poll{}
	c.owed = map[string]bool{}
}

// AdoptOrder keeps refreshes for unchanged destinations while adopting a saved list.
func (c *Connections) AdoptOrder(list []remote.Connection) {
	kept := make(map[string]bool, len(list))
	for _, conn := range list {
		if slices.Contains(c.list, conn) {
			kept[conn.Name] = true
		}
	}
	if len(kept) != len(list) {
		c.gen++
	}
	for _, conn := range c.list {
		if !kept[conn.Name] {
			delete(c.hosts, conn.Name)
			delete(c.polling, conn.Name)
			delete(c.polls, conn.Name)
			delete(c.owed, conn.Name)
			delete(c.since, conn.Name)
		}
	}
	for _, conn := range list {
		if !kept[conn.Name] {
			c.since[conn.Name] = c.gen
		}
	}
	c.list = slices.Clone(list)
}

func (c *Connections) List() []remote.Connection { return c.list }

func (c *Connections) Gen() uint64 { return c.gen }

func (c *Connections) Connection(name string) (remote.Connection, bool) {
	for _, conn := range c.list {
		if conn.Name == name {
			return conn, true
		}
	}
	return remote.Connection{}, false
}

// Host is the host's last refresh; seen is false before its first.
func (c *Connections) Host(name string) (host Host, seen bool) {
	host, seen = c.hosts[name]
	return host, seen
}

// StartRefresh claims a refresh of host, unless it is no longer listed,
// one is already in flight, or it failed and is still resting. One refused
// for a refresh in flight, whose rows may be older than the caller's
// action, is owed once that refresh lands.
func (c *Connections) StartRefresh(host string, now time.Time) bool {
	if c.claim(host, now) {
		return true
	}
	if c.polling[host] {
		c.owed[host] = true
	}
	return false
}

func (c *Connections) claim(host string, now time.Time) bool {
	if _, listed := c.Connection(host); !listed || c.polling[host] || c.resting(host, now) {
		return false
	}
	c.polling[host] = true
	last := c.polls[host]
	last.started = now
	c.polls[host] = last
	return true
}

// StartPoll claims the timed refresh of host, which a reachable host gets
// once its wait since the last refresh started has passed.
func (c *Connections) StartPoll(host string, now time.Time) bool {
	last := c.polls[host]
	if state, seen := c.hosts[host]; seen && state.OK && now.Sub(last.started)+pollSlack < last.wait {
		return false
	}
	return c.claim(host, now)
}

// TakeOwed reports, once, whether a refresh of host was refused while the
// one that just landed was in flight.
func (c *Connections) TakeOwed(host string) bool {
	owed := c.owed[host]
	delete(c.owed, host)
	return owed
}

// Refreshed records a refresh of host started for list generation gen,
// and reports whether it landed. Rows that came back the same double the
// host's wait before its next poll, unless a refresh is owed.
func (c *Connections) Refreshed(host string, gen uint64, state Host) bool {
	since, listed := c.since[host]
	if !listed || gen < since {
		return false
	}
	delete(c.polling, host)
	last := c.polls[host]
	if previous, seen := c.hosts[host]; seen && !c.owed[host] && previous.OK && state.OK && sameRows(previous, state) {
		last.wait = min(2*max(last.wait, pollEvery), slowestPoll)
	} else {
		last.wait = pollEvery
	}
	c.polls[host] = last
	c.hosts[host] = state
	return true
}

func sameRows(a, b Host) bool {
	return a.ManagerAwake == b.ManagerAwake && slices.Equal(a.Groups, b.Groups) &&
		slices.Equal(a.Sessions, b.Sessions) && slices.Equal(a.Terminals, b.Terminals)
}

// resting reports whether a host that failed its last refresh is still
// inside the wait before its next try.
func (c *Connections) resting(host string, now time.Time) bool {
	state, seen := c.hosts[host]
	return seen && !state.OK && now.Sub(state.Attempted) < remote.RetryWait(state.Failures)
}

// Offline is the refusal for a call to a host whose last refresh failed;
// a host never reached yet is still tried.
func (c *Connections) Offline(host string) (string, bool) {
	state, seen := c.hosts[host]
	if !seen || state.OK {
		return "", false
	}
	return state.Err, true
}
