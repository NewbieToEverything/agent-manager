package status

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// TypingHold reports why text typed into this pane now would land somewhere
// it is not read as a message: Working while the tool is mid-turn or has not
// drawn its input line, and Waiting while its own rules see a dialog, which
// typed text would answer rather than be read by. An empty string means the
// pane rests at a prompt that reads what it is handed, which includes a
// question the agent left on screen: that trips no rule. Only those two rule
// states hold, since a tool whose rules also classify resting frames (pi
// marks a resumed session idle) would otherwise never take anything again.
// A tool that names its input box also waits while that box is gone, which
// is how a dialog its rules do not know yet shows.
func (e *Engine) TypingHold(tool, pane string) string {
	state, matched := e.RuleMatch(tool, pane)
	// A dialog may replace the input line entirely. Its specific waiting
	// signal is more useful than the generic missing-input working hold.
	if matched && state == Waiting {
		return Waiting
	}
	if _, ready := e.ActivityRegion(tool, pane); !ready {
		return Working
	}
	if e.InputHidden(tool, pane) {
		return Waiting
	}
	if !matched {
		if e.tools[tool].footerBusy(pane) {
			return Working
		}
		return ""
	}
	if state != Working && state != Waiting {
		return ""
	}
	// A turn that died leaves its working marker behind; Match reads that
	// pane as errored, and the resting prompt below it takes text again.
	if state == Working && e.tools[tool].turnDied(pane) {
		return ""
	}
	return state
}

// isBusy reports whether the newest turn is still running work that
// outlives it. Background agents keep going after the turn that spawned
// them ends, and the line saying so carries the same shape as a turn-end
// summary, so turnState would otherwise read the turn as over while the
// session is still busy. A turn that ended below the busy line proves that
// work drained, and so does a busy_done line for every unit it counts: the
// turn a unit's report wakes can end before the unit does, and then nothing
// newer than its end line follows. Transient banners under it say nothing
// either way. Without turn_end there is no later turn to read, so the line
// stands until the tool stops drawing it.
func (tr toolRules) isBusy(pane string) bool {
	if tr.busyLine == nil {
		return false
	}
	region, ok := tr.activityRegion(pane)
	if !ok {
		return false
	}
	lines := strings.Split(region, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		counts := tr.busyLine.FindStringSubmatch(unwrapped(lines, i))
		if counts == nil {
			continue
		}
		if tr.turnEnd != nil && tr.lastTurnEndIndex(lines) > i {
			return false
		}
		return !tr.drained(counts[1:], lines[i+1:])
	}
	return false
}

// drained reports whether the units a busy line counts have each printed
// their busy_done line below it. A busy line that counts nothing never
// drains this way.
func (tr toolRules) drained(counts, below []string) bool {
	if tr.busyDone == nil {
		return false
	}
	pending := 0
	for _, count := range counts {
		n, _ := strconv.Atoi(count) // a group that took no part counts 0
		pending += n
	}
	if pending == 0 {
		return false
	}
	for _, line := range below {
		if tr.busyDone.MatchString(line) {
			pending--
		}
	}
	return pending <= 0
}

// matchScope narrows rule matching to the current turn: the text after
// the newest turn_end marker in the content region. Completed turns can
// quote spinner lines or dialog text verbatim (any session working on
// terminal tooling will), and whole-pane matching would read those
// echoes as live signals. Dialogs that replace the input box match in full.
// With an input box but no marker, matching stays in the content region so
// typed input cannot masquerade as a status signal.
func (tr toolRules) matchScope(pane string) string {
	if tr.turnEnd == nil {
		return pane
	}
	region, ok := tr.activityRegion(pane)
	if !ok {
		return pane
	}
	cutoffTail := pane[len(region):]
	hasWaitingFooter := tr.hasWaitingFooter(cutoffTail)
	lines := strings.Split(tr.withoutComposerRule(region, cutoffTail), "\n")
	if lastEnd := tr.lastTurnEndIndex(lines); lastEnd >= 0 {
		scope := tr.withoutInputRows(lines[lastEnd+1:])
		// 0.179 heads the completed turn's final reply with its summary,
		// so the reply below the marker belongs to the closed turn rather
		// than a new one; matching resumes at the next prompt echo.
		if tr.turnEndHeadsReply(lines, lastEnd) {
			if prompt := tr.inputRowAfter(lines, lastEnd); prompt >= 0 {
				scope = tr.withoutInputRows(lines[prompt:])
			} else {
				scope = ""
			}
		}
		if hasWaitingFooter {
			return scope + cutoffTail
		}
		return scope
	}
	// Some selection dialogs reuse the prompt marker as their first option.
	// Keep treating ordinary typed input as outside the match scope, but include
	// the full pane when a separate waiting signal appears below that marker.
	// Codex overlays render such a footer, and claude's question dialog names
	// it in dialog_footer; the selected option line alone is indistinguishable
	// from a numbered draft and must not expand the scope.
	if hasWaitingFooter {
		return pane
	}
	return tr.withoutInputRows(lines)
}

