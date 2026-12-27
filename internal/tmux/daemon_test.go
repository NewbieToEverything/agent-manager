package tmux

import (
	"strings"
	"testing"
)

var claudeDaemon = [][]string{{"claude", "daemon", "run"}}

func TestClaudeDaemonMatchesOnlyTheExecutable(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{[]string{"/Users/me/.local/bin/claude", "daemon", "run", "--origin", "transient"}, true},
		{[]string{"/home/Ada Lovelace/bin/claude", "daemon", "run"}, true},
		{[]string{"claude", "daemon", "run"}, true},
		{[]string{"claude", "daemon", "status"}, false},
		{[]string{"claude", "--resume", "abc"}, false},
		{[]string{"claude bg-spare", "--bg-spare", "/tmp/spare.sock"}, false},
		{strings.Fields("codex fix what /usr/bin/claude daemon run does"), false},
		{[]string{"claude"}, false},
		{nil, false},
	} {
		if got := isDaemon(tc.args, claudeDaemon); got != tc.want {
			t.Errorf("isDaemon(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}
