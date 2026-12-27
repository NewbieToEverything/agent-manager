package ui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/testenv"
	uiquick "github.com/YoanWai/agent-manager/internal/ui/quick"
	uisettings "github.com/YoanWai/agent-manager/internal/ui/settings"
	"github.com/YoanWai/agent-manager/internal/ui/spawn"
	uilaunch "github.com/YoanWai/agent-manager/internal/ui/spawn/launch"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
)

var (
	plainAnswer = catalog.Catalog{
		Models: []catalog.Model{{ID: "alpha", Default: true}, {ID: "shared", Efforts: []string{"low", "high"}}},
		Profiles: []catalog.Profile{{Name: "one", Models: []catalog.Model{
			{ID: "alpha", Default: true}, {ID: "shared", Efforts: []string{"low", "high"}},
		}}},
	}
	workAnswer = catalog.Catalog{
		Models:   []catalog.Model{{ID: "beta", Default: true}, {ID: "shared", Efforts: []string{"max", "low"}}},
		Profiles: []catalog.Profile{{Name: "solo", Models: []catalog.Model{{ID: "beta"}}}},
	}
)

// environments gives m a claude with an answer kept for no environment and
// one for work, and a group that launches under each.
func environments(t *testing.T, m *Model) *Model {
	t.Helper()
	m.layout.width, m.layout.height = 160, 50
	m.services.configDir = t.TempDir()
	tool := m.services.cfg.CLIs["claude"]
	tool.Models, tool.CatalogCommand = shippedCLI(t, "opencode").Models, "sh"
	tool.ModelArgs, tool.EffortArgs, tool.ProfileArgs = "--model {model}", "--effort {effort}", "--profile {profile}"
	m.services.cfg.CLIs["claude"] = tool
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: uisettings.DefaultToolSetting, Value: "claude"}})
	defineEnvs(t, m, "work")
	testenv.Must(t, catalog.Keep(m.services.configDir, "claude", tool, store.EnvProfile{}, plainAnswer))
	testenv.Must(t, catalog.Keep(m.services.configDir, "claude", tool, workProfile(t, m), workAnswer))
	for _, group := range []string{"home", "office"} {
		testenv.Must(t, m.services.store.CreateGroup(group, t.TempDir()))
	}
	testenv.Must(t, m.services.store.SetGroupEnvironment("office", "work"))
	m.applyCmd(t, m.refreshCmd())
	return m
}

func workProfile(t *testing.T, m *Model) store.EnvProfile {
	t.Helper()
	vars, err := m.services.store.LaunchEnv("work")
	testenv.Must(t, err)
	return store.EnvProfile{Name: "work", Vars: vars}
}

// settle runs cmd and what follows from it as far as a catalog is read.
func settle(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, next := range msg {
			settle(t, m, next)
		}
	case uilaunch.ProfileMsg, uilaunch.CatalogMsg:
		_, next := m.Update(msg)
		settle(t, m, next)
	}
}

func press(t *testing.T, m *Model, msg tea.Msg) {
	t.Helper()
	_, cmd := m.Update(msg)
	settle(t, m, cmd)
}

func wantFormModels(t *testing.T, m *Model, when string, want ...string) {
	t.Helper()
	if got := m.form().Choice().Suggestions(m.spawnHost(), "claude"); !slices.Equal(got, want) {
		t.Fatalf("%s the form lists %q, want %q", when, got, want)
	}
}

func wantQuickModels(t *testing.T, m *Model, when string, want ...string) {
	t.Helper()
	if got := m.quick().Choice().Suggestions(m.quickBarHost(), "claude"); !slices.Equal(got, want) {
		t.Fatalf("%s the bar lists %q, want %q", when, got, want)
	}
}

func formLaunch(t *testing.T, m *Model) spawn.Pick {
	t.Helper()
	choice := m.form().Choice()
	picked, err := choice.Launch(m.spawnHost(), "claude", choice.FilterValue())
	testenv.Must(t, err)
	return picked
}

func quickLaunch(t *testing.T, m *Model) spawn.Pick {
	t.Helper()
	picked, err := m.quick().Choice().Launch(m.quickBarHost(), "claude", "")
	testenv.Must(t, err)
	return picked
}

