package release

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/feed"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/ui/notices"
	"github.com/YoanWai/agent-manager/internal/update"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

func TestDelegatedResult(t *testing.T) {
	manager := update.Manager{Name: "Homebrew", Command: []string{"brew", "upgrade", "--cask", "yoanwai/tap/agent-manager"}}
	execPath := "/x/agent-manager-delegated-test"

	origUpgraded := Upgraded
	t.Cleanup(func() { Upgraded = origUpgraded })
	Upgraded = func(update.Manager, string, string, string) (string, bool, error) { return execPath, true, nil }

	msg := delegatedResult(manager, execPath, "0.47.1", "v0.48.0", nil)
	if msg.Err != nil {
		t.Fatalf("success reported %v", msg.Err)
	}
	if msg.Path != execPath {
		t.Fatalf("restart path = %q, want %q", msg.Path, execPath)
	}

	failed := delegatedResult(manager, execPath, "0.47.1", "v0.48.0", errors.New("exit status 1"))
	if failed.Err == nil || !strings.Contains(failed.Err.Error(), "brew upgrade --cask yoanwai/tap/agent-manager") {
		t.Fatalf("failure should name the command, got %v", failed.Err)
	}
	if failed.Path != "" {
		t.Fatal("a failed upgrade must not restart")
	}

	Upgraded = func(update.Manager, string, string, string) (string, bool, error) { return execPath, false, nil }
	unchanged := delegatedResult(manager, execPath, "0.47.1", "v0.48.0", nil)
	if unchanged.Path != "" {
		t.Fatal("an upgrade that changed nothing must not restart")
	}
	if unchanged.Err == nil || !strings.Contains(unchanged.Err.Error(), "Homebrew finished, still on 0.47.1") {
		t.Fatalf("an upgrade that changed nothing should say so, got %v", unchanged.Err)
	}
}

func TestUseCachedKeepsNotesWithoutDetectingAvailability(t *testing.T) {
	configDir := t.TempDir()
	catalog := `{"checked_at":"2026-11-07T00:00:00Z","parser":2,"releases":[{"version":"v0.48.0","url":"https://github.com/x/releases/tag/v0.48.0"}]}`
	testenv.Must(t, os.WriteFile(filepath.Join(configDir, "release-catalog.json"), []byte(catalog), 0o644))
	origDetect := DetectManager
	t.Cleanup(func() { DetectManager = origDetect })
	DetectManager = func(string) update.Manager {
		t.Fatal("install detection must wait for the asynchronous check")
		return update.Manager{}
	}
	s := State{Version: "0.47.1"}
	s.UseCached(configDir)
	if s.Latest != "" || s.URL != "" || len(s.Releases) != 1 {
		t.Fatalf("cached notes must not advertise availability, got %+v", s)
	}
}

func TestSourcesMapsFeedKindsActionBannerAndExpiry(t *testing.T) {
	expires := time.Date(2026, time.November, 20, 0, 0, 0, 0, time.UTC)
	state := State{Feed: []feed.Message{
		{ID: "a", Kind: feed.KindHeadsUp, Banner: "Soon", Action: "Read it", Pinned: true, ExpiresAt: expires},
		{ID: "b", Kind: feed.KindTip},
		{ID: "c", Kind: feed.KindNews},
		{ID: "d", Kind: "mystery"},
	}}
	got := state.Sources().Feed
	wantKinds := []notices.Kind{notices.KindHeadsUp, notices.KindTip, notices.KindNews, notices.KindNews}
	for i, want := range wantKinds {
		if got[i].Kind != want {
			t.Fatalf("feed[%d].Kind = %v, want %v", i, got[i].Kind, want)
		}
	}
	if got[0].Banner != "Soon" || got[0].Action != "Read it" || !got[0].Pinned || !got[0].Expires.Equal(expires) {
		t.Fatalf("feed[0] = %+v", got[0])
	}
}

func TestApplyDefersInstallDetection(t *testing.T) {
	orig := DetectManager
	t.Cleanup(func() { DetectManager = orig })
	called := false
	DetectManager = func(string) update.Manager {
		called = true
		return update.Manager{Name: "Nix", Advice: "use Nix"}
	}
	s := State{Version: "0.47.1"}
	cmd := s.Apply()
	if called {
		t.Fatal("install detection ran on the event loop")
	}
	msg := cmd().(AppliedMsg)
	if !called || msg.Err == nil || msg.Err.Error() != "use Nix" {
		t.Fatalf("deferred detection got called %v, message %+v", called, msg)
	}
}

