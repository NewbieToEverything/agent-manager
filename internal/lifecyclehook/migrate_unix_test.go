//go:build !windows

package lifecyclehook

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestMigratedCommandRunsOnANotificationWithStdinAndTheBannerVariables(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	dir := t.TempDir()
	st := openStore(t)
	out := filepath.Join(dir, "out")
	command := "cat > " + quote(out) + "; printf '%s\\n' \"$AM_TITLE\" \"$AM_BODY\" >> " + quote(out)
	testenv.Must(t, st.SetSetting(store.NotifyCommandKey, command))
	testenv.Must(t, MigrateNotifyCommand(dir, st))
	d, _ := openDispatcher(t, dir)
	d.Emit(Event{
		Name:         EventNotification,
		Session:      store.Session{ID: "s1", Name: "deploy", Tool: "claude", Status: status.Waiting, Cwd: dir},
		Notification: &NotificationInfo{Kind: "waiting", Title: "Hello", Body: "Need you"},
	})
	waitUntil(t, func() bool { return strings.Contains(readFile(t, out), "Need you\n") })
	got := readFile(t, out)
	if !strings.Contains(got, `"event":"notification"`) || !strings.Contains(got, "Hello") || !strings.Contains(got, "Need you") {
		t.Fatalf("migrated command saw %q", got)
	}
	if strings.Count(strings.Split(got, "\n")[0], "\n") != 0 {
		t.Fatalf("stdin was not one line: %q", got)
	}
}
