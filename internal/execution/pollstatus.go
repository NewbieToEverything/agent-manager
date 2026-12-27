package execution

import (
	"time"

	"github.com/YoanWai/agent-manager/internal/hooks"

	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"

	"hash/fnv"
)

// derivePaneStatus turns one captured pane into a session status. The
// capture carries ANSI escapes for the preview; rules match against the
// stripped text. Streaming output often renders without any spinner, so
// when no rule matches but the content region above the input box changed
// since the previous poll, the session counts as working. The reverse
// transition closes marker-less turns: a session that was mid-turn whose
// region stopped changing has ended its turn even when the tool printed
// no turn_end line, so the region's last content line decides finished
// versus waiting. A matched working verdict gets the same treatment after
// a longer stability window, since a spinner row can outlive its turn
// when the turn died before printing any end marker. Finished is an
// alert: entering the session acknowledges it (acked), and the pane keeps
// deriving finished until the next turn, so acked maps it back to idle.
//
// A missing prior hash (first observation, or post-resize rebaseline)
// never invents working and never collapses finished/waiting to the tool
// default: the stored status holds until the next poll has a baseline.
//
// Waiting can be acknowledged too, for a prompt the user means to leave or
// a screen the rules misread: the acked session reads idle while the pane
// still shows the screen it was waiting on, and any change to that screen
// reads as waiting again, so a later prompt is never swallowed.
func (p *Runner) derivePaneStatus(sess store.Session, pane string, agentAlive bool, paneHashes map[string]uint64) (string, error) {
	newStatus, err := p.paneVerdict(sess, pane, agentAlive, paneHashes)
	if err != nil || newStatus != status.Waiting {
		delete(p.waitingScreens, sess.ID)
		return newStatus, err
	}
	screen := hashString(p.waitingScreen(sess.Tool, pane))
	if held, ok := p.waitingScreens[sess.ID]; ok && held == screen && sess.Acked {
		return status.Idle, nil
	}
	p.waitingScreens[sess.ID] = screen
	return newStatus, nil
}

// waitingScreen is what a waiting session asks the user: the conversation
// above the input box and the question of a dialog drawn below it. The rest
// of the pane is the tool's frame, where a status line ticks on its own.
func (p *Runner) waitingScreen(tool, pane string) string {
	text := p.engine.Plain(tool, pane)
	region, ok := p.engine.ActivityRegion(tool, text)
	if !ok {
		return text
	}
	question, _, _ := p.engine.LastMessage(tool, text)
	return p.engine.RegionContent(tool, region) + "\x00" + question
}

func (p *Runner) paneVerdict(sess store.Session, pane string, agentAlive bool, paneHashes map[string]uint64) (string, error) {
	text := p.engine.Plain(sess.Tool, pane)
	region, hasRegion := p.engine.ActivityRegion(sess.Tool, text)
	var regionHash uint64
	if hasRegion {
		regionHash = hashString(p.engine.RegionContent(sess.Tool, region))
		paneHashes[sess.ID] = regionHash
	}
	if p.clis[sess.Tool].StatusHooks != nil {
		if !agentAlive {
			// The agent died without its SessionEnd cleanup hook
			// (crash, SIGKILL); a stale file must not mask the pane.
			if err := p.hooks.Remove(sess.ID); err != nil {
				return "", err
			}
		} else if report, ok := p.hooks.Read(sess.ID); ok && report.State != hooks.Submitted {
			// A submit can be turned away by a hook, which leaves nothing
			// after it, so the pane decides until a turn event lands.
			return p.applyHookStatus(sess, text, report.State), nil
		}
	}
	newStatus, matched := p.engine.Match(sess.Tool, text)
	stuck := matched && newStatus == status.Working
	if hasRegion && (!matched || stuck) {
		if previous, seen := p.paneHashes[sess.ID]; seen {
			if previous != regionHash {
				if !matched {
					newStatus = status.Working
				}
				delete(p.quietSince, sess.ID)
			} else if turnInFlight(sess.Status) {
				if sess.Status != status.Working {
					// Already resting: re-infer finished vs waiting without
					// delay, unless the rules now read the pane as working.
					if !stuck {
						newStatus = p.engine.TurnEndedState(sess.Tool, region)
					}
				} else {
					// Mid-turn pauses (thinking, between tools) look quiet for
					// a poll or two; wait before treating that as turn end.
					grace := quietEndGrace
					var paneHash uint64
					if stuck {
						grace = stuckEndGrace
						paneHash = hashString(pane)
					}
					now := time.Now()
					timer, ok := p.quietSince[sess.ID]
					if !ok || timer.stuck != stuck || timer.pane != paneHash {
						timer = quietTimer{since: now, stuck: stuck, pane: paneHash}
						p.quietSince[sess.ID] = timer
					}
					if now.Sub(timer.since) >= grace {
						newStatus = p.engine.TurnEndedState(sess.Tool, region)
						if newStatus != status.Working {
							delete(p.quietSince, sess.ID)
						}
					} else {
						newStatus = status.Working
					}
				}
			}
		} else if turnInFlight(sess.Status) && !stuck {
			newStatus = sess.Status
		}
	} else {
		delete(p.quietSince, sess.ID)
	}
	if newStatus == status.Finished && sess.Acked {
		newStatus = status.Idle
	}
	return newStatus, nil
}