func wantPick(t *testing.T, when string, got, want spawn.Pick) {
	t.Helper()
	if got != want {
		t.Fatalf("%s the pick is %+v, want %+v", when, got, want)
	}
}

// listedAgain is a refresh that carries what another manager or a shell
// changed since the last one.
func listedAgain(m *Model) refreshMsg {
	listing := m.refreshCmd()().(refreshMsg)
	listing.listedAt = m.freshListingAt()
	return listing
}

func TestFormListsTheModelsOfItsEnvironment(t *testing.T) {
	m := environments(t, buildModel(t))
	remembered := spawn.Pick{Model: "alpha"}
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: "choice.claude", Value: `{"Model":"alpha"}`}})
	m.selectGroupRow(t, "office")
	press(t, m, key("n"))
	wantFormModels(t, m, "opened on office,", "", "beta", "shared")
	if picked := formLaunch(t, m); picked != (spawn.Pick{}) {
		t.Fatalf("a model work does not list launches as %+v", picked)
	}
	m.form().FocusField(m.spawnHost(), spawn.FieldEnv)
	press(t, m, key("right"))
	wantFormModels(t, m, "stepped to none,", "", "alpha", "shared")
	if picked := formLaunch(t, m); picked != remembered {
		t.Fatalf("back on none the pick is %+v, want %+v", picked, remembered)
	}
	x, y := bodyCell(t, m, "none ▸")
	_, cmd := leftClickCmd(m, x, y)
	settle(t, m, cmd)
	wantFormModels(t, m, "clicked to work,", "", "beta", "shared")

	m.form().FocusField(m.spawnHost(), spawn.FieldName)
	press(t, m, key("esc"))
	press(t, m, key("n"))
	m.form().FocusField(m.spawnHost(), spawn.FieldGroup)
	for m.form().GroupPath() != "home" {
		press(t, m, key("right"))
	}
	wantFormModels(t, m, "moved to home,", "", "alpha", "shared")
}

func TestAChoiceIsPlacedByNameUnderAnotherEnvironment(t *testing.T) {
	m := environments(t, buildModel(t))
	m.selectGroupRow(t, "home")
	press(t, m, key("n"))
	host := m.spawnHost()
	m.form().Choice().CycleProfile(host, "claude", 1)
	m.form().Choice().PickEntry(host, "claude", 2)
	m.form().Choice().CycleEffort(host, "claude", 1)
	picked := spawn.Pick{Model: "shared", Effort: "low", Profile: "one"}
	if got := formLaunch(t, m); got != picked {
		t.Fatalf("picked %+v, want %+v", got, picked)
	}
	m.form().FocusField(host, spawn.FieldEnv)
	press(t, m, key("right"))
	if got, want := formLaunch(t, m), (spawn.Pick{Model: "shared", Effort: "low"}); got != want {
		t.Fatalf("under work the pick is %+v, want %+v", got, want)
	}
	press(t, m, key("right"))
	if got := formLaunch(t, m); got != picked {
		t.Fatalf("back under none the pick is %+v, want %+v", got, picked)
	}
}

func TestALateAnswerStaysWithItsEnvironment(t *testing.T) {
	m := environments(t, buildModel(t))
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: "choice.claude", Value: `{"Model":"alpha"}`}})
	m.selectGroupRow(t, "home")
	press(t, m, key("n"))
	m.form().FocusField(m.spawnHost(), spawn.FieldEnv)
	m.Update(key("right"))
	wantFormModels(t, m, "waiting for work,")
	if body := formBody(m); !strings.Contains(body, "reading models from claude") {
		t.Fatalf("form waiting for work:\n%s", body)
	}
	look := uilaunch.CatalogKey{Tool: "claude", Env: "work"}
	read := m.ledger.spawner.EnsureCatalog(m.services.cfg, m.services.configDir, m.services.store, look, m.services.now())
	_, ask := m.Update(read())
	press(t, m, key("right"))
	late := config.OutdatedToolError{Binary: "claude", Installed: "1", Minimum: "2"}
	m.Update(uilaunch.CatalogMsg{Tool: "claude", Env: workProfile(t, m), Err: late})
	if hintOpen(m) {
		t.Fatal("an answer for another environment opened the update dialog")
	}
	settle(t, m, ask)
	wantFormModels(t, m, "after work answered,", "", "alpha", "shared")
	if got := formLaunch(t, m); got.Model != "alpha" {
		t.Fatalf("the late answer moved the pick to %+v", got)
	}
	press(t, m, key("right"))
	wantFormModels(t, m, "back on work,", "", "beta", "shared")
}

