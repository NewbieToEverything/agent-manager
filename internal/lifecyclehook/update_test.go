package lifecyclehook

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestAnnounceUpgradeRecordsTheFirstStartAndReportsLaterUpgrades(t *testing.T) {
	st := openStore(t)
	rec := &Recorder{}
	steps := []struct {
		version string
		want    []UpdateInfo
	}{
		{"v0.52.0", nil},
		{"v0.52.0", nil},
		{"v0.53.0", []UpdateInfo{{Current: "v0.53.0", Previous: "v0.52.0"}}},
		{"v0.53.0", nil},
		{"v0.52.0", nil},
		{"v0.53.0", []UpdateInfo{{Current: "v0.53.0", Previous: "v0.52.0"}}},
		{"dev", nil},
		{"v0.53.0", nil},
	}
	for _, step := range steps {
		rec.Reset()
		testenv.Must(t, AnnounceUpgrade(st, rec, step.version))
		var got []UpdateInfo
		for _, ev := range rec.Events() {
			if ev.Name != EventUpgraded || ev.Session.ID != "" {
				t.Fatalf("event = %+v", ev)
			}
			got = append(got, *ev.Update)
		}
		if !slices.Equal(got, step.want) {
			t.Fatalf("start on %s emitted %+v, want %+v", step.version, got, step.want)
		}
	}
}

func TestAnnounceUpgradeReportsOnceAcrossManagers(t *testing.T) {
	st := openStore(t)
	rec := &Recorder{}
	testenv.Must(t, AnnounceUpgrade(st, rec, "v0.52.0"))
	for range 3 {
		testenv.Must(t, AnnounceUpgrade(st, rec, "v0.53.0"))
	}
	if got := rec.Events(); len(got) != 1 {
		t.Fatalf("events = %+v", got)
	}
}

