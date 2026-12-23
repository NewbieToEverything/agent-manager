package ui

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/YoanWai/agent-manager/internal/inputguard"
	"github.com/YoanWai/agent-manager/internal/keybind"
	"github.com/YoanWai/agent-manager/internal/keybind/keybindtest"
	"github.com/YoanWai/agent-manager/internal/systheme"
	"github.com/YoanWai/agent-manager/internal/termseq"
	uifocus "github.com/YoanWai/agent-manager/internal/ui/focus"
	onboardingruntime "github.com/YoanWai/agent-manager/internal/ui/onboarding/runtime"
	uisettings "github.com/YoanWai/agent-manager/internal/ui/settings"
	uiterminal "github.com/YoanWai/agent-manager/internal/ui/terminal"
	uitheme "github.com/YoanWai/agent-manager/internal/ui/theme"
	tea "github.com/charmbracelet/bubbletea"
)

type startupGuardFixture struct{ sampling bool }

func (g *startupGuardFixture) SetSamplingMode(enabled bool) { g.sampling = enabled }

func startupColorModel(t *testing.T) (*Model, *startupGuardFixture, *bytes.Buffer) {
	t.Helper()
	oldTheme, oldPalette, oldOut := uitheme.Current(), hostPalette, termseq.Out
	t.Cleanup(func() { applyTheme(oldTheme); SetHostPalette(oldPalette); termseq.Out = oldOut })
	t.Setenv("TMUX", "")
	m := buildModel(t)
	g := &startupGuardFixture{}
	out := &bytes.Buffer{}
	termseq.Out = out
	m.EnableStartupColorSampling(g, out)
	m.env.startupOSScheme = systheme.SchemeUnknown
	return m, g, out
}

func TestStartupColorGateAndPublication(t *testing.T) {
	m, g, out := startupColorModel(t)
	started := m.startColorSampling()().(colorStartedMsg)
	query := out.String()
	if !strings.HasPrefix(query, "\x1b]11;?\x1b\\") || strings.Count(query, "\x1b]4;") != 16 {
		t.Fatalf("query %q", query)
	}
	m.Update(started)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 35})
	m.Update(uiterminal.SchemeMsg{Light: true})
	before := m.screenID()
	for _, key := range "rna" {
		m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{key}})
	}
	if m.screenID() != before || !g.sampling || !m.mouse.released || strings.Contains(out.String(), "\x1b]11;#") {
		t.Fatal("startup leaked business input, mouse or setter")
	}
	for i := 0; i < 16; i++ {
		m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorPalette, Index: i, Hex: fmt.Sprintf("#%02x1122", i)}})
	}
	if !m.env.colorStartup.active {
		t.Fatal("finished before background reply")
	}
	m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorBackground, R: 10, G: 20, B: 30}})
	if m.env.colorStartup.active || g.sampling || m.mouse.released {
		t.Fatal("startup did not become interactive")
	}
	if len(paneTheme().Palette) != 16 || paneTheme().Palette[15] != "#0f1122" {
		t.Fatalf("palette = %+v", paneTheme().Palette)
	}
	if !strings.Contains(out.String(), "\x1b]11;#") {
		t.Fatal("missing terminal setter")
	}
	if m.env.scheme != systheme.SchemeLight {
		t.Fatal("live mode 2031 scheme lost")
	}
	m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorPalette, Index: 15, Hex: "#ff0011"}})
	if paneTheme().Palette[15] != "#ff0011" {
		t.Fatal("late palette missed")
	}
}

func TestStartupColorDeadlines(t *testing.T) {
	t0 := time.Now()
	s := colorStartup{started: t0}
	if got := s.deadline().Sub(t0); got != 600*time.Millisecond {
		t.Fatalf("initial %v", got)
	}
	s.lastReply = t0.Add(450 * time.Millisecond)
	if got := s.deadline().Sub(s.lastReply); got != 150*time.Millisecond {
		t.Fatalf("idle %v", got)
	}
	s.lastReply = t0.Add(1150 * time.Millisecond)
	if got := s.deadline().Sub(t0); got != 1200*time.Millisecond {
		t.Fatalf("max %v", got)
	}
	for _, partial := range []bool{false, true} {
		t.Run(fmt.Sprint(partial), func(t *testing.T) {
			m, g, _ := startupColorModel(t)
			m.Update(colorStartedMsg{at: time.Now().Add(-700 * time.Millisecond)})
			if partial {
				m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorPalette, Index: 1, Hex: "#123456"}})
				m.env.colorStartup.lastReply = time.Now().Add(-160 * time.Millisecond)
			}
			m.Update(colorDeadlineMsg{})
			if m.env.colorStartup.active || g.sampling {
				t.Fatal("timeout did not release startup")
			}
			if partial && paneTheme().Palette[1] != "#123456" {
				t.Fatal("partial sample not kept")
			}
			m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorPalette, Index: 2, Hex: "#abcdef"}})
			if paneTheme().Palette[2] != "#abcdef" {
				t.Fatal("late color not applied")
			}
		})
	}
}