func TestQuickBarListsTheModelsOfItsEnvironment(t *testing.T) {
	m := environments(t, buildModel(t))
	m.selectGroupRow(t, "home")
	settle(t, m, m.openQuickMode())
	wantQuickModels(t, m, "on home", "", "alpha", "shared")
	press(t, m, key("down"))
	if group := m.quickTargetGroup(); group != "office" {
		t.Fatalf("down moved the target to %q", group)
	}
	wantQuickModels(t, m, "on office", "", "beta", "shared")

	press(t, m, tea.KeyMsg{Type: tea.KeyCtrlL})
	if m.quick().Picking() != uiquick.PickModel {
		t.Fatalf("ctrl+l opened no list: %q", m.errBar.text)
	}
	press(t, m, tea.KeyMsg{Type: tea.KeyCtrlG})
	press(t, m, key("x"))
	if m.quick().Picking() != uiquick.PickNone || m.quick().Input.Value() != "x" {
		t.Fatalf("after ctrl+g the list is %d and the prompt %q", m.quick().Picking(), m.quick().Input.Value())
	}
	wantQuickModels(t, m, "after ctrl+g", "", "alpha", "shared")
	at := slices.IndexFunc(m.quick().Hits(), func(hit uiquick.Hit) bool { return hit.Action == uiquick.ClickEnv })
	hit := m.quick().Hits()[at]
	_, cmd := leftClickCmd(m, hit.X0+m.quick().OriginX, hit.Line+m.quick().OriginY)
	settle(t, m, cmd)
	wantQuickModels(t, m, "after a click on env", "", "beta", "shared")
}

// The group's default can change in another manager while the bar is open.
func TestQuickBarFollowsAGroupDefaultChangedElsewhere(t *testing.T) {
	m := environments(t, buildModel(t))
	m.selectGroupRow(t, "home")
	settle(t, m, m.openQuickMode())
	testenv.Must(t, m.services.store.SetGroupEnvironment("home", "work"))
	press(t, m, listedAgain(m))
	wantQuickModels(t, m, "after the default changed", "", "beta", "shared")
}

func TestAnOpenFormNoticesItsProfileWasEditedOrRemoved(t *testing.T) {
	m := environments(t, buildModel(t))
	refresh := func() {
		press(t, m, listedAgain(m))
		if m.followChoiceEnv() != nil {
			t.Fatal("the profile is looked up again on every message")
		}
	}
	m.selectGroupRow(t, "office")
	press(t, m, key("n"))
	wantFormModels(t, m, "before the edit,", "", "beta", "shared")

	_, err := m.services.store.SetEnvVars("work", map[string]string{"AM_TEST_ENV": "edited"})
	testenv.Must(t, err)
	testenv.Must(t, catalog.Keep(m.services.configDir, "claude", m.services.cfg.CLIs["claude"], workProfile(t, m), plainAnswer))
	refresh()
	wantFormModels(t, m, "after the edit,", "", "alpha", "shared")

	_, err = m.services.store.DeleteEnvProfile("work")
	testenv.Must(t, err)
	refresh()
	wantFormModels(t, m, "after the removal,")
}

func TestABarOnAConnectionReadsNoEnvironment(t *testing.T) {
	m := environments(t, connectedModel(t, &fakeSSH{}))
	m.selectGroupRow(t, "home")
	settle(t, m, m.openQuickMode())
	press(t, m, tea.KeyMsg{Type: tea.KeyCtrlG})
	wantQuickModels(t, m, "stepped to work", "", "beta", "shared")
	m.rail.Focus(boxGroup)
	press(t, m, nil)
	wantQuickModels(t, m, "on the connection", "", "alpha", "shared")
}