func TestDelegatedResultChecksTheOfferedVersion(t *testing.T) {
	orig := Upgraded
	t.Cleanup(func() { Upgraded = orig })
	Upgraded = func(_ update.Manager, _, current, expected string) (string, bool, error) {
		if current != "0.47.0" || expected != "v0.48.0" {
			t.Fatalf("checking current %q, expected %q", current, expected)
		}
		return "", false, errors.New("installed version 0.47.1 did not reach the offered version v0.48.0")
	}
	msg := delegatedResult(update.Manager{Name: "Homebrew"}, "/x", "0.47.0", "v0.48.0", nil)
	if msg.Path != "" || msg.Err == nil || !strings.Contains(msg.Err.Error(), "did not reach") {
		t.Fatalf("partial upgrade got %+v", msg)
	}
}

func TestDelegatedResultWithoutANoticeChecksAvailability(t *testing.T) {
	origUpgraded, origRefresh := Upgraded, RefreshForApply
	t.Cleanup(func() { Upgraded, RefreshForApply = origUpgraded, origRefresh })
	t.Setenv("AGENT_MANAGER_CONFIG_DIR", t.TempDir())
	Upgraded = func(update.Manager, string, string, string) (string, bool, error) { return "/x", false, nil }
	for _, tc := range []struct {
		name     string
		result   update.Result
		err      error
		upToDate bool
	}{
		{name: "current", upToDate: true},
		{name: "newer available", result: update.Result{Latest: "v0.48.0"}},
		{name: "cannot confirm", err: errors.New("offline")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			RefreshForApply = func(context.Context, string, string) (update.Result, error) { return tc.result, tc.err }
			msg := delegatedResult(update.Manager{}, "/x", "0.47.1", "", nil)
			if msg.UpToDate != tc.upToDate || (msg.Err == nil) != tc.upToDate || msg.Path != "" {
				t.Fatalf("got %+v", msg)
			}
		})
	}
}

func TestNightlySourcesSelectNightlyPresentation(t *testing.T) {
	s := State{Version: "nightly-12345678", Latest: "nightly-abcdef01"}
	if !s.Sources().Update.Nightly {
		t.Fatal("nightly build did not select nightly notice presentation")
	}
}

func TestNightlyApplyUsesTheInPlaceUpdate(t *testing.T) {
	origDetect, origRefresh, origApply := DetectManager, RefreshForApply, ApplyUpdate
	t.Cleanup(func() { DetectManager, RefreshForApply, ApplyUpdate = origDetect, origRefresh, origApply })
	t.Setenv("AGENT_MANAGER_CONFIG_DIR", t.TempDir())
	DetectManager = func(string) update.Manager { return update.Manager{} }
	RefreshForApply = func(_ context.Context, _, version string) (update.Result, error) {
		if version != "nightly-12345678" {
			t.Fatalf("refresh current version = %q", version)
		}
		return update.Result{Latest: "nightly-abcdef01"}, nil
	}
	applied := false
	ApplyUpdate = func(_ context.Context, version, path string) error {
		if version != "nightly-abcdef01" || path == "" {
			t.Fatalf("apply version/path = %q/%q", version, path)
		}
		applied = true
		return nil
	}
	s := State{Version: "nightly-12345678", Latest: "nightly-abcdef01"}
	msg := s.Apply()().(AppliedMsg)
	if !applied || msg.Err != nil || msg.Path == "" {
		t.Fatalf("nightly apply = %+v, applied %v", msg, applied)
	}
}

