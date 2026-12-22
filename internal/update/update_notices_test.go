package update_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/ui/notices"
	releaseui "github.com/YoanWai/agent-manager/internal/ui/notices/release"
	"github.com/YoanWai/agent-manager/internal/update"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"

	"github.com/YoanWai/agent-manager/internal/testenv"
)

type noticeRoot struct{ testing *testing.T }

func (r noticeRoot) ApplyNotices(apply func())        { apply() }
func (r noticeRoot) KeepNoticeSelection(apply func()) { apply() }
func (r noticeRoot) ReportErr(message string)         { r.testing.Error(message) }
func (r noticeRoot) ReportDone(string)                {}
func (r noticeRoot) Quit() tea.Cmd                    { return nil }

func TestNightlyNoticePath(t *testing.T) {
	raw, err := os.ReadFile("testdata/nightly-releases.json")
	testenv.Must(t, err)
	var fixtures []json.RawMessage
	testenv.Must(t, json.Unmarshal(raw, &fixtures))
	originalURL, originalDetect := *update.TestReleasesURL, releaseui.DetectManager
	t.Cleanup(func() { *update.TestReleasesURL, releaseui.DetectManager = originalURL, originalDetect })
	releaseui.DetectManager = func(string) update.Manager { return update.Manager{} }
	for _, test := range []struct {
		name, current string
		complete      bool
		first         bool
		capped        bool
		rows          int
		want, absent  []string
	}{
		{name: "normal", current: "nightly-ffffffff", complete: true, rows: 3, want: []string{"Show the nightly history", "Keep changes readable", "Explain nightly updates", "@alice", "@bob", "@carol", "Workspace", "UI", "Update"}, absent: []string{"Keep older shells usable", "commits are listed"}},
		{name: "capped changes", current: "nightly-ffffffff", complete: true, capped: true, rows: 3, want: []string{"Keep changes readable", "Only the latest 2 commits are listed."}},
		{name: "aged out running tag", current: "nightly-00000000", rows: 4, want: []string{"Keep older shells usable", "Show the nightly history", "Keep changes readable", "@older", "covers part of this range"}},
		{name: "first nightly since stable", current: "nightly-00000000", first: true, rows: 2, want: []string{"Keep changes readable", "Explain nightly updates", "@bob", "@carol"}, absent: []string{"Show the nightly history", "Keep stable notices"}},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := raw
			if test.first {
				body, err = json.Marshal(fixtures[3:])
				testenv.Must(t, err)
			}
			if test.capped {
				var releases []map[string]any
				testenv.Must(t, json.Unmarshal(body, &releases))
				for _, release := range releases {
					if release["tag_name"] == "nightly-1234abcd" {
						release["body"] = strings.Replace(release["body"].(string), "\n\n## Verify", "\n\nShowing the latest 100 first-parent commits.\n\n## Verify", 1)
					}
				}
				body, err = json.Marshal(releases)
				testenv.Must(t, err)
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, request *http.Request) {
				if request.Method != http.MethodGet {
					t.Errorf("unexpected method %s", request.Method)
				}
				w.Header().Set("Content-Type", "application/json")
				w.Write(body)
			}))
			defer server.Close()
			*update.TestReleasesURL = server.URL
			dir := t.TempDir()
			t.Setenv("AGENT_MANAGER_CONFIG_DIR", dir)
			settings, err := store.Open(filepath.Join(dir, "state.db"))
			testenv.Must(t, err)
			defer settings.Close()
			testenv.Must(t, settings.SetSetting(releaseui.LastSeenSetting, test.current))
			state := releaseui.New(settings, test.current)
			state.Route(noticeRoot{t}, state.Check()())
			state.Route(noticeRoot{t}, state.CheckStartupFeed()())
			if state.FeedPending || len(state.Feed) != 0 {
				t.Fatal("nightly feed did not finish empty")
			}
			panel := notices.NewPanel(nil, nil)
			source := state.Sources()
			source.Store = true
			active := panel.Active(source)
			if test.complete {
				if len(active) != 1 || !active[0].IsUpdate() || active[0].Version != "nightly-1234abcd" {
					t.Fatalf("available notices = %+v", active)
				}
				checkNightlyNotice(t, &panel, active, test.complete, test.rows, test.want, test.absent)
			} else if len(active) != 1 || active[0].IsUpdate() || active[0].ID != "nightly-unlisted-"+test.current ||
				!strings.Contains(strings.Join(active[0].Body, " "), "latest published nightly, which can be older") {
				t.Fatalf("an unlisted running nightly offered %+v, want only the recovery heads-up", active)
			}

			if test.first {
				testenv.Must(t, settings.SetSetting(releaseui.LastSeenSetting, "v0.50.0"))
			}
			installed := releaseui.New(settings, "nightly-1234abcd")
			installed.UseCached(dir)
			greeting, err := installed.Greet(settings)
			if err != nil || greeting != "whatsnew-nightly-1234abcd" {
				t.Fatalf("installed greeting %q, %v", greeting, err)
			}
			source = installed.Sources()
			source.Store = true
			active = panel.Active(source)
			if len(active) != 1 || active[0].IsUpdate() || !strings.HasSuffix(active[0].URL, "/nightly-1234abcd") {
				t.Fatalf("installed notices = %+v", active)
			}
			checkNightlyNotice(t, &panel, active, test.complete, test.rows, test.want, test.absent)
			if greeting, err = installed.Greet(settings); greeting != "" || err != nil {
				t.Fatalf("repeated greeting %q, %v", greeting, err)
			}
			reopened := releaseui.New(settings, "nightly-1234abcd")
			reopened.UseCached(dir)
			reopened.IndexRanges()
			source = reopened.Sources()
			source.Store = true
			if active = panel.Active(source); len(active) != 1 || len(active[0].Releases) == 0 {
				t.Fatal("installed notice lost on restart")
			}
		})
	}
}

