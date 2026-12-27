package sessioncmd

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"github.com/YoanWai/agent-manager/clis"
	"github.com/YoanWai/agent-manager/internal/agentsession"
	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/hooks"
	"github.com/YoanWai/agent-manager/internal/store"
)

const followTelemetryUsage = "usage: agent-manager follow-telemetry --tool <cli> --file <telemetry file>"

const telemetryPoll = 2 * time.Second

// FollowTelemetry runs beside an agent its launch had log telemetry. It has
// the CLI read the telemetry file, record the conversation it names and empty
// it, so the file stays small and the row follows switches with no manager
// running. It ends after a last read once the agent has quit. A hangup or
// interrupt meant for the pane's agent leaves it running, since an agent can
// outlive its pane.
func FollowTelemetry(configDir string, args []string) error {
	set := flag.NewFlagSet("follow-telemetry", flag.ContinueOnError)
	set.SetOutput(io.Discard)
	tool := set.String("tool", "", "the CLI the agent runs")
	file := set.String("file", "", "the telemetry file the agent writes")
	if err := set.Parse(args); err != nil || set.NArg() > 0 || *tool == "" || *file == "" {
		return errors.New(followTelemetryUsage)
	}
	cfg, err := clis.Default()
	if err != nil {
		return err
	}
	follow := cfg.CLIs[*tool].Follow
	if follow == nil {
		return fmt.Errorf("%s logs no telemetry to follow", *tool)
	}
	row, launchEnv := os.Getenv(hooks.EnvSessionID), os.Getenv(hooks.EnvLaunch)
	if row == "" || launchEnv == "" {
		return nil
	}
	launch, err := strconv.ParseInt(launchEnv, 10, 64)
	if err != nil {
		return fmt.Errorf("%s=%q is not a launch", hooks.EnvLaunch, launchEnv)
	}
	agent, err := strconv.Atoi(os.Getenv(hooks.EnvAgentPID))
	if err != nil {
		return fmt.Errorf("%s is not a pid", hooks.EnvAgentPID)
	}
	alive, gone, err := agentLiveness(agent)
	if gone {
		return nil
	}
	if err != nil {
		return err
	}
	signal.Ignore(syscall.SIGHUP, syscall.SIGINT)
	st, err := store.Open(filepath.Join(configDir, "state.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	return followTelemetry(follow, conversation.Following{
		Reader: &conversation.Reader{}, Agent: conversation.Agent{PID: agent, Launch: launch}, TelemetryFile: *file,
		Report: recordTelemetry(st, row, *tool, launch),
	}, telemetryPoll, alive)
}

func recordTelemetry(st *store.Store, row, tool string, launch int64) func(id string) (bool, error) {
	return func(id string) (bool, error) {
		if !agentsession.ValidSessionID(id) {
			return true, nil
		}
		err := reportConversation(st, row, tool, id, launch, reportWait)
		return err == nil, err
	}
}

func followTelemetry(follow conversation.Follower, look conversation.Following, every time.Duration, alive func(int) bool) error {
	for {
		running := alive(look.Agent.PID)
		if err := follow(look); err != nil {
			return err
		}
		if !running {
			return nil
		}
		time.Sleep(every)
	}
}
