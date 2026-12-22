package presentation

type GlyphMode string

const (
	GlyphModeBasic    GlyphMode = "basic"
	GlyphModeAdvanced GlyphMode = "advanced"
	// Advanced plus marks that need a Nerd Font; never a default, as terminals have no standard way to report their font.
	GlyphModeNerd GlyphMode = "nerd"
	// An unset preference follows this default; explicit choices survive a change.
	DefaultGlyphMode = GlyphModeAdvanced
	GlyphModeSetting = "glyph_mode"
)

// Row marks share a one-cell column. ASCII keeps that geometry without
// relying on font fallback.
const (
	workingGlyph  = "*"
	startingGlyph = "~"
	waitingGlyph  = "?"
	finishedGlyph = "+"
	erroredGlyph  = "!"
	idleGlyph     = "."

	reorderGrip      = "="
	inboxGlyph       = "@"
	branchGlyph      = "Y"
	groupOpenGlyph   = "v"
	groupClosedGlyph = ">"
)

var startupFrames = [...]string{"|", "/", "-", "\\"}

var advancedStartupFrames = [...]string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

var nerdStartupFrames = [...]string{"\uEE06", "\uEE07", "\uEE08", "\uEE09", "\uEE0A", "\uEE0B"}

func (g GlyphSet) StatusGlyph(s string) string {
	switch s {
	case "working":
		return g.WorkingGlyph
	case "starting":
		return g.StartingGlyph
	case "waiting":
		return g.WaitingGlyph
	case "finished":
		return g.FinishedGlyph
	case "errored":
		return g.ErroredGlyph
	case "dead":
		return g.DeadGlyph
	default:
		return g.IdleGlyph
	}
}

type GlyphSet struct {
	PromptGlyph, ReplyGlyph, SearchGlyph, SelectionGlyph                                                     string
	SettingsGlyph, NewSessionGlyph, NewGlyph, ArchiveGlyph, RestoreGlyph                                     string
	RestartGlyph, DeleteGlyph, MoveGlyph, ResetGlyph, ReviewGlyph, SetupGlyph                                string
	FeedGlyph, UpdateGlyph, DownloadGlyph, RefreshGlyph                                                      string
	WarningGlyph, CardErrorGlyph, DiffErrorGlyph, DiffCleanGlyph, DiffDoneGlyph, DiffPendingGlyph            string
	WorktreeGlyph, AfterTurnArchiveGlyph, AfterTurnKillGlyph                                                 string
	WorkingGlyph, StartingGlyph, WaitingGlyph, FinishedGlyph, ErroredGlyph, DeadGlyph, CrossGlyph, IdleGlyph string
	ReorderGrip, InboxGlyph, BranchGlyph, GroupOpenGlyph, GroupClosedGlyph                                   string
	ShellGlyph, LoaderHead, LoaderTail, LoaderRest                                                           string
	HeadsUpGlyph, TipGlyph, FeatureGlyph, FixGlyph, OtherGlyph, StartedGlyph, PeopleGlyph                    string
	SectionBarGlyph, UnreadGlyph, HighlightGlyph                                                             string
	StartupFrames                                                                                            []string
}

func GlyphsFor(mode GlyphMode) GlyphSet {
	if mode.Effective() != GlyphModeBasic {
		set := GlyphSet{
			WorkingGlyph: "◐", StartingGlyph: "◌", WaitingGlyph: "◆", FinishedGlyph: "●", ErroredGlyph: erroredGlyph, DeadGlyph: "✕", CrossGlyph: "✕", IdleGlyph: "○",
			ReorderGrip: "⠿", InboxGlyph: "✉", BranchGlyph: "⑂", GroupOpenGlyph: "▾", GroupClosedGlyph: "▸",
			ShellGlyph: "❯", LoaderHead: "●", LoaderTail: "•", LoaderRest: "·",
			PromptGlyph: "❯", ReplyGlyph: "↳", SearchGlyph: "⌕", SelectionGlyph: "❯",
			SettingsGlyph: "⚙", NewSessionGlyph: "◆", NewGlyph: "✦", ArchiveGlyph: "◇", RestoreGlyph: "◆",
			RestartGlyph: "↻", DeleteGlyph: "⚠", MoveGlyph: "⇄", ResetGlyph: "↺", ReviewGlyph: "⌥", SetupGlyph: "◈",
			FeedGlyph: "◆", UpdateGlyph: "↑", DownloadGlyph: "↓", RefreshGlyph: "↻",
			WarningGlyph: "▲", CardErrorGlyph: "⚠", DiffErrorGlyph: "✖", DiffCleanGlyph: "✓", DiffDoneGlyph: "✔", DiffPendingGlyph: "○",
			WorktreeGlyph: "⎇", AfterTurnArchiveGlyph: "↓", AfterTurnKillGlyph: "■",
			HeadsUpGlyph: "▲", TipGlyph: "✧", FeatureGlyph: "✚", FixGlyph: "●", OtherGlyph: "◌", StartedGlyph: "◇", PeopleGlyph: "♥",
			SectionBarGlyph: "▍", UnreadGlyph: "●", HighlightGlyph: "◆",
			StartupFrames: advancedStartupFrames[:],
		}
		if mode == GlyphModeNerd {
			set.useNerdIcons()
		}
		return set
	}
	return GlyphSet{
		WorkingGlyph: workingGlyph, StartingGlyph: startingGlyph, WaitingGlyph: waitingGlyph,
		FinishedGlyph: finishedGlyph, ErroredGlyph: erroredGlyph, DeadGlyph: "x", CrossGlyph: "x", IdleGlyph: idleGlyph,
		ReorderGrip: reorderGrip, InboxGlyph: inboxGlyph, BranchGlyph: branchGlyph,
		GroupOpenGlyph: groupOpenGlyph, GroupClosedGlyph: groupClosedGlyph,
		PromptGlyph: ">", ReplyGlyph: "<", SearchGlyph: "/", SelectionGlyph: ">",
		SettingsGlyph: "#", NewSessionGlyph: "+", NewGlyph: "+", ArchiveGlyph: "A", RestoreGlyph: "R",
		RestartGlyph: "R", DeleteGlyph: "!", MoveGlyph: "M", ResetGlyph: "R", ReviewGlyph: "D", SetupGlyph: "!",
		FeedGlyph: "i", UpdateGlyph: "^", DownloadGlyph: "v", RefreshGlyph: "R",
		WarningGlyph: "!", CardErrorGlyph: "x", DiffErrorGlyph: "x", DiffCleanGlyph: "+", DiffDoneGlyph: "+", DiffPendingGlyph: ".",
		WorktreeGlyph: branchGlyph, AfterTurnArchiveGlyph: "A", AfterTurnKillGlyph: "K",
		ShellGlyph: ">", LoaderHead: "*", LoaderTail: ":", LoaderRest: ".", StartupFrames: startupFrames[:],
		HeadsUpGlyph: "!", TipGlyph: "?", FeatureGlyph: "+", FixGlyph: "*", OtherGlyph: "-", StartedGlyph: "o", PeopleGlyph: "&",
		SectionBarGlyph: "|", UnreadGlyph: "*", HighlightGlyph: ">",
	}
}