func TestGreetChannelChangesAndDowngrades(t *testing.T) {
	published := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	catalog := []update.Release{
		{Version: "v0.50.0", Changes: []update.Change{{Kind: update.KindFix, Text: "Installed stable change"}}, TotalChanges: 1},
		{Version: "v0.49.0"},
		{Version: "nightly-11111111", ID: 1, PublishedAt: published},
		{Version: "nightly-22222222", ID: 2, PublishedAt: published},
	}
	for _, test := range []struct {
		name, seen, current string
		greet               bool
	}{
		{name: "stable to nightly", seen: "v0.50.0", current: "nightly-22222222", greet: true},
		{name: "nightly to stable", seen: "nightly-22222222", current: "v0.50.0", greet: true},
		{name: "stable downgrade", seen: "v0.50.0", current: "v0.49.0"},
		{name: "nightly downgrade at equal timestamp", seen: "nightly-22222222", current: "nightly-11111111"},
		{name: "nightly upgrade at equal timestamp", seen: "nightly-11111111", current: "nightly-22222222", greet: true},
		{name: "nightly unknown boundary", seen: "nightly-00000000", current: "nightly-22222222", greet: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			settings, err := store.Open(filepath.Join(t.TempDir(), "state.db"))
			testenv.Must(t, err)
			defer settings.Close()
			for _, write := range [][2]string{{LastSeenSetting, test.seen}, {WhatsNewSetting, test.seen}, {WhatsNewFromSetting, "v0.48.0"}} {
				testenv.Must(t, settings.SetSetting(write[0], write[1]))
			}
			state := New(settings, test.current)
			state.Releases = catalog
			greeting, err := state.Greet(settings)
			wantID, wantFrom, wantVersion := "", "", ""
			if test.greet {
				wantID, wantFrom, wantVersion = "whatsnew-"+test.current, test.seen, test.current
			}
			if err != nil || greeting != wantID {
				t.Fatalf("greeting = %q, %v, want %q", greeting, err, wantID)
			}
			for _, check := range [][2]string{{LastSeenSetting, test.current}, {WhatsNewSetting, wantVersion}, {WhatsNewFromSetting, wantFrom}} {
				if value, err := settings.Setting(check[0]); err != nil || value != check[1] {
					t.Fatalf("%s = %q, %v, want %q", check[0], value, err, check[1])
				}
			}
			if test.greet {
				panel := notices.NewPanel(nil, nil)
				source := state.Sources()
				source.Store = true
				active := panel.Active(source)
				if len(active) != 1 || active[0].ID != wantID || len(active[0].Releases) == 0 {
					t.Fatalf("installed notice = %+v", active)
				}
				if test.name == "nightly to stable" && (len(active[0].Releases) != 1 || !active[0].RangeComplete) {
					t.Fatalf("a move to stable shows %d releases, complete=%v, want only the installed one", len(active[0].Releases), active[0].RangeComplete)
				}
				last := active[0].Releases[len(active[0].Releases)-1]
				if last.Version != test.current {
					t.Fatalf("installed notice ends at %q, want %q", last.Version, test.current)
				}
			}
			if state.WhatsNewFrom != wantFrom || state.WhatsNewVersion != wantVersion {
				t.Fatalf("in-memory greeting = %q -> %q, want %q -> %q", state.WhatsNewFrom, state.WhatsNewVersion, wantFrom, wantVersion)
			}
			reopened := New(settings, test.current)
			if greeting, err := reopened.Greet(settings); err != nil || greeting != "" {
				t.Fatalf("restart repeated greeting %q, %v", greeting, err)
			}
		})
	}
}

type applyingRoot struct{}

func (applyingRoot) ApplyNotices(apply func())        { apply() }
func (applyingRoot) KeepNoticeSelection(apply func()) { apply() }
func (applyingRoot) ReportErr(string)                 {}
func (applyingRoot) ReportDone(string)                {}
func (applyingRoot) Quit() tea.Cmd                    { return nil }

func TestUnlistedNightlyWaitsForACompletedCheck(t *testing.T) {
	configDir := t.TempDir()
	catalog := `{"checked_at":"2026-11-07T00:00:00Z","parser":5,"releases":[{"version":"nightly-1234abcd","published_at":"2026-11-06T00:00:00Z"}]}`
	testenv.Must(t, os.WriteFile(filepath.Join(configDir, "release-catalog.json"), []byte(catalog), 0o644))
	state := State{Version: "nightly-ffffffff"}
	state.UseCached(configDir)
	if len(state.Releases) != 1 || state.Sources().Update.Unlisted {
		t.Fatalf("a catalog on disk from before this install marked it unlisted: %+v", state)
	}
	without := []update.Release{{Version: "nightly-1234abcd", PublishedAt: time.Now()}}
	state.Route(applyingRoot{}, UpdateMsg{Releases: without, Failed: true, Stale: true, Err: errors.New("offline")})
	if state.Sources().Update.Unlisted {
		t.Fatal("a check that failed marked the running nightly unlisted from the catalog on disk")
	}
	state.Route(applyingRoot{}, UpdateMsg{Releases: without})
	if !state.Sources().Update.Unlisted {
		t.Fatal("a completed check without the running nightly did not mark it unlisted")
	}
	state.Route(applyingRoot{}, UpdateMsg{Releases: without, Failed: true, Stale: true, Err: errors.New("offline")})
	if !state.Sources().Update.Unlisted {
		t.Fatal("a failed check cleared what the completed one established")
	}
	with := append(without, update.Release{Version: "nightly-ffffffff", PublishedAt: time.Now()})
	state.Route(applyingRoot{}, UpdateMsg{Releases: with})
	if state.Sources().Update.Unlisted {
		t.Fatal("a completed check that lists the running nightly kept it unlisted")
	}
}