// turnMark is the newest prompt and reply a pane shows, as wrapped at its
// width.
type turnMark struct {
	sum   uint64
	width int
}

// unseenTurn reports a turn that ran between two polls: the newest prompt
// or reply changed while the session rested at both. The region as a whole
// is no signal at rest, because a tool redraws hint rows as the composer
// changes and that moves the region's top edge.
func (p *Runner) unseenTurn(sess store.Session, pane string, width int, verdict string, marks map[string]turnMark) bool {
	text := p.engine.Plain(sess.Tool, pane)
	echo, _ := p.engine.LastUserEcho(sess.Tool, text)
	if echo == "" {
		return false
	}
	prose, _, _ := p.engine.FullTurnText(sess.Tool, text)
	mark := turnMark{sum: hashString(echo + "\x00" + prose), width: width}
	marks[sess.ID] = mark
	previous, seen := p.turnMarks[sess.ID]
	return seen && previous.width == width && previous.sum != mark.sum && rested(sess.Status) && rested(verdict)
}

// rested is a status a turn leaves behind. Waiting is left out, because
// working through a dialog changes the screen without a new turn.
func rested(current string) bool {
	return current == status.Finished || current == status.Idle
}

// turnInFlight reports whether a status means a turn is running or resting
// unacknowledged. Only then can a quiet region mean the turn just ended;
// finished and waiting stay in the set so the inferred status persists
// across polls instead of collapsing to idle on the next pass.
func turnInFlight(current string) bool {
	return current == status.Working || current == status.Finished || current == status.Waiting
}

// applyHookStatus trusts the hook-reported status over pane heuristics
// for the states hooks can see. They cannot see a plain-text question,
// an interrupt banner, an error line, or work that outlives the turn that
// started it, so a matched pane verdict upgrades finished to waiting,
// errored or working (Stop fires when the main agent stops responding,
// which leaves background agents reported as finished while they run),
// and working to waiting (a dialog opens before its Notification fires). A
// working hook also reconciles to
// the pane verdict when the pane shows the turn already ended: background
// subagents write working via PreToolUse/PostToolUse but fire no Stop
// when they finish, so the file would otherwise stay pinned at working
// forever. The pane only reports finished/waiting/errored once the newest
// turn is quiet, so this never fires while the agent is still streaming.
// An errored hook yields only to waiting or working: a failed turn draws
// a summary under its error, so a finished pane would erase the failure,
// and the next prompt's UserPromptSubmit or Stop replaces it anyway.
// Esc fires no hook at all, so a turn the user cut short leaves the file at
// working, or at waiting when a dialog's Notification already fired. The
// user who pressed it has nothing left to answer, so once the pane is at
// rest that session reads idle: a waiting hook as soon as the input box is
// back, a working one when the newest turn shows the interrupt.
// An idle hook comes from SessionStart, which fires on a resume without
// knowing what the conversation ended on, so a waiting pane wins over it. A
// resting pane stays idle when the newest turn was interrupted, or while a
// launch prompt that will answer the old question is still on its way.
func (p *Runner) applyHookStatus(sess store.Session, text, hookStatus string) string {
	paneStatus, matched := p.engine.Match(sess.Tool, text)
	switch hookStatus {
	case status.Idle:
		if p.atRest(sess.Tool, text, paneStatus, matched) &&
			(p.engine.Interrupted(sess.Tool, text) || sess.Status == status.Starting && launchPromptOutstanding(sess)) {
			return status.Idle
		}
		if matched && paneStatus == status.Waiting {
			return paneStatus
		}
	case status.Finished:
		if matched && (paneStatus == status.Waiting || paneStatus == status.Errored || paneStatus == status.Working) {
			return paneStatus
		}
		if sess.Acked {
			return status.Idle
		}
	case status.Working:
		if p.atRest(sess.Tool, text, paneStatus, matched) && p.engine.Interrupted(sess.Tool, text) {
			return status.Idle
		}
		if matched && (paneStatus == status.Waiting || paneStatus == status.Finished || paneStatus == status.Errored) {
			if paneStatus == status.Finished && sess.Acked {
				return status.Idle
			}
			return paneStatus
		}
	case status.Errored:
		if matched && (paneStatus == status.Waiting || paneStatus == status.Working) {
			return paneStatus
		}
	case status.Waiting:
		if p.atRest(sess.Tool, text, paneStatus, matched) {
			return status.Idle
		}
		if matched && (paneStatus == status.Working || paneStatus == status.Errored) {
			return paneStatus
		}
	}
	return hookStatus
}

// atRest reports a pane that needs no verdict from a hook: the input box
// shows, no dialog trips a rule, and no turn runs or failed. The input box
// is what keeps a dialog no rule knows yet from reading idle.
func (p *Runner) atRest(tool, text, paneStatus string, matched bool) bool {
	if matched && (paneStatus == status.Working || paneStatus == status.Errored) {
		return false
	}
	if p.engine.InputHidden(tool, text) {
		return false
	}
	rule, ok := p.engine.RuleMatch(tool, text)
	return !ok || rule != status.Waiting
}

func hashString(s string) uint64 { h := fnv.New64a(); h.Write([]byte(s)); return h.Sum64() }