func TestABarBackFromAConnectionHasItsRememberedPick(t *testing.T) {
	m := environments(t, connectedModel(t, &fakeSSH{}))
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: "choice.claude", Value: `{"Model":"alpha"}`}})
	m.selectGroupRow(t, "office")
	settle(t, m, m.openQuickMode())
	m.rail.Focus(boxGroup)
	press(t, m, nil)
	wantPick(t, "on the connection", quickLaunch(t, m), spawn.Pick{})
	m.selectGroupRow(t, "home")
	press(t, m, nil)
	wantPick(t, "back on home", quickLaunch(t, m), spawn.Pick{Model: "alpha"})
}

// The remembered pick is this machine's, so a connection is sent only a pick
// made in the bar, whichever row the bar was opened on.
func TestABarSendsAConnectionOnlyAPickMadeInIt(t *testing.T) {
	m := environments(t, connectedModel(t, &fakeSSH{}))
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: "choice.claude", Value: `{"Model":"alpha"}`}})
	onHome := func() {
		m.selectGroupRow(t, "home")
		press(t, m, nil)
	}
	onConnection := func() {
		m.rail.Focus(boxGroup)
		press(t, m, nil)
	}
	for opened, order := range map[string][]func(){"on the connection": {onConnection, onHome}, "here": {onHome, onConnection, onHome}} {
		order[0]()
		settle(t, m, m.openQuickMode())
		for _, move := range order[1:] {
			move()
		}
		wantPick(t, "opened "+opened+", on home", quickLaunch(t, m), spawn.Pick{Model: "alpha"})
		onConnection()
		wantPick(t, "opened "+opened+", on the connection", quickLaunch(t, m), spawn.Pick{})
		m.closeQuick()
	}
	onConnection()
	settle(t, m, m.openQuickMode())
	m.quick().Choice().PickEntry(m.quickBarHost(), "claude", 2)
	onHome()
	wantPick(t, "picked for the connection, on home", quickLaunch(t, m), spawn.Pick{Model: "shared"})
	onConnection()
	wantPick(t, "back on the connection", quickLaunch(t, m), spawn.Pick{Model: "shared"})
}

// A pick made in the bar or the form shows and launches while the next
// environment's list is read, and starts over if that list lacks it. One
// remembered from before waits for the list.
func TestAPickMadeHereStandsWhileTheNextListIsRead(t *testing.T) {
	for _, tc := range []struct {
		name    string
		open    tea.Msg
		choice  func(*Model) *spawn.Choice
		stepEnv tea.Msg
		launch  func(*testing.T, *Model) spawn.Pick
	}{
		{"bar", key(" "), func(m *Model) *spawn.Choice { return m.quick().Choice() }, tea.KeyMsg{Type: tea.KeyCtrlG}, quickLaunch},
		{"form", key("n"), func(m *Model) *spawn.Choice { return m.form().Choice() }, key("right"), formLaunch},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := environments(t, buildModel(t))
			m.settings.Cache.ApplyValues([]uisettings.Value{{Key: "choice.claude", Value: `{"Model":"shared"}`}})
			m.selectGroupRow(t, "home")
			press(t, m, tc.open)
			if m.form() != nil {
				m.form().FocusField(m.spawnHost(), spawn.FieldEnv)
			}
			toWork := func(when, shown string, during, after spawn.Pick) {
				t.Helper()
				_, reading := m.Update(tc.stepEnv)
				if screen := ansi.Strip(m.View()); !strings.Contains(screen, shown+"reading models from") || shown == "" && strings.Contains(screen, "shared") {
					t.Fatalf("%s, during the read the screen shows no %q:\n%s", when, shown, screen)
				}
				wantPick(t, when+", during the read", tc.launch(t, m), during)
				settle(t, m, reading)
				wantPick(t, when+", after the read", tc.launch(t, m), after)
			}
			none, remembered := spawn.Pick{}, spawn.Pick{Model: "shared"}
			toWork("remembered", "", none, remembered)
			press(t, m, tc.stepEnv)
			tc.choice(m).CycleEffort(m.spawnHost(), "claude", 1)
			picked := spawn.Pick{Model: "shared", Effort: "low"}
			toWork("picked", "shared · low · ", picked, picked)
			press(t, m, tc.stepEnv)
			tc.choice(m).PickEntry(m.spawnHost(), "claude", 1)
			picked = spawn.Pick{Model: "alpha"}
			toWork("picked one work lacks", "alpha · ", picked, none)
			press(t, m, tc.stepEnv)
			wantPick(t, "back where it was picked", tc.launch(t, m), picked)
		})
	}
}

