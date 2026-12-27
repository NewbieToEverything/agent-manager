package settings

import (
	"strings"

	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	"github.com/charmbracelet/x/ansi"
)

// explanations say what each row does and what its values mean.
var explanations = [FieldCount]string{
	FieldTool:           "The CLI a new session starts with. Creating a local session sets it to the CLI you picked.",
	FieldTheme:          "The color palette, shown as you step through it. Picking one turns theme follows OS off.",
	FieldThemeAuto:      "Switches between a light and a dark theme along with your OS or terminal.",
	FieldBackground:     "theme paints the palette's backdrop. terminal keeps your terminal's own colors, for a translucent window.",
	FieldGlyphs:         "Advanced draws Unicode marks, Nerd Font needs a font that has its icons, Compatible keeps to ASCII marks.",
	FieldAgentIcons:     "Puts each agent's icon before its session name.",
	FieldDensity:        "compact gives a session one line. comfortable gives it three: its name, your last message and the agent's.",
	FieldSessionLayout:  "split shows a preview beside the session list. full screen gives the list the whole width.",
	FieldHeader:         "Shows or hides the header above the session list.",
	FieldStats:          "Shows or hides the CPU, memory, disk and network readings under the session list.",
	FieldLayout:         "How review draws a diff. split puts old and new side by side, unified puts them in one column.",
	FieldReviewScope:    "The changes review shows when a session has no scope of its own yet. s in review switches it.",
	FieldFocusKey:       "What ↵ and A do on a session. Focus opens it inside the manager, attach opens it full screen.",
	FieldArrowStep:      "What → does on a session: focus it, or attach to it full screen. ← steps back out. off turns both off.",
	FieldScrollStep:     "How far a wheel notch or shift+↑↓ scrolls in a focused session.",
	FieldMouse:          "on lets the manager answer clicks and the wheel. off leaves them to your terminal, to select text.",
	FieldWorktree:       "Starts new sessions in a git worktree of their own. The new session form can still change it.",
	FieldBaseFetch:      "Fetches the branch a new worktree starts from, so it begins at the remote's latest commit.",
	FieldCoordination:   "on request has agents work with other sessions only when you ask. proactive lets them delegate on their own.",
	FieldNotify:         "Sends a desktop notification when a session waits for you or hits an error.",
	FieldNotifyFinish:   "Also notifies you when a session finishes its turn.",
	FieldCrashReports:   "Sends a report to the developers when the manager crashes.",
	FieldEditor:         "The editor a session's directory opens in. auto uses one it finds, custom takes a command you type.",
	FieldKeybindings:    "The keys of the session list, and the ones the manager keeps inside a session.",
	FieldCLIs:           "Which CLIs you can pick for a new session. Running sessions are not affected.",
	FieldPrompts:        "Named instructions to reuse in a new session, a quick prompt or a focused session.",
	FieldEnvs:           "Sets of environment variables a session can start with. Edit them in a shell with agent-manager env.",
	FieldSetup:          "Goes through the setup of the first launch again.",
	FieldDocs:           "Opens the documentation in your browser.",
	FieldBugReport:      "Opens the bug report form in your browser.",
	FieldFeatureRequest: "Opens the feature request form in your browser.",
	FieldUpdate:         "The version you are running. When a newer one is out, ↵ installs it and restarts the manager.",
}

// explain is the block under the rows that explains the selected one. It is as
// tall as the page's longest text, so the rows hold still under a click.
func (s *State) explain(ctx ViewContext, ids []int, cursor, room int) []string {
	if !s.Explain {
		return nil
	}
	height := 0
	var lines []string
	for _, id := range ids {
		text := explanations[id]
		if !s.SectionOpen {
			text = sections[id].explain
		}
		text = presentation.KeyLabel(ctx.GlyphMode, presentation.NavigationLabel(ctx.GlyphMode, text))
		wrapped := strings.Split(ansi.Wordwrap(text, ctx.InnerWidth-2, ""), "\n")
		height = max(height, len(wrapped))
		if id == cursor {
			lines = wrapped
		}
	}
	// A short terminal keeps a row and the blank line above the text.
	height = min(height, room-2)
	if height < 1 {
		return nil
	}
	block := make([]string, height+1)
	for i := range min(height, len(lines)) {
		block[i+1] = "  " + ctx.Styles.Muted.Render(lines[i])
	}
	return block
}
