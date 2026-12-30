package connections

import (
	"strconv"
	"strings"
	"testing"

	remote "github.com/YoanWai/agent-manager/internal/remote/value"
	"github.com/charmbracelet/x/ansi"
)

func TestSessionDetailBadgesWaitingMessages(t *testing.T) {
	var c Connections
	look := Look{StatusGlyph: func(string) string { return "*" }, Inbox: func(n int) string { return "inbox" + strconv.Itoa(n) }}
	head := func(queued int) string {
		lines, _ := c.Content(Row{Kind: SessionRow, Host: "box", Name: "api", Status: "working", Queued: queued}, 60, 4, look)
		return strings.TrimSpace(ansi.Strip(lines[0].Text))
	}
	if got := head(3); !strings.HasPrefix(got, "inbox3 api") {
		t.Fatalf("three waiting: head %q", got)
	}
	if got := head(0); !strings.HasPrefix(got, "api") {
		t.Fatalf("none waiting: head %q", got)
	}
}

func TestConnectionDetailPadsItsFactLabels(t *testing.T) {
	var c Connections
	c.SetList([]remote.Connection{{Name: "box", Destination: "me@box", Binary: "/opt/am"}})
	lines, _ := c.Content(Row{Kind: ConnectionRow, Host: "box"}, 60, 4, Look{})
	var text []string
	for _, line := range lines {
		text = append(text, ansi.Strip(line.Text))
	}
	joined := strings.Join(text, "\n")
	for _, want := range []string{"ssh to me@box", "binary /opt/am"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("detail missing %q:\n%s", want, joined)
		}
	}
}