// A shell can edit the profile while its models are typed at.
func TestTheModelRowKeepsItsTextWhenItsProfileIsEdited(t *testing.T) {
	m := environments(t, buildModel(t))
	const kept = `{"Model":"shared","Effort":"max"}`
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: "choice.claude", Value: kept}})
	m.selectGroupRow(t, "office")
	press(t, m, key("n"))
	m.form().FocusField(m.spawnHost(), spawn.FieldModel)
	edit := func(value string) tea.Cmd {
		_, err := m.services.store.SetEnvVars("work", map[string]string{"AM_TEST_ENV": value})
		testenv.Must(t, err)
		testenv.Must(t, catalog.Keep(m.services.configDir, "claude", m.services.cfg.CLIs["claude"], workProfile(t, m), workAnswer))
		_, reading := m.Update(listedAgain(m))
		return reading
	}
	typed := func(when, want string, keys ...tea.Msg) {
		t.Helper()
		for _, pressed := range keys {
			m.Update(pressed)
		}
		if got := m.form().Choice().FilterValue(); got != want {
			t.Fatalf("%s the row holds %q, want %q", when, got, want)
		}
	}
	reading := edit("once")
	typed("a letter taken back during the read,", "", key("x"), tea.KeyMsg{Type: tea.KeyBackspace})
	if got := m.settings.Cache.Value("choice.claude"); got != kept {
		t.Fatalf("typing during the read changed the remembered pick to %s", got)
	}
	typed("typed at during the read,", "b", key("b"))
	settle(t, m, reading)
	typed("with the remembered pick back on the list,", "b")

	reading = edit("twice")
	typed("typed at across an edit,", "be", key("e"))
	if body := formBody(m); !strings.Contains(body, "> be") || !strings.Contains(body, "reading models from claude") {
		t.Fatalf("the form during the read:\n%s", body)
	}
	if _, err := m.form().Choice().Launch(m.spawnHost(), "claude", "be"); err == nil || !strings.Contains(err.Error(), "still reading models from claude") {
		t.Fatalf("submitted during the read: %v", err)
	}
	settle(t, m, reading)
	typed("typed at after it,", "bet", key("t"))
	wantFormModels(t, m, "typed at after it,", "beta")
	typed("completed,", "beta", tea.KeyMsg{Type: tea.KeyTab})
	wantPick(t, "completed,", formLaunch(t, m), spawn.Pick{Model: "beta"})

	reading = edit("a third time")
	typed("at a key that types nothing,", "", tea.KeyMsg{Type: tea.KeyHome})
	wantPick(t, "at a key that types nothing,", formLaunch(t, m), spawn.Pick{Model: "beta"})
	typed("emptied during the read,", "", key("x"), tea.KeyMsg{Type: tea.KeyBackspace})
	wantPick(t, "emptied during the read,", formLaunch(t, m), spawn.Pick{})
	settle(t, m, reading)
	typed("emptied during the read, with the list in,", "")
	wantPick(t, "emptied during the read, with the list in,", formLaunch(t, m), spawn.Pick{})
}

