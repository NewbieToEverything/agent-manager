//go:build !linux

package tmux

import "os/exec"

// endWithManager is where a platform that can tie a child's life to its
// parent's does so; elsewhere a client left waiting by a killed manager
// stays until the tmux server exits.
func endWithManager(*exec.Cmd) {}
