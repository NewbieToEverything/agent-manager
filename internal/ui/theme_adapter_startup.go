package ui

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/YoanWai/agent-manager/internal/inputguard"
	"github.com/YoanWai/agent-manager/internal/systheme"
	uisettings "github.com/YoanWai/agent-manager/internal/ui/settings"
	uitheme "github.com/YoanWai/agent-manager/internal/ui/theme"
	tea "github.com/charmbracelet/bubbletea"
)

const (
	colorInitialBudget  = 600 * time.Millisecond
	colorIdleAfterReply = 150 * time.Millisecond
	colorMaxBudget      = 1200 * time.Millisecond
)

type samplingInput interface{ SetSamplingMode(bool) }

type colorStartup struct {
	active             bool
	queryContext       context.Context
	cancelQuery        context.CancelFunc
	guard              samplingInput
	output             io.Writer
	palette            [16]string
	background         systheme.Scheme
	started, lastReply time.Time
	expectBackground   bool
	receivedBackground bool
}

type ColorReplyMsg struct{ inputguard.ColorReply }
type colorStartedMsg struct {
	at               time.Time
	expectBackground bool
	err              error
}
type colorDeadlineMsg struct{}

func (m *Model) PrepareTerminal() {
	m.mouse.released = true
	SetHostPalette(nil)
}