// The reason a CLI gives no list takes the model row over, so text left in it
// must not hold up a spawn on the CLI's default.
func TestTextInTheModelRowGoesWhenNoListComes(t *testing.T) {
	m := environments(t, buildModel(t))
	typeThen := func(when string, lose func()) {
		t.Helper()
		m.selectGroupRow(t, "office")
		press(t, m, key("n"))
		m.form().FocusField(m.spawnHost(), spawn.FieldModel)
		m.Update(key("x"))
		lose()
		if body := formBody(m); !strings.Contains(body, "couldn't read models from claude") || strings.Contains(body, "> x") {
			t.Fatalf("%s the form shows:\n%s", when, body)
		}
		wantPick(t, when, formLaunch(t, m), spawn.Pick{})
		m.closeForm()
	}
	typeThen("stepped to an environment known to have none,", func() {
		m.ledger.spawner.Catalogs[uilaunch.CatalogKey{Tool: "claude"}] = &uilaunch.CatalogState{Err: errors.New("signed out"), Loaded: true, CheckedAt: m.services.now()}
		m.form().FocusField(m.spawnHost(), spawn.FieldEnv)
		press(t, m, key("right"))
	})
	typeThen("with its profile removed,", func() {
		_, err := m.services.store.DeleteEnvProfile("work")
		testenv.Must(t, err)
		press(t, m, listedAgain(m))
	})
}

func TestAnEditedOrRemovedProfileIsNotOfferedItsOldModels(t *testing.T) {
	testenv.SkipPOSIXShell(t)
	m := environments(t, buildModel(t))
	dir := t.TempDir()
	asked := filepath.Join(dir, "asked")
	script := filepath.Join(dir, "cli")
	testenv.Must(t, os.WriteFile(script, []byte("#!/bin/sh\necho x >> "+asked+"\n[ \"$AM_TEST_ENV\" = broken ] && exit 1\necho p/$AM_TEST_ENV\n"), 0o755))
	tool := m.services.cfg.CLIs["claude"]
	tool.CatalogCommand = script
	m.services.cfg.CLIs["claude"] = tool
	asks := func() int {
		raw, _ := os.ReadFile(asked)
		return strings.Count(string(raw), "x")
	}
	edit := func(value string) {
		_, err := m.services.store.SetEnvVars("work", map[string]string{"AM_TEST_ENV": value})
		testenv.Must(t, err)
	}
	// reopen returns before the profile is read, with what is still to run.
	reopen := func() tea.Cmd {
		if m.form() != nil {
			press(t, m, key("esc"))
		}
		_, cmd := m.Update(key("n"))
		return cmd
	}
	m.selectGroupRow(t, "office")
	edit("first")
	settle(t, m, reopen())
	wantFormModels(t, m, "asked under the first value,", "", "p/first")
	settle(t, m, reopen())
	wantFormModels(t, m, "reopened,", "", "p/first")
	if asks() != 1 {
		t.Fatalf("an unedited profile was asked %d times", asks())
	}

	edit("second")
	pending := reopen()
	wantFormModels(t, m, "before the edited profile is read,")
	settle(t, m, pending)
	wantFormModels(t, m, "after an edit,", "", "p/second")

	edit("broken")
	settle(t, m, reopen())
	wantFormModels(t, m, "after a failure,")
	edit("mended")
	settle(t, m, reopen())
	wantFormModels(t, m, "after the failed profile was edited,", "", "p/mended")

	_, err := m.services.store.DeleteEnvProfile("work")
	testenv.Must(t, err)
	settle(t, m, reopen())
	wantFormModels(t, m, "under a removed profile,")
	if note, listed := spawn.ModelNote(m.spawnHost(), "claude", spawn.Styles{}); listed || !strings.Contains(ansi.Strip(note), "no longer exists") {
		t.Fatalf("model row under a removed profile: %q", note)
	}
}

// The answer to a question asked before an edit is not the edited profile's.
func TestAnAnswerFromBeforeAnEditIsDropped(t *testing.T) {
	m := environments(t, buildModel(t))
	m.selectGroupRow(t, "office")
	press(t, m, key("n"))
	before := workProfile(t, m)
	_, err := m.services.store.SetEnvVars("work", map[string]string{"AM_TEST_ENV": "edited"})
	testenv.Must(t, err)
	testenv.Must(t, catalog.Keep(m.services.configDir, "claude", m.services.cfg.CLIs["claude"], workProfile(t, m), plainAnswer))
	press(t, m, key("esc"))
	press(t, m, key("n"))
	press(t, m, uilaunch.CatalogMsg{Tool: "claude", Env: before, Cat: workAnswer})
	wantFormModels(t, m, "after the older answer landed,", "", "alpha", "shared")
}