// withoutInputRows joins region rows, dropping the messages the user
// already sent. The tool replays them above its composer wearing the same
// marker, so a numbered list they typed is otherwise indistinguishable
// from a dialog's selected option, and text they quoted from another pane
// reads as that pane's live signal. A replayed message runs from its
// marker row until a row opens a block of its own.
func (tr toolRules) withoutInputRows(lines []string) string {
	kept := make([]string, 0, len(lines))
	sent := false
	for _, line := range lines {
		if tr.inputRow(line) {
			sent = true
			continue
		}
		if sent && wrapsAbove(line) {
			continue
		}
		sent = false
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// wrapsAbove reports whether a row belongs to the block above it rather
// than starting one: tools indent what wraps and leave the blank rows
// between blocks empty.
// unwrapped joins row i with the indented rows a narrow pane wraps it onto,
// since a busy line's telling words sit at its end.
func unwrapped(lines []string, i int) string {
	row := strings.TrimRight(lines[i], " \t")
	for _, next := range lines[i+1:] {
		body := strings.TrimSpace(next)
		if body == "" || !wrapsAbove(next) {
			break
		}
		row += " " + body
	}
	return row
}

func wrapsAbove(row string) bool {
	body := strings.TrimLeftFunc(row, unicode.IsSpace)
	return body == "" || len(body) < len(row)
}

// turnDied reports a working signal the tool no longer backs: it paints a
// busy_footer for as long as a turn runs, and the footer has gone back to
// its resting form while the working marker is still on screen.
func (tr toolRules) turnDied(pane string) bool {
	footer, ok := tr.footer(pane)
	return ok && !tr.busyFooter.MatchString(footer)
}

// footerBusy reports a turn the tool's footer says is running.
func (tr toolRules) footerBusy(pane string) bool {
	footer, ok := tr.footer(pane)
	return ok && tr.busyFooter.MatchString(footer)
}

// footer is what the tool draws below its cutoff row, for a tool whose
// footer tells a running turn apart from a resting one.
func (tr toolRules) footer(pane string) (string, bool) {
	if tr.busyFooter == nil {
		return "", false
	}
	region, ok := tr.activityRegion(pane)
	if !ok {
		return "", false
	}
	return footerBelow(pane[len(region):])
}

func footerBelow(cutoffTail string) (string, bool) {
	lineEnd := strings.IndexByte(cutoffTail, '\n')
	if lineEnd < 0 {
		return "", false
	}
	return cutoffTail[lineEnd+1:], true
}

func (tr toolRules) hasWaitingFooter(cutoffTail string) bool {
	if tr.dialogOpen(cutoffTail) {
		return true
	}
	footer, ok := footerBelow(cutoffTail)
	if !ok {
		return false
	}
	for _, r := range tr.rules {
		if r.state == Waiting && r.re.MatchString(footer) {
			return true
		}
	}
	return false
}

// composerRule reports whether line is only the horizontal rule a composer
// draws above its input row.
func composerRule(line string) bool {
	trimmed := strings.TrimSpace(line)
	return trimmed != "" && strings.Trim(trimmed, "─") == ""
}

// composerFramed reports whether the input row opening cutoffTail is closed
// by a horizontal rule, the way Codex 0.179 frames its composer. A draft
// wraps onto indented rows, with blank rows before the closing rule.
func composerFramed(cutoffTail string) bool {
	lines := strings.Split(cutoffTail, "\n")
	for _, line := range lines[1:] {
		if wrapsAbove(line) {
			continue
		}
		return composerRule(line)
	}
	return false
}

// withoutComposerRule drops a bare horizontal rule between the content and
// the input row when it frames the composer. Codex 0.179 frames its composer
// with rules while its turn_end accepts a bare rule; left in the activity
// region, the top border would read as the newest turn_end and cut the active
// status row above it out of the match scope and turn-state check. A rule
// directly above the input row is the top border; the matching bottom border
// below the input row distinguishes it from an older bare-rule turn_end.
func (tr toolRules) withoutComposerRule(region, cutoffTail string) string {
	if !strings.HasSuffix(region, "\n") {
		return region
	}
	lines := strings.Split(region[:len(region)-1], "\n")
	end := len(lines)
	for end > 0 && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	if end == 0 || !composerRule(lines[end-1]) || !tr.turnEnd.MatchString(strings.TrimSpace(lines[end-1])) {
		return region
	}
	if !composerFramed(cutoffTail) {
		return region
	}
	offset := 0
	for _, line := range lines[:end-1] {
		offset += len(line) + 1
	}
	return region[:offset]
}

// turnEndHeadsReply reports whether the turn_end marker at end introduces
// the completed turn's final reply: it is also chrome (the 0.179 summary
// header above the reply) and content below it opens on message_start
// before any prompt row. Older layouts keep the summary below the reply it
// closes, and markers there are not chrome.
func (tr toolRules) turnEndHeadsReply(lines []string, end int) bool {
	if tr.messageStart == nil || tr.chromeLine == nil {
		return false
	}
	reply := lines[end+1:]
	if state, ok, row := tr.matchRuleWithRow(reply); ok && state == Working {
		message := -1
		for i := 0; i < row; i++ {
			if tr.messageStart.MatchString(strings.TrimRight(reply[i], " \t")) {
				message = i
			}
		}
		if message < 0 || !wrapsAbove(reply[row]) {
			return false
		}
	}
	marker := strings.TrimRight(lines[end], " \t")
	if composerRule(marker) || !tr.chromeLine.MatchString(marker) {
		return false
	}
	for i, raw := range lines[end+1:] {
		line := strings.TrimRight(raw, " \t")
		if strings.TrimSpace(line) == "" || tr.chromeLine.MatchString(line) {
			continue
		}
		if tr.inputRow(line) {
			return false
		}
		if tr.messageStart.MatchString(line) {
			return true
		}
		if tr.turnQuestion != nil {
			question := tr.turnQuestion.FindStringIndex(strings.Join(lines[end+1+i:], "\n"))
			return question != nil && question[0] == 0
		}
		return false
	}
	return false
}

// matchRuleWithRow applies matchRules' priority and returns the winning row.
func (tr toolRules) matchRuleWithRow(lines []string) (string, bool, int) {
	scope := strings.Join(lines, "\n")
	for i, rule := range tr.rules {
		loc := rule.re.FindStringIndex(scope)
		if loc == nil {
			continue
		}
		if rule.state == Working {
			for _, later := range tr.rules[i+1:] {
				if later.state != Waiting {
					continue
				}
				laterLoc := later.re.FindStringIndex(scope)
				if laterLoc != nil {
					return Waiting, true, strings.Count(scope[:laterLoc[0]], "\n")
				}
			}
		}
		return rule.state, true, strings.Count(scope[:loc[0]], "\n")
	}
	return "", false, -1
}

// inputRowAfter returns the first prompt row below end, or -1 when none.
func (tr toolRules) inputRowAfter(lines []string, end int) int {
	for i := end + 1; i < len(lines); i++ {
		if tr.inputRow(lines[i]) {
			return i
		}
	}
	return -1
}

// lastTurnEndIndex finds the newest turn_end marker line, -1 when absent.
func (tr toolRules) lastTurnEndIndex(lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if tr.turnEnd.MatchString(strings.TrimRight(lines[i], " \t")) {
			return i
		}
	}
	return -1
}

func (tr toolRules) activityRegion(pane string) (string, bool) {
	if tr.activityCutoff == nil {
		return "", false
	}
	locs := tr.activityCutoff.FindAllStringIndex(pane, -1)
	if len(locs) == 0 {
		return "", false
	}
	return pane[:locs[len(locs)-1][0]], true
}

// turnState inspects the newest turn in the content region. When nothing
// but chrome (blanks, separators) and trailing notes (recap blocks) sits
// below the last turn_end marker, the turn just ended: finished, or
// waiting when the content line above the marker carries a question mark
// (the agent asked something in plain text). A blocked_line as the last
// content (e.g. an interrupt banner) also waits on the user. Anchoring on
// the newest marker means markers from older turns, still visible higher
// in the pane, can never retrigger.
func (tr toolRules) turnState(pane string) (string, bool) {
	if tr.turnEnd == nil {
		return "", false
	}
	region, ok := tr.activityRegion(pane)
	if !ok {
		return "", false
	}
	lines := strings.Split(tr.withoutComposerRule(region, pane[len(region):]), "\n")
	last := lastContentIndex(lines, len(lines)-1, tr.chromeLine)
	lastEnd := tr.lastTurnEndIndex(lines)
	if last < 0 {
		if lastEnd >= 0 && !composerRule(strings.TrimSpace(lines[lastEnd])) {
			return Finished, true
		}
		return "", false
	}
	if tr.blockedLine != nil && tr.blockedLine.MatchString(lines[last]) {
		return Waiting, true
	}

	if lastEnd < 0 {
		return "", false
	}
	if tr.turnEndHeadsReply(lines, lastEnd) {
		if tr.inputRowAfter(lines, lastEnd) >= 0 {
			return "", false
		}
		if tr.turnQuestion != nil && tr.turnQuestion.MatchString(strings.Join(lines[lastEnd+1:], "\n")) {
			return Waiting, true
		}
		if strings.Contains(lines[last], "?") {
			return Waiting, true
		}
		return Finished, true
	}
	if !tr.turnIsNewest(lines[lastEnd+1:]) {
		return "", false
	}
	if tr.turnQuestion != nil {
		start := tr.lastEchoIndex(lines) + 1
		if start < lastEnd && tr.turnQuestion.MatchString(strings.Join(lines[start:lastEnd], "\n")) {
			return Waiting, true
		}
	}
	question := lastContentIndex(lines, lastEnd-1, nil)
	if question >= 0 && strings.Contains(lines[question], "?") {
		return Waiting, true
	}
	return Finished, true
}

// Interrupted reports whether the user cut the newest turn short: a
// blocked_line row sits below the newest prompt the tool echoed. A hook
// cannot see it, since Esc fires no event.
func (e *Engine) Interrupted(tool, pane string) bool {
	tr, ok := e.tools[tool]
	if !ok || tr.blockedLine == nil {
		return false
	}
	region, ok := tr.activityRegion(pane)
	if !ok {
		return false
	}
	lines := strings.Split(region, "\n")
	for _, line := range lines[tr.lastEchoIndex(lines)+1:] {
		if tr.blockedLine.MatchString(line) {
			return true
		}
	}
	return false
}

// TurnEndedState infers the resting status of a turn that closed without
// a turn_end marker: the poller calls it when a region that was working
// stops changing and no rule matches. A question mark on the last content
// line means the agent asked something in plain text and waits on the
// answer; anything else counts as finished.
func (e *Engine) TurnEndedState(tool, region string) string {
	tr, ok := e.tools[tool]
	if !ok {
		return Finished
	}
	lines := strings.Split(region, "\n")
	last := lastContentIndex(lines, len(lines)-1, tr.chromeLine)
	if tr.turnQuestion != nil {
		start := tr.lastEchoIndex(lines) + 1
		lastEnd := -1
		if tr.turnEnd != nil {
			lastEnd = tr.lastTurnEndIndex(lines)
		}
		if last >= 0 && last > lastEnd && lastEnd+1 > start {
			start = lastEnd + 1
		}
		if start < len(lines) && tr.turnQuestion.MatchString(strings.Join(lines[start:], "\n")) {
			return Waiting
		}
	}
	if last >= 0 && strings.Contains(lines[last], "?") {
		return Waiting
	}
	return Finished
}

// turnIsNewest reports whether the lines below a turn_end marker hold no
// real content: only blanks, chrome, and trailing note blocks. Any other
// content means a newer turn is already producing output.
func (tr toolRules) turnIsNewest(after []string) bool {
	return tr.settledBelow(after, false)
}

// limitIsNewest is turnIsNewest plus the first turn-end summary below the
// banner, which closed the limited turn. A second summary is a newer turn.
func (tr toolRules) limitIsNewest(after []string) bool {
	return tr.settledBelow(after, true)
}

func (tr toolRules) settledBelow(after []string, skipTurnEnd bool) bool {
	inNote := false
	for _, line := range after {
		trimmed := strings.TrimRight(line, " \t")
		if strings.TrimSpace(trimmed) == "" {
			continue
		}
		if tr.chromeLine != nil && tr.chromeLine.MatchString(trimmed) {
			continue
		}
		if skipTurnEnd && tr.turnEnd != nil && tr.turnEnd.MatchString(trimmed) {
			skipTurnEnd = false
			continue
		}
		if tr.trailingNote != nil && tr.trailingNote.MatchString(strings.TrimLeft(trimmed, " \t")) {
			inNote = true
			continue
		}
		// A note's own rows are indented or hang off a └; any other is newer.
		if inNote && (wrapsAbove(trimmed) || strings.HasPrefix(trimmed, "└")) {
			continue
		}
		return false
	}
	return true
}

// lastContentIndex walks upward from start to the nearest line that is
// neither blank nor chrome (separators, input-box borders).
func lastContentIndex(lines []string, start int, chrome *regexp.Regexp) int {
	for i := start; i >= 0; i-- {
		if strings.TrimSpace(lines[i]) == "" {
			continue
		}
		if chrome != nil && chrome.MatchString(strings.TrimRight(lines[i], " \t")) {
			continue
		}
		return i
	}
	return -1
}