type failedColorWriter struct{}

func (failedColorWriter) Write([]byte) (int, error) { return 0, errors.New("query write failed") }

func TestStartupColorWriteErrorFallsBack(t *testing.T) {
	m, g, _ := startupColorModel(t)
	m.env.colorStartup.output = failedColorWriter{}
	msg := m.startColorSampling()().(colorStartedMsg)
	if msg.err == nil {
		t.Fatal("expected query write failure")
	}
	m.Update(msg)
	if m.env.colorStartup.active || g.sampling {
		t.Fatal("write error did not release gate")
	}
}

func TestStartupColorCancelDoesNotSendDeferredQuery(t *testing.T) {
	m, _, out := startupColorModel(t)
	cmd := m.startColorSampling()
	m.Update(tea.KeyMsg{Type: tea.KeyCtrlC})
	if !m.effects.Quitting {
		t.Fatal("Ctrl+C did not cancel startup")
	}
	if msg := cmd(); msg != nil || out.Len() != 0 {
		t.Fatalf("canceled query = %v, bytes %q", msg, out.String())
	}
	m.RestoreTerminalColors()
	if out.Len() != 0 {
		t.Fatalf("restored colors without setter: %q", out.String())
	}
}

func TestStartupColorLateBackgroundCannotSampleOwnSetter(t *testing.T) {
	m, _, _ := startupColorModel(t)
	m.Update(colorStartedMsg{at: time.Now().Add(-700 * time.Millisecond)})
	m.Update(colorDeadlineMsg{})
	m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorBackground, R: 255, G: 255, B: 255}})
	if m.env.hostScheme != systheme.SchemeUnknown {
		t.Fatal("sampled background after setter")
	}
}

func TestStartupColorKnownOSNeedsOnlyPalette(t *testing.T) {
	m, g, out := startupColorModel(t)
	m.env.startupOSScheme = systheme.SchemeDark
	msg := m.startColorSampling()().(colorStartedMsg)
	if msg.expectBackground || strings.Contains(out.String(), "\x1b]11;?") {
		t.Fatalf("known OS still queried background: %q", out.String())
	}
	m.Update(msg)
	for i := 0; i < 16; i++ {
		m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorPalette, Index: i, Hex: "#112233"}})
	}
	if m.env.colorStartup.active || g.sampling {
		t.Fatal("palette did not finish without OSC 11")
	}
}

func TestStartupColorSettingsAndOnboardingUseSample(t *testing.T) {
	m, _, out := startupColorModel(t)
	m.Update(colorStartedMsg{at: time.Now().Add(-700 * time.Millisecond), expectBackground: true})
	m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorBackground, R: 255, G: 255, B: 255}})
	m.env.colorStartup.lastReply = time.Now().Add(-160 * time.Millisecond)
	m.Update(colorDeadlineMsg{})
	if m.env.hostScheme != systheme.SchemeLight {
		t.Fatal("sampled scheme not saved")
	}
	t.Setenv("COLORFGBG", "15;0")
	if got := m.liveScheme(func() systheme.Scheme { return systheme.SchemeUnknown }); got != systheme.SchemeLight {
		t.Fatal("environment overrode host sample")
	}
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: uisettings.ThemeAutoSetting, Value: "on"}, {Key: uisettings.ThemeSetting, Value: "tokyo night"}})
	d := uisettings.State{ManualTheme: "tokyo night", ThemeAuto: true}
	want := m.resolveAutoScheme()
	m.runSettingsResult(&d, uisettings.Result{Palette: true, DetectTheme: true})
	if uitheme.Current().LightBackdrop() != (want == systheme.SchemeLight) {
		t.Fatal("Settings ignored resolved scheme")
	}
	m.openSetup(true)
	setup := setupState(t, m)
	m.applySetupProbe(onboardingruntime.ProbeRequest{Target: setup.ID()}, onboardingruntime.ProbeResult{Scheme: systheme.SchemeUnknown}, nil)
	if !uitheme.Current().LightBackdrop() {
		t.Fatal("Onboarding ignored cached host scheme")
	}
	if strings.Contains(out.String(), "\x1b]11;?") {
		t.Fatal("runtime path sent a background query")
	}
}