func checkNightlyNotice(t *testing.T, panel *notices.Panel, active []notices.Notice, complete bool, count int, want, absent []string) {
	t.Helper()
	notice := active[0]
	if notice.RangeComplete != complete {
		t.Fatalf("complete = %v, want %v", notice.RangeComplete, complete)
	}
	total := 0
	for _, release := range notice.Releases {
		total += release.TotalChanges
		if release.Headline != "Nightly "+strings.TrimPrefix(release.Version, "nightly-") || len(release.Highlights) != 0 || len(release.Thanks) != 0 || release.Summary != "" {
			t.Fatalf("unexpected editorial notes %+v", release)
		}
	}
	if total != count {
		t.Fatalf("changes = %d, want %d", total, count)
	}
	frame := notices.Frame{Width: 120, Height: 60, Theme: notices.PanelTheme()}
	panel.Open(active, notice.ID)
	overview := ansi.Strip(strings.Join(panel.View(active, frame), "\n"))
	for _, text := range []string{"Nightly 1234abcd", "explains how to return to stable", "Overview", "Changes"} {
		if !strings.Contains(overview, text) {
			t.Fatalf("overview lacks %q:\n%s", text, overview)
		}
	}
	panel.Key(tea.KeyMsg{Type: tea.KeyTab}, active, frame)
	changes := ansi.Strip(strings.Join(panel.View(active, frame), "\n"))
	for _, text := range want {
		if !strings.Contains(changes, text) {
			t.Fatalf("changes lack %q:\n%s", text, changes)
		}
	}
	for _, text := range append(absent, "Thanks", "Unused editorial", "unused editorial", "Verify archive") {
		if strings.Contains(changes, text) {
			t.Fatalf("changes contain %q:\n%s", text, changes)
		}
	}
	panel.Key(tea.KeyMsg{Type: tea.KeyTab}, active, frame)
	if got := ansi.Strip(strings.Join(panel.View(active, frame), "\n")); got != overview {
		t.Fatalf("nightly tabs did not cycle to Overview:\n%s", got)
	}
}

func TestUnlistedNightlyWaitsForTheListToAnswer(t *testing.T) {
	raw, err := os.ReadFile("testdata/nightly-releases.json")
	testenv.Must(t, err)
	originalURL, originalDetect := *update.TestReleasesURL, releaseui.DetectManager
	t.Cleanup(func() { *update.TestReleasesURL, releaseui.DetectManager = originalURL, originalDetect })
	releaseui.DetectManager = func(string) update.Manager { return update.Manager{} }
	var offline atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if offline.Load() {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(raw)
	}))
	defer server.Close()
	*update.TestReleasesURL = server.URL
	dir := t.TempDir()
	t.Setenv("AGENT_MANAGER_CONFIG_DIR", dir)
	settings, err := store.Open(filepath.Join(dir, "state.db"))
	testenv.Must(t, err)
	defer settings.Close()

	listed := releaseui.New(settings, "nightly-1234abcd")
	listed.Route(noticeRoot{t}, listed.Check()())
	if listed.Sources().Update.Unlisted {
		t.Fatal("a listed nightly was reported unlisted")
	}

	offline.Store(true)
	fresh := releaseui.New(settings, "nightly-00000000")
	fresh.UseCached(dir)
	if len(fresh.Releases) == 0 || fresh.Sources().Update.Unlisted {
		t.Fatalf("the catalog on disk marked a newer install unlisted: %+v", fresh.Releases)
	}
	fresh.Route(noticeRoot{t}, fresh.Check()())
	if len(fresh.Releases) == 0 || fresh.Sources().Update.Unlisted {
		t.Fatal("a failed check marked the install unlisted from the catalog on disk")
	}

	offline.Store(false)
	fresh.Route(noticeRoot{t}, fresh.Check()())
	if !fresh.Sources().Update.Unlisted {
		t.Fatal("a completed check without the running nightly did not mark it unlisted")
	}
}
