package omp

import (
	"github.com/YoanWai/agent-manager/clis/pi"
	"github.com/YoanWai/agent-manager/internal/sessionreport"
)

func addExtension(target sessionreport.Target, command string, _ map[string]string) (string, error) {
	source := pi.Extension(target, nil, "session_start", "session_switch", "session_branch")
	return pi.AddExtension(target.HooksDir, "agent-manager-omp.ts", source, command)
}