func TestStartupColorLateBackgroundRespectsCurrentSettingsChoice(t *testing.T) {
	m, _, _ := startupColorModel(t)
	m.Update(colorStartedMsg{at: time.Now().Add(-700 * time.Millisecond)})
	m.Update(colorDeadlineMsg{})
	t.Setenv("TMUX", "isolated-hosting-tmux") // The host setter is disabled in a hosting tmux.
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: uisettings.ThemeAutoSetting, Value: "on"}, {Key: uisettings.ThemeSetting, Value: "catppuccin mocha"}})
	applyTheme(uitheme.Palettes[uitheme.Index("catppuccin mocha")])
	m.openSettings()
	d := m.settingsCard().State()
	d.ThemeAuto = false // Unsaved change while the dialog is open.
	d.ShowTheme(d.ManualTheme)
	m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorBackground, R: 255, G: 255, B: 255}})
	if m.env.hostScheme != systheme.SchemeLight {
		t.Fatal("late host background was not cached")
	}
	if got := uitheme.Current().Name; got != "catppuccin mocha" {
		t.Fatalf("late sample overrode unsaved manual choice: %q", got)
	}
	if d.ThemeAuto || uitheme.Palettes[d.ThemeIndex].Name != "catppuccin mocha" {
		t.Fatal("settings choice changed")
	}
}

func TestStartupColorExtendedKeyGate(t *testing.T) {
	m, _, _ := startupColorModel(t)
	m.prefs.fullLayout = false
	m.services.listKeys = m.services.listKeys.With(keybind.Resize, keybindtest.Binding(t, "ctrl+@"))
	name, ok := uifocus.ExtendedKeyName([]byte("\x1b[32;5u"))
	if !ok {
		t.Fatal("fixture CSI u did not decode")
	}
	m.Update(uifocus.ExtendedKeyMsg{Name: name})
	if m.layout.split.ResizeMode {
		t.Fatal("extended key armed resize during sampling")
	}
	m.Update(colorStartedMsg{at: time.Now().Add(-700 * time.Millisecond)})
	m.Update(colorDeadlineMsg{})
	m.Update(uifocus.ExtendedKeyMsg{Name: name})
	if !m.layout.split.ResizeMode {
		t.Fatal("extended key did not arm resize in Ready")
	}
}

func TestStartupColorLateBackgroundFollowsUnsavedAutoSetting(t *testing.T) {
	m, _, _ := startupColorModel(t)
	m.Update(colorStartedMsg{at: time.Now().Add(-700 * time.Millisecond)})
	m.Update(colorDeadlineMsg{})
	t.Setenv("TMUX", "isolated-hosting-tmux")
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: uisettings.ThemeAutoSetting, Value: "off"}, {Key: uisettings.ThemeSetting, Value: "catppuccin mocha"}})
	applyTheme(uitheme.Palettes[uitheme.Index("catppuccin mocha")])
	m.openSettings()
	d := m.settingsCard().State()
	d.ThemeAuto = true
	m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorBackground, R: 255, G: 255, B: 255}})
	if got := uitheme.Current().Name; got != "catppuccin latte" {
		t.Fatalf("late background did not follow unsaved auto: %q", got)
	}
	if uitheme.Palettes[d.ThemeIndex].Name != "catppuccin latte" || d.ManualTheme != "catppuccin mocha" {
		t.Fatal("settings theme and manual choice differ")
	}
}

func TestStartupColorLateBackgroundUpdatesOnboardingPreview(t *testing.T) {
	m, _, _ := startupColorModel(t)
	m.Update(colorStartedMsg{at: time.Now().Add(-700 * time.Millisecond)})
	m.Update(colorDeadlineMsg{})
	t.Setenv("TMUX", "isolated-hosting-tmux")
	t.Setenv("COLORFGBG", "15;0")
	m.settings.Cache.ApplyValues([]uisettings.Value{{Key: uisettings.ThemeAutoSetting, Value: "on"}, {Key: uisettings.ThemeSetting, Value: "catppuccin mocha"}})
	applyTheme(uitheme.Palettes[uitheme.Index("catppuccin mocha")])
	m.openSetup(true)
	setup := setupState(t, m)
	m.applySetupProbe(onboardingruntime.ProbeRequest{Target: setup.ID()}, onboardingruntime.ProbeResult{Scheme: systheme.SchemeUnknown}, nil)
	m.Update(ColorReplyMsg{inputguard.ColorReply{Kind: inputguard.ColorBackground, R: 255, G: 255, B: 255}})
	if got := setup.Palette(setup.Shown(), uitheme.Current().Name); got != "catppuccin latte" || uitheme.Current().Name != got {
		t.Fatalf("late background did not update setup: %q / %q", got, uitheme.Current().Name)
	}
}