// useNerdIcons swaps every Advanced mark for its Nerd Fonts icon, named beside
// it. SectionBarGlyph is a block edge, which the icons have no match for.
func (g *GlyphSet) useNerdIcons() {
	g.WorkingGlyph = "\uF144"                                                                      // play-circle
	g.StartingGlyph = "\U000F0954"                                                                 // clock
	g.WaitingGlyph = "\U000F02D7"                                                                  // help-circle
	g.HighlightGlyph = "\U000F070B"                                                                // rhombus
	g.FinishedGlyph, g.DiffDoneGlyph = "\U000F05E0", "\U000F05E0"                                  // check-circle
	g.UnreadGlyph, g.LoaderHead = "\U000F0765", "\U000F0765"                                       // circle
	g.ErroredGlyph = "\U000F0028"                                                                  // alert-circle
	g.DeadGlyph, g.CardErrorGlyph, g.DiffErrorGlyph = "\U000F0159", "\U000F0159", "\U000F0159"     // close-circle
	g.CrossGlyph = "\U000F0156"                                                                    // close
	g.IdleGlyph = "\uF28B"                                                                         // pause-circle
	g.DiffPendingGlyph = "\U000F0766"                                                              // circle-outline
	g.LoaderTail = "\U000F09DE"                                                                    // circle-medium
	g.LoaderRest = "\U000F09DF"                                                                    // circle-small
	g.ReorderGrip = "\U000F01DD"                                                                   // drag-vertical
	g.InboxGlyph = "\U000F0369"                                                                    // message-text
	g.BranchGlyph, g.WorktreeGlyph = "\U000F062C", "\U000F062C"                                    // source-branch
	g.GroupOpenGlyph = "\U000F0140"                                                                // chevron-down
	g.GroupClosedGlyph, g.PromptGlyph, g.SelectionGlyph = "\U000F0142", "\U000F0142", "\U000F0142" // chevron-right
	g.ShellGlyph = "\uF120"                                                                        // terminal
	g.ReplyGlyph = "\U000F045A"                                                                    // reply
	g.SearchGlyph = "\U000F0349"                                                                   // magnify
	g.SettingsGlyph = "\U000F0493"                                                                 // cog
	g.NewSessionGlyph, g.NewGlyph = "\U000F0415", "\U000F0415"                                     // plus
	g.ArchiveGlyph, g.AfterTurnArchiveGlyph = "\U000F003C", "\U000F003C"                           // archive
	g.RestoreGlyph = "\U000F099B"                                                                  // restore
	g.RestartGlyph, g.RefreshGlyph = "\U000F0450", "\U000F0450"                                    // refresh
	g.ResetGlyph = "\U000F0709"                                                                    // restart
	g.DeleteGlyph = "\U000F01B4"                                                                   // delete
	g.MoveGlyph = "\U000F04E1"                                                                     // swap-horizontal
	g.ReviewGlyph = "\uEAE1"                                                                       // diff
	g.SetupGlyph, g.FixGlyph = "\U000F05B7", "\U000F05B7"                                          // wrench
	g.FeedGlyph = "\U000F046B"                                                                     // rss
	g.UpdateGlyph = "\U000F005D"                                                                   // arrow-up
	g.DownloadGlyph = "\U000F0045"                                                                 // arrow-down
	g.WarningGlyph, g.HeadsUpGlyph = "\U000F0026", "\U000F0026"                                    // alert
	g.DiffCleanGlyph = "\U000F012C"                                                                // check
	g.AfterTurnKillGlyph = "\U000F04DB"                                                            // stop
	g.TipGlyph = "\U000F0335"                                                                      // lightbulb
	g.FeatureGlyph, g.StartedGlyph = "\U000F04CE", "\U000F04CE"                                    // star
	g.OtherGlyph = "\U000F02FC"                                                                    // information
	g.PeopleGlyph = "\U000F02D1"                                                                   // heart
	g.StartupFrames = nerdStartupFrames[:]
}

func (mode GlyphMode) Effective() GlyphMode {
	if mode == "" {
		return DefaultGlyphMode
	}
	return mode
}

func (g GlyphSet) StartupFrame(phase int) string {
	return g.StartupFrames[phase%len(g.StartupFrames)]
}