func (m *Model) EnableStartupColorSampling(guard samplingInput, output io.Writer) {
	if !uitheme.AutoEnabled(m.services.store) {
		// Manual themes skip the desktop probe in newView, but the sample
		// still needs to know whether to request OSC 11.
		m.env.startupOSScheme = systheme.DetectOS()
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.env.colorStartup = colorStartup{active: true, guard: guard, output: output, queryContext: ctx, cancelQuery: cancel}
	m.mouse.released = true
	guard.SetSamplingMode(true)
}

func (m *Model) startColorSampling() tea.Cmd {
	output := m.env.colorStartup.output
	ctx := m.env.colorStartup.queryContext
	background := m.env.startupOSScheme == systheme.SchemeUnknown
	return func() tea.Msg {
		var query strings.Builder
		if background {
			query.WriteString("\x1b]11;?\x1b\\")
		}
		for i := 0; i < 16; i++ {
			fmt.Fprintf(&query, "\x1b]4;%d;?\x1b\\", i)
		}
		if ctx.Err() != nil {
			return nil
		}
		at := time.Now()
		n, err := io.WriteString(output, query.String())
		if err == nil && n != query.Len() {
			err = io.ErrShortWrite
		}
		return colorStartedMsg{at: at, expectBackground: background, err: err}
	}
}

func (s *colorStartup) complete() bool {
	if s.started.IsZero() || s.expectBackground && !s.receivedBackground {
		return false
	}
	for _, hex := range s.palette {
		if hex == "" {
			return false
		}
	}
	return true
}

func (s *colorStartup) deadline() time.Time {
	if s.lastReply.IsZero() {
		return s.started.Add(colorInitialBudget)
	}
	idle, hard := s.lastReply.Add(colorIdleAfterReply), s.started.Add(colorMaxBudget)
	if hard.Before(idle) {
		return hard
	}
	return idle
}

func colorTick(at time.Time) tea.Cmd {
	return tea.Tick(time.Until(at), func(time.Time) tea.Msg { return colorDeadlineMsg{} })
}

func (m *Model) routeColorMsg(msg tea.Msg) (tea.Model, tea.Cmd, bool) {
	s := &m.env.colorStartup
	switch msg := msg.(type) {
	case colorStartedMsg:
		if !s.active || m.effects.Quitting {
			return routed(m, nil)
		}
		s.started, s.expectBackground = msg.at, msg.expectBackground
		if msg.err != nil || s.complete() {
			return routed(m, m.finishColorSampling())
		}
		return routed(m, colorTick(s.deadline()))
	case colorDeadlineMsg:
		if !s.active || m.effects.Quitting || s.started.IsZero() {
			return routed(m, nil)
		}
		if time.Now().Before(s.deadline()) {
			return routed(m, colorTick(s.deadline()))
		}
		return routed(m, m.finishColorSampling())
	case ColorReplyMsg:
		if m.effects.Quitting {
			return routed(m, nil)
		}
		if !s.active {
			return routed(m, m.applyLateColor(msg.ColorReply))
		}
		switch msg.Kind {
		case inputguard.ColorPalette:
			if msg.Index < 0 || msg.Index >= len(s.palette) {
				return routed(m, nil)
			}
			s.palette[msg.Index] = msg.Hex
		case inputguard.ColorBackground:
			s.receivedBackground = true
			s.background = systheme.LuminanceScheme(msg.R, msg.G, msg.B)
		default:
			return routed(m, nil)
		}
		first := s.lastReply.IsZero()
		s.lastReply = time.Now()
		if s.complete() {
			return routed(m, m.finishColorSampling())
		}
		if first && !s.started.IsZero() {
			return routed(m, colorTick(s.deadline()))
		}
		return routed(m, nil)
	}
	return nil, nil, false
}

// SyncInitialTerminalColors preserves the fallback for a non-sampling startup.
func (m *Model) SyncInitialTerminalColors() { m.syncTerminalColors() }

func (m *Model) RestoreTerminalColors() {
	if m.env.colorStartup.cancelQuery != nil {
		m.env.colorStartup.cancelQuery()
	}
	if m.env.terminalColorsSynced {
		ResetTerminalColors()
	}
}

func (m *Model) syncTerminalColors() {
	m.env.terminalColorsSynced = true
	SyncTerminalColors()
}

func (m *Model) applySampledScheme() {
	cache := m.settings.Cache
	if !uisettings.FlagOn(uisettings.ThemeAutoSetting, cache.Value(uisettings.ThemeAutoSetting)) {
		return
	}
	scheme := m.env.scheme
	if scheme == systheme.SchemeUnknown {
		scheme = m.env.startupOSScheme
		if scheme == systheme.SchemeUnknown {
			scheme = m.env.hostScheme
		}
	}
	if scheme != systheme.SchemeUnknown {
		name := uitheme.Auto(cache.Value(uisettings.ThemeSetting), scheme)
		applyTheme(uitheme.Palettes[uitheme.Index(name)])
	}
}

func (m *Model) finishColorSampling() tea.Cmd {
	s := &m.env.colorStartup
	s.cancelQuery()
	s.guard.SetSamplingMode(false)
	s.active = false
	SetHostPalette(s.palette[:])
	if m.env.scheme == systheme.SchemeUnknown && s.receivedBackground {
		m.env.hostScheme = s.background
	}
	m.applySampledScheme()
	m.syncTerminalColors()
	return tea.Batch(m.syncPaneTheme(), m.setupOnLaunch())
}

func (m *Model) applyLateColor(reply inputguard.ColorReply) tea.Cmd {
	switch reply.Kind {
	case inputguard.ColorPalette:
		if reply.Index < 0 || reply.Index >= 16 {
			return nil
		}
		var colors [16]string
		copy(colors[:], hostPalette)
		if colors[reply.Index] == reply.Hex {
			return nil
		}
		colors[reply.Index] = reply.Hex
		SetHostPalette(colors[:])
		return m.syncPaneTheme()
	case inputguard.ColorBackground:
		if os.Getenv("TMUX") == "" && m.env.terminalColorsSynced || m.env.hostScheme != systheme.SchemeUnknown {
			return nil
		}
		m.env.hostScheme = systheme.LuminanceScheme(reply.R, reply.G, reply.B)
		if m.env.scheme != systheme.SchemeUnknown || m.env.startupOSScheme != systheme.SchemeUnknown {
			return nil
		}
		return m.applyFollowedScheme(m.env.hostScheme)
	}
	return nil
}
