package conversation

import (
	"time"

	"github.com/YoanWai/agent-manager/internal/agentsession"
)

// Reader keeps what following running agents has read so far, so a poll
// reads only what is new.
type Reader struct {
	kept      map[any]any
	processes map[[2]int]bool
}

// Kept returns what r keeps under key, empty on first use. The key is a type
// of the CLI's own, so no two CLIs share one.
func Kept[State any](r *Reader, key any) *State {
	if state, ok := r.kept[key].(*State); ok {
		return state
	}
	if r.kept == nil {
		r.kept = map[any]any{}
	}
	state := new(State)
	r.kept[key] = state
	return state
}

// Following is one look at which conversation a running agent is on.
type Following struct {
	Reader *Reader
	Agent  Agent
	// Env is what the agent launched with, which decides where it keeps its
	// state.
	Env agentsession.Env
	// Since is when the agent's launch started; state from before it belongs
	// to an earlier one.
	Since time.Time
	// TelemetryFile is the file the launch had the CLI log to.
	TelemetryFile string
	// Report records the conversation and says whether the row took it in.
	Report func(id string) (consumed bool, err error)
}

// Follower reports the conversation a running agent is on, for a CLI that
// reports no switch itself.
type Follower func(Following) error

// Reading follows an agent by reading its conversation on every look.
func Reading(read func(Following) (id string, err error)) Follower {
	return func(look Following) error {
		id, err := read(look)
		if err == nil {
			_, err = look.Report(id)
		}
		return err
	}
}

// Held names the one conversation the agent holds a file open for, by what
// conversationOf reads from each open path.
func Held(agent Agent, conversationOf func(path string) string) (string, error) {
	running, err := agent.Running()
	if err != nil || !running {
		return "", err
	}
	paths, err := openFiles(agent.PID)
	if err != nil {
		return "", err
	}
	held := ""
	for _, path := range paths {
		id := conversationOf(path)
		if id == "" {
			continue
		}
		if held != "" && held != id {
			return "", nil
		}
		held = id
	}
	return held, nil
}

// FromAgent is the package's FromAgent for a spawned process, asked once per
// pair, since a CLI's log names the same few processes on every poll.
func (r *Reader) FromAgent(agent, process int) (bool, error) {
	key := [2]int{agent, process}
	if placed, seen := r.processes[key]; seen {
		return placed, nil
	}
	placed, err := FromAgent(agent, process, true)
	if err != nil {
		return false, err
	}
	if r.processes == nil {
		r.processes = map[[2]int]bool{}
	}
	r.processes[key] = placed
	return placed, nil
}