func TestAnnounceUpgradeCountsNightlyAndChannelMovesAsUpgrades(t *testing.T) {
	st := openStore(t)
	rec := &Recorder{}
	for _, version := range []string{"v0.52.0", "nightly-0a1b2c3d", "nightly-1a2b3c4d", "v0.53.0"} {
		testenv.Must(t, AnnounceUpgrade(st, rec, version))
	}
	var got []string
	for _, ev := range rec.Events() {
		got = append(got, ev.Update.Previous+">"+ev.Update.Current)
	}
	want := []string{"v0.52.0>nightly-0a1b2c3d", "nightly-0a1b2c3d>nightly-1a2b3c4d", "nightly-1a2b3c4d>v0.53.0"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestAnnounceUpdateAvailableReportsEachLatestOnce(t *testing.T) {
	st := openStore(t)
	rec := &Recorder{}
	calls := [][2]string{{"", ""}, {"v0.53.0", "https://github.com/x/y/releases/tag/v0.53.0"}, {"v0.53.0", "u"}, {"", ""}, {"v0.53.0", "u"}, {"v0.54.0", "u2"}}
	for _, call := range calls {
		testenv.Must(t, AnnounceUpdateAvailable(st, rec, "v0.52.0", call[0], call[1]))
	}
	got := rec.Events()
	if len(got) != 2 || got[0].Name != EventUpdateAvailable || got[1].Name != EventUpdateAvailable {
		t.Fatalf("events = %+v", got)
	}
	if *got[0].Update != (UpdateInfo{Current: "v0.52.0", Latest: "v0.53.0", URL: calls[1][1]}) || got[1].Update.Latest != "v0.54.0" {
		t.Fatalf("updates = %+v %+v", got[0].Update, got[1].Update)
	}
}

func TestUpdateEventsCarryEmptySessionFieldsAndTheVersions(t *testing.T) {
	ev := Event{Name: EventUpdateAvailable, Update: &UpdateInfo{Current: "v0.52.0", Latest: "v0.53.0", URL: "https://github.com/x/y/releases/tag/v0.53.0"}}
	var payload envelope
	testenv.Must(t, json.Unmarshal(Line(ev, "v0.52.0"), &payload))
	if payload.V != EnvelopeVersion || payload.Event != EventUpdateAvailable || payload.Session != (sessionJSON{}) {
		t.Fatalf("payload = %+v", payload)
	}
	if *payload.Update != (updateJSON{Current: "v0.52.0", Latest: "v0.53.0", URL: ev.Update.URL}) {
		t.Fatalf("update = %+v", payload.Update)
	}
	env := Env(ev)
	for _, want := range []string{"AM_EVENT=update_available", "AM_SESSION_ID=", "AM_VERSION_CURRENT=v0.52.0", "AM_VERSION_LATEST=v0.53.0", "AM_RELEASE_URL=" + ev.Update.URL} {
		if !slices.Contains(env, want) {
			t.Fatalf("env %q misses %q", env, want)
		}
	}
	if joined := strings.Join(env, "\n"); strings.Contains(joined, "AM_VERSION_PREVIOUS") {
		t.Fatalf("env = %q", env)
	}
	up := Env(Event{Name: EventUpgraded, Update: &UpdateInfo{Current: "v0.53.0", Previous: "v0.52.0"}})
	if !slices.Contains(up, "AM_VERSION_PREVIOUS=v0.52.0") || !slices.Contains(up, "AM_VERSION_CURRENT=v0.53.0") || strings.Contains(strings.Join(up, "\n"), "AM_VERSION_LATEST") {
		t.Fatalf("env = %q", up)
	}
	if raw := string(Line(sessionEvent("s1", "working"), "dev")); strings.Contains(raw, `"update"`) {
		t.Fatalf("session event line = %s", raw)
	}
}

func TestUpgradedHookGetsTheVersionsOnStdinAndInTheEnvironment(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	hook := script(t, `printf '%s|%s|%s|%s|%s\n' "$AM_EVENT" "$AM_SESSION_ID" "$AM_VERSION_PREVIOUS" "$AM_VERSION_CURRENT" "$AM_VERSION_LATEST" > `+quote(out)+`.tmp
cat >> `+quote(out)+`.tmp && mv `+quote(out)+`.tmp `+quote(out)+"\n")
	writeHooks(t, dir, EventUpgraded, []string{hook}, "")
	d, st := openDispatcher(t, dir)
	for _, version := range []string{"v0.52.0", "v0.53.0"} {
		testenv.Must(t, AnnounceUpgrade(st, d, version))
	}
	waitUntil(t, func() bool { return readFile(t, out) != "" })
	closeDispatcher(d, 3*time.Second)
	got := readFile(t, out)
	if !strings.HasPrefix(got, "upgraded||v0.52.0|v0.53.0|\n") || !strings.Contains(got, `"update":{"current":"v0.53.0","previous":"v0.52.0"}`) {
		t.Fatalf("hook saw %q", got)
	}
}

func TestAnnounceUpdateAvailableKeepsStableAndNightlyMarkersApart(t *testing.T) {
	st := openStore(t)
	rec := &Recorder{}
	for _, latest := range []string{"v0.53.0", "nightly-0a1b2c3d", "v0.53.0", "nightly-0a1b2c3d", "nightly-1a2b3c4d", "v0.54.0"} {
		testenv.Must(t, AnnounceUpdateAvailable(st, rec, "v0.52.0", latest, ""))
	}
	var got []string
	for _, ev := range rec.Events() {
		got = append(got, ev.Update.Latest)
	}
	want := []string{"v0.53.0", "nightly-0a1b2c3d", "nightly-1a2b3c4d", "v0.54.0"}
	if !slices.Equal(got, want) {
		t.Fatalf("announced %v, want %v", got, want)
	}
}

func TestLogAnnounceErrorWritesToHooksLog(t *testing.T) {
	dir := t.TempDir()
	LogAnnounceError(dir, EventUpgraded, nil)
	if _, err := os.Stat(filepath.Join(dir, LogFile)); err == nil {
		t.Fatal("no error wrote a log")
	}
	LogAnnounceError(dir, EventUpgraded, errors.New("database is locked"))
	if got := readFile(t, filepath.Join(dir, LogFile)); !strings.HasSuffix(got, " upgraded: database is locked\n") {
		t.Fatalf("log = %q", got)
	}
}

func TestHookDoesNotInheritUpdateVariables(t *testing.T) {
	for _, key := range []string{"AM_VERSION_CURRENT", "AM_VERSION_LATEST", "AM_VERSION_PREVIOUS", "AM_RELEASE_URL"} {
		t.Setenv(key, "stale")
	}
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	hook := script(t, "{ env | grep '^AM_VERSION_\\|^AM_RELEASE_URL='; echo ran; } | sort > "+quote(out)+"\n")
	writeHooks(t, dir, EventSessionState, []string{hook}, "")
	d, _ := openDispatcher(t, dir)
	d.Emit(sessionEvent("s1", "working"))
	waitUntil(t, func() bool { return readFile(t, out) != "" })
	closeDispatcher(d, 3*time.Second)
	if got := readFile(t, out); got != "ran\n" {
		t.Fatalf("hook inherited %q", got)
	}
}

func TestAnnounceUpdateAvailableGivesTheClaimBackWhenTheDispatcherIsShutDown(t *testing.T) {
	st := openStore(t)
	stopped, _ := openDispatcher(t, t.TempDir())
	closeDispatcher(stopped, 3*time.Second)
	testenv.Must(t, AnnounceUpdateAvailable(st, stopped, "v0.52.0", "v0.53.0", "u"))
	if marker, err := st.Setting(updateNotifiedKey); err != nil || marker != "" {
		t.Fatalf("marker after a refused event = %q, %v", marker, err)
	}
	rec := &Recorder{}
	for range 2 {
		testenv.Must(t, AnnounceUpdateAvailable(st, rec, "v0.52.0", "v0.53.0", "u"))
	}
	if got := rec.Events(); len(got) != 1 || got[0].Update.Latest != "v0.53.0" {
		t.Fatalf("later check announced %+v", got)
	}
}

func TestAnnounceUpdateAvailableGivesBackOnlyItsOwnClaim(t *testing.T) {
	st := openStore(t)
	stopped, _ := openDispatcher(t, t.TempDir())
	closeDispatcher(stopped, 3*time.Second)
	testenv.Must(t, st.SetSetting(updateNotifiedKey, "v0.52.0"))
	testenv.Must(t, AnnounceUpdateAvailable(st, stopped, "v0.51.0", "v0.53.0", "u"))
	if marker, err := st.Setting(updateNotifiedKey); err != nil || marker != "v0.52.0" {
		t.Fatalf("rollback left marker %q, %v", marker, err)
	}
}
