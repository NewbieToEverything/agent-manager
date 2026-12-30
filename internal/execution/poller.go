package execution

import (
	"errors"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/launch"

	"sync"
	"sync/atomic"
	"time"

	"context"

	"github.com/YoanWai/agent-manager/internal/conversation"
	"github.com/YoanWai/agent-manager/internal/git"
	"github.com/YoanWai/agent-manager/internal/hooks"

	"github.com/YoanWai/agent-manager/internal/lifecyclehook"
	"github.com/YoanWai/agent-manager/internal/notify"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/status"
	"github.com/YoanWai/agent-manager/internal/store"
	"github.com/YoanWai/agent-manager/internal/sysstat"
	"github.com/YoanWai/agent-manager/internal/tmux"
)

// Runner drives the session polling loop in its own goroutine, so status
// updates keep landing in the store even while the TUI is suspended
// inside a tmux attach. Consumers receive typed Result observations.
type Runner struct {
	store       *store.Store
	inboxOwner  sessioncmd.InboxMaintenance
	tmux        *tmux.Driver
	engine      *status.Engine
	hooks       *hooks.Manager
	gitDrv      *git.Driver
	clis        map[string]config.CLI
	transcripts map[string]transcriptTailCache
	shellTools  map[string]bool
	binaries    ToolBinaries
	interval    time.Duration
	poke        chan struct{}

	mu              sync.Mutex
	includeArchived bool
	selectedID      string
	// captureErr holds a background id-capture failure to surface on the
	// next poll, since that work no longer runs inline.
	captureErr error

	// holdMu guards held apart from mu, so a bind that waits on the database
	// under holdMu never stalls SetInput on the UI thread.
	holdMu sync.Mutex
	// held are the panes a lifecycle action is ending or relaunching, which
	// the poll leaves alone until the action is done.
	held map[string]bool
	// holdSeq counts hold starts and ends; holdChangedAt is the count at each
	// session's latest one, so a bind can see a hold that changed mid-pass.
	holdSeq       uint64
	holdChangedAt map[string]uint64

	// captureBusy guards the single in-flight id-capture goroutine.
	captureBusy atomic.Bool
	captureWait sync.WaitGroup
	running     atomic.Bool
	stopped     bool

	// notifyFn delivers one desktop notification; tests swap in a recorder.
	notifyFn func(notify.Event)
	// events receives session_state after this process's status write.
	events lifecyclehook.Emitter
	// takeFocus collects the session a clicked notification named; tests
	// swap in a stub.
	takeFocus func() (string, bool)

	// guarded by runMu: refresh state shared between the polling loop
	// and one-off refresh commands
	runMu      sync.Mutex
	paneHashes map[string]uint64
	// turnMarks is the newest turn each pane showed on the last poll.
	turnMarks map[string]turnMark
	// conversations reads which conversation a running agent is on for the
	// CLIs that report no switch themselves.
	conversations conversation.Reader
	// followFailed is the last failure following each session's
	// conversation, so a failure that keeps happening is reported once.
	followFailed map[string]string
	// quietSince is when each session's activity region last stopped
	// changing while the pane read as working; used to debounce both
	// marker-less turn ends and spinner rows that never resolve. The stuck
	// flag travels with the timer so a rule classification change restarts
	// the grace instead of inheriting the previous one.
	quietSince map[string]quietTimer
	// waitingScreens is the screen each session last derived waiting on,
	// which an acknowledgement holds idle until the screen changes.
	waitingScreens map[string]uint64
	// heartbeatAt is when this manager last tried to claim the store and
	// stamp its liveness row.
	heartbeatAt time.Time
	// leading records whether the last claim left this manager holding the
	// store, which decides who speaks for sessions no socket has claimed.
	leading bool
	tick    int
	// statsSampledAt is when machine gauges were last sampled. The gate is
	// wall clock, not pass parity: RequestRefresh pokes fire extra passes,
	// and parity would sample on nearly every poke, so the panel would
	// repaint faster than the gauges move.
	statsSampledAt time.Time
	// prevTreeCPU / prevTreeAt drive interval agent CPU: cumulative
	// CPU-seconds per pane root from the last poll, so host share uses
	// the same "over this window" idea as the computer gauge.
	prevTreeCPU map[int]float64
	prevTreeAt  time.Time
	// recaptureSeen holds the last single candidate for each launch, so a
	// transient store update cannot bind on its first appearance.
	recaptureSeen map[string]recaptureSighting
}

type recaptureSighting struct {
	agentID    string
	launchedAt time.Time
}

// quietEndGrace is how long a working pane must stay region-stable and
// rule-unmatched before the quiet-region path may mark the turn finished.
// One poll is not enough: agents pause between tools (and a fast poll
// interval would flap working/finished every few ticks).
var quietEndGrace = time.Second

// stuckEndGrace is the longer stability a rule-matched working pane needs
// before the same quiet path may settle it. A live agent animates its pane
// (spinner frames, ticking timers) within a poll or two, so a spinner row
// that sits unchanged this long belongs to a turn that died without ever
// printing its end marker.
var stuckEndGrace = 15 * time.Second

// quietTimer pairs the quiet timestamp with the rule classification it
// started under, so an unmatched-to-working flip cannot spend the previous
// classification's grace.
type quietTimer struct {
	since time.Time
	stuck bool
	// pane hashes the raw pane while stuck: pi animates below the region, a cut codex row only in colour.
	pane uint64
}

// startingGrace caps how long a session may show the launch state before the
// poll derives its real status regardless, so a tool that never paints its
// pane, or never starts a turn on its prompt, does not sit on "starting"
// forever.
const startingGrace = 30 * time.Second

// launchPromptOutstanding reports a launch that owes a turn: an agent paints
// its empty composer, which reads idle, before it takes the prompt it was
// given. A relaunched row still carries the prompts of its earlier run.
func launchPromptOutstanding(sess store.Session) bool {
	if len(sess.PendingInputs) > 0 {
		return true
	}
	return sess.AgentLaunchedAt.IsZero() && (sess.LaunchPrompt != "" || sess.LastPrompt != "")
}

// holdLaunch is the status of a launch that still owes a turn on its prompt. A
// composer at rest there means the agent has not taken the prompt yet, or that
// its turn ended between two polls; working lets the next ones settle that turn
// the way they settle any other.
func (p *Runner) holdLaunch(sess store.Session, pane, newestPrompt, derived string, sent bool) string {
	text := p.engine.Plain(sess.Tool, pane)
	// A tool that rests on finished reads so before its first turn too.
	resting, matched := p.engine.Match(sess.Tool, text)
	atRest := derived == status.Idle || (derived == status.Finished && !matched && resting == status.Finished)
	if !atRest {
		return derived
	}
	// A pane read before the prompt was typed can only show an earlier one.
	if !sent && p.sawLaunchPrompt(sess, text, newestPrompt) && !p.engine.AwaitsReply(sess.Tool, text) {
		return status.Working
	}
	return status.Starting
}

// sawLaunchPrompt reports the launch prompt above the composer, or as the
// newest one of a conversation that scrolled it away. A resumed conversation
// holds earlier prompts, so the text has to be this one's.
func (p *Runner) sawLaunchPrompt(sess store.Session, text, newestPrompt string) bool {
	if len(sess.PendingInputs) > 0 {
		return false
	}
	prompt := sess.LastPrompt
	if prompt == "" {
		prompt = launch.DeliveredPrompt(sess.LaunchPrompt)
	}
	opening := tmux.MessageOpening(prompt)
	region, _ := p.engine.ActivityRegion(sess.Tool, text)
	// Pi and Oh My Pi keep their transcript out of the region.
	if region == "" {
		region = text
	}
	return strings.Contains(region, opening) || strings.Contains(newestPrompt, opening)
}

// rowQuoteCap bounds what a row quote stores; a row shows far less, and
// a flattened message can span a whole pane.
const rowQuoteCap = 400

// quoteHistoryLines is how far above the visible pane the second capture
// reaches when a quote's anchor — the message bullet, the prompt echo —
// scrolled off the screen.
const quoteHistoryLines = 300

// managerEchoOpenings open the lines the manager itself types into a
// session — rename directives, the coordination note, an inbox envelope —
// which echo back exactly like a user prompt and must not read as one.
var managerEchoOpenings = []string{
	"Run this exact shell command once,",
	"First, run this exact shell command once,",
	"This session is already named.",
	"Other agent sessions may be running beside you",
	"[agent-manager] ",
}

// transcriptTailCache keeps one transcript's extraction keyed to its file
// stats, so an unchanged transcript is not re-read every tick.
type transcriptTailCache struct {
	path    string
	size    int64
	modTime time.Time
	prompt  string
	reply   string
}

func (p *Runner) SetInput(includeArchived bool, selectedID string) {
	p.mu.Lock()
	p.includeArchived, p.selectedID = includeArchived, selectedID
	p.mu.Unlock()
}

func (p *Runner) RequestRefresh() {
	select {
	case p.poke <- struct{}{}:
	default:
	}
}

// Run keeps the newest snapshot while its subscriber is suspended.
// The first unread error takes priority over later results.
// Cancellation is observed between steps; tmux calls already in flight finish
// first, except the deep quote capture, which ctx cuts short.
func (p *Runner) Run(ctx context.Context) <-chan Result {
	return p.run(ctx, func() Result { return p.step(ctx) })
}

func (p *Runner) run(ctx context.Context, step func() Result) <-chan Result {
	results := make(chan Result, 1)
	if !p.running.CompareAndSwap(false, true) {
		results <- Result{Err: errors.New("execution runner already started")}
		close(results)
		return results
	}
	go func() {
		defer close(results)
		defer func() { p.runMu.Lock(); p.stopped = true; p.runMu.Unlock(); p.captureWait.Wait() }()
		ticker := time.NewTicker(p.interval)
		defer ticker.Stop()
		for {
			if ctx.Err() != nil {
				return
			}
			result := step()
			if ctx.Err() != nil {
				return
			}
			select {
			case results <- result:
			default:
				select {
				case unread := <-results:
					if unread.Err != nil {
						result = unread
					} else if unread.Snapshot.DeliveryErr != nil {
						if result.Snapshot.DeliveryErr == nil {
							result.Snapshot.DeliveryErr = unread.Snapshot.DeliveryErr
						} else {
							result.Snapshot.DeliveryErr = errors.Join(unread.Snapshot.DeliveryErr, result.Snapshot.DeliveryErr)
						}
					}
				default:
				}
				// The buffer is empty now, whether this loop or the
				// subscriber took the unread result, and this loop is its
				// only sender, so the send cannot block. Racing it against
				// ctx would let cancellation drop both the unread result
				// and the newer one and close the channel empty.
				results <- result
			}
			select {
			case <-ticker.C:
			case <-p.poke:
			case <-ctx.Done():
				return
			}
		}
	}()
	return results
}

// ignoreDeletedSession drops the error a store write returns when the
// session was deleted between this pass listing it and writing to it.
// The row is gone on purpose, so there is nothing left to write and
// nothing for the user to act on; any other failure still surfaces.
func ignoreDeletedSession(err error) error {
	if errors.Is(err, store.ErrSessionGone) {
		return nil
	}
	return err
}

// storedPreview serves a session's saved pane snapshot, which is what the
// preview shows for any session with no window left to capture, however it
// lost it. It backfills from a still-live tmux window for sessions archived
// before snapshots existed.
func StoredPreview(st *store.Store, driver *tmux.Driver, sessID string) (string, error) {
	snapshot, err := st.Snapshot(sessID)
	if err != nil || snapshot != "" {
		return snapshot, err
	}
	if !driver.Exists(sessID) {
		return "", nil
	}
	pane, err := driver.CapturePane(sessID)
	if err != nil || pane == "" {
		return "", nil
	}
	if err := ignoreDeletedSession(st.SetSnapshot(sessID, pane)); err != nil {
		return "", err
	}
	return pane, nil
}

// refreshOnce polls every live session's pane, derives and stores status,
// and samples system stats. Liveness and pane pids come from one tmux
// call, the panes' text from one or two more, and every process tree from
// one ps pass with a second scoped to the pane children, so the poll cost
// stays flat as sessions are added.
// runMu serializes the loop with one-off refreshes issued as tea commands.
func (p *Runner) Step() Result { return p.step(context.Background()) }

// step is Step bounded by ctx where a call takes one.
func (p *Runner) step(ctx context.Context) Result {
	p.runMu.Lock()
	defer p.runMu.Unlock()
	if p.stopped {
		return Result{Err: errors.New("execution runner stopped")}
	}
	p.mu.Lock()
	includeArchived := p.includeArchived
	selectedID := p.selectedID
	captureErr := p.captureErr
	p.captureErr = nil
	p.mu.Unlock()
	p.holdMu.Lock()
	held := maps.Clone(p.held)
	p.holdMu.Unlock()
	if captureErr != nil {
		return Result{Err: captureErr}
	}
	// Machine gauges change slowly; sample them on wall-clock spacing so
	// poke-driven passes do not advance the cadence. The stamp is this
	// pass's start, so the poll grid lands on the spacing; the slack keeps
	// wake jitter from deferring a due sample by a whole poll. It commits
	// at the sample itself: a pass that fails earlier leaves the sample
	// due, so the retry takes it instead of skipping a fresh one.
	sampleStats := time.Since(p.statsSampledAt) >= statsSampleEvery-statsSampleSlack
	sampledAt := time.Now()
	socket := p.tmux.SocketPath()
	// Delivering a queued message needs this process, so stamp a heartbeat
	// the session tools can read to tell a sender whether anyone is home.
	// The same write claims the store for this manager's tmux server, which
	// decides who speaks for sessions no server has claimed yet. Claiming
	// every poll would be a write transaction every couple of seconds for as
	// long as the manager is open; its readers allow the stamp to age instead.
	if time.Since(p.heartbeatAt) >= store.PollerHeartbeatPeriod {
		claimed := time.Now()
		holder, err := p.store.ClaimPoller(socket, claimed)
		if err != nil {
			return Result{Err: err}
		}
		p.leading = holder == socket
		p.heartbeatAt = claimed
	}
	leading := p.leading
	if p.tick%inboxPruneEvery == 0 {
		if err := p.inboxOwner.MaintainInbox(); err != nil {
			return Result{Err: err}
		}
	}
	p.tick++

	listedAt := time.Now()
	holdGeneration := p.holdGeneration()
	sessions, err := p.store.ListSessions(includeArchived)
	if err != nil {
		return Result{Err: err}
	}

	panes, err := p.tmux.Panes()
	if err != nil {
		return Result{Err: err}
	}
	for id, pane := range panes {
		if pane.Path != "" {
			info, err := os.Stat(pane.Path)
			if err != nil || !info.IsDir() {
				pane.Path = ""
				panes[id] = pane
			}
		}
	}
	var livePIDs []int
	var liveIDs []string
	for _, sess := range sessions {
		if !sess.Archived && !held[sess.ID] && panes[sess.ID].PID > 0 {
			livePIDs = append(livePIDs, panes[sess.ID].PID)
			liveIDs = append(liveIDs, sess.ID)
		}
	}
	trees := sysstat.Trees(livePIDs)
	ncpu := sysstat.LogicalCPUs()
	memTotal, _ := sysstat.MemTotalBytes()
	now := time.Now()
	elapsed := now.Sub(p.prevTreeAt).Seconds()
	haveDelta := !p.prevTreeAt.IsZero() && elapsed > 0.05
	// Where one tmux call reads every pane, the pass reads them all ahead of
	// the rows, until a send or a delivery: that can take seconds, and a
	// capture taken before it describes the pane as it was then.
	readAhead := tmux.CapturesAsList
	var captured, histories map[string]string
	var awaiting map[string]int
	if readAhead {
		var err error
		if awaiting, err = p.store.QueuedCounts(); err != nil {
			return Result{Err: err}
		}
		captured = p.tmux.CapturePanes(liveIDs)
		histories = p.quoteHistories(ctx, sessions, captured)
	}
	nextTreeCPU := make(map[int]float64, len(livePIDs))

	preview := ""
	var proc sysstat.ProcStat
	var agents AgentStats
	var cpuSecDelta float64
	paneHashes := make(map[string]uint64, len(sessions))
	turnMarks := make(map[string]turnMark, len(sessions))
	paneLastLines := make(map[string]string, len(sessions))
	panePrompts := make(map[string]string, len(sessions))
	followFailures := make(map[string]error, len(sessions))
	var deliveryErrs []error
	var turnsEnded []string
	for i, sess := range sessions {
		if sess.Archived || held[sess.ID] {
			continue
		}
		// A session belongs to the tmux server its pane runs on. Panes on
		// another server are invisible from here, and reading that silence
		// as a dead agent is how a second manager stamps dead over sessions
		// that are alive and alerts their owner's user for every flip back.
		if sess.TmuxSocket != "" && sess.TmuxSocket != socket {
			continue
		}
		live := panes[sess.ID].PID > 0
		claimed, delivered := false, false
		// Only a pane this pass read without typing into it, or one that is
		// gone, can say the turn that asked to end has ended.
		observed := !live
		if sess.TmuxSocket == "" {
			// Sessions that predate the column are the leading manager's to
			// speak for until one of them shows a pane here to claim.
			if !live && !leading {
				continue
			}
			if live {
				if err := ignoreDeletedSession(p.store.SetTmuxSocket(sess.ID, socket)); err != nil {
					return Result{Err: err}
				}
				sessions[i].TmuxSocket = socket
				claimed = true
			}
		}
		if err := p.applyPendingRename(&sessions[i]); err != nil {
			return Result{Err: err}
		}
		if err := p.applyPendingReviewRepo(&sessions[i]); err != nil {
			return Result{Err: err}
		}
		if err := p.applyPendingReviewBase(&sessions[i]); err != nil {
			return Result{Err: err}
		}
		if err := p.applyPendingReviewScope(&sessions[i]); err != nil {
			return Result{Err: err}
		}
		newStatus := status.Dead
		if !live {
			followFailures[sess.ID] = followDuringPoll(p, &sessions[i], false, true)
		}
		if pid := panes[sess.ID].PID; pid > 0 {
			stat := trees[pid]
			if stat.OK {
				nextTreeCPU[pid] = stat.CPUSeconds
				agents.Count++
				agents.RSS += stat.RSS
				var hostCPU float64
				if delta, seen := intervalCPU(p.prevTreeCPU, pid, stat.CPUSeconds); haveDelta && seen {
					cpuSecDelta += delta
					hostCPU = sysstat.HostCPUFromDelta(delta, elapsed, ncpu)
				} else {
					hostCPU = sysstat.HostCPUPercent(stat.PCPU, ncpu)
					agents.CPU += stat.PCPU
				}
				stat.CPUPercent = hostCPU
				stat.RamPercent = sysstat.HostRAMPercent(stat.RSS, memTotal)
				if sess.ID == selectedID {
					proc = stat
				}
				if err := p.applyRelaunchedTool(&sessions[i], stat.Children); err != nil {
					return Result{Err: err}
				}
				// The rest of this pass reads its own copy of the row, so a
				// retyped session derives its status under the new tool's
				// rules this tick rather than the next one.
				sess.Tool, sess.AgentSessionID = sessions[i].Tool, sessions[i].AgentSessionID
			}
			// The pane pid is the shell; the agent runs as its child. A
			// tree of one process means the agent is gone. A failed ps
			// sample proves nothing, so it counts as alive.
			agentAlive := !stat.OK || stat.Procs > 1
			followFailures[sess.ID] = followDuringPoll(p, &sessions[i], agentAlive, false)
			// The row may have moved onto another conversation. The copy
			// taken at the start of the pass still names the previous one,
			// and the quote read next is that conversation's.
			sess = sessions[i]
			// The rules read the agent, not the flag the user set on its row.
			sess.Status = sess.AgentStatus()
			// A delivery ends in Enter and an end asked for after the turn
			// acts on the rest read here, so a row with either pending is
			// read as it is now, not as it was when the pass began.
			fresh := !readAhead || len(sess.PendingInputs) > 0 || awaiting[sess.ID] > 0 || sess.AfterTurn != ""
			pane, readable := captured[sess.ID]
			if fresh {
				current, err := p.tmux.CapturePane(sess.ID)
				pane, readable = current, err == nil
				delete(histories, sess.ID)
			}
			if readable {
				paneLastLines[sess.ID], panePrompts[sess.ID] = p.rowLines(ctx, sess, pane, panes[sess.ID].Path, histories)
				derived, err := p.derivePaneStatus(sess, pane, agentAlive, paneHashes)
				if err != nil {
					return Result{Err: err}
				}
				newStatus = derived
				if p.unseenTurn(sess, pane, panes[sess.ID].Width, derived, turnMarks) {
					newStatus = status.Working
				}
				launching := sess.Status == status.Starting && time.Since(sess.LaunchTime()) < startingGrace
				if launching && !paneBooted(pane) {
					newStatus = status.Starting
				}
				deliveryFailed := false
				sent, err := p.maybeSendPendingInputWhenReady(sess, pane, newStatus, agentAlive)
				if err != nil {
					deliveryErrs = append(deliveryErrs, err)
					observed = false
					deliveryFailed = true
				}
				if sent {
					if err == nil {
						if prompt := launch.DeliveredPrompt(sess.PendingInputs[0]); prompt != "" {
							if err := ignoreDeletedSession(p.store.SetLastPrompt(sess.ID, prompt)); err != nil {
								deliveryErrs = append(deliveryErrs, err)
							} else {
								sessions[i].LastPrompt = prompt
							}
						}
					}
					sessions[i].PendingInputs = sessions[i].PendingInputs[1:]
				}
				if launching && launchPromptOutstanding(sessions[i]) {
					newStatus = p.holdLaunch(sessions[i], pane, panePrompts[sess.ID], newStatus, sent)
				}
				if err == nil {
					observed = !sent
				}
				// Launch inputs open the conversation, so they go first; a
				// message from another agent waits its turn behind them.
				// A launch input sent this tick leaves pane and derived
				// describing the moment before it was typed, so the message
				// waits for the next capture rather than landing on a pane
				// that is already starting a turn.
				if fresh && !sent && len(sessions[i].PendingInputs) == 0 {
					delivered, err = p.maybeDeliverInbox(sess, pane, derived, agentAlive)
					if err != nil {
						deliveryErrs = append(deliveryErrs, err)
						observed = false
						deliveryFailed = true
					}
					// Typing it in starts a turn only the next capture can show.
					if delivered {
						newStatus = status.Working
						observed = false
					}
				}
				// Any real transition re-arms the finished alert and ends a flag,
				// which holds only while the agent rests.
				if newStatus != status.Idle && (sess.Flagged || sess.Acked && newStatus != status.Finished) {
					if err := ignoreDeletedSession(p.store.SetAcked(sess.ID, false)); err != nil {
						return Result{Err: err}
					}
					sessions[i].Acked, sessions[i].Flagged = false, false
				}
				if sess.ID == selectedID {
					preview = pane
				}
				if sent || delivered || deliveryFailed {
					readAhead, histories = false, nil
				}
			}
		}
		// A row claimed on this pass is written even when the status did not
		// move, because the row was anyone's until the claim: a manager that
		// cannot see this pane may have stamped it dead since this pass read
		// the list, and that stamp is corrected here rather than a poll later.
		// A delivery rewrites it too, stamping the status after the message.
		if newStatus != sess.Status || claimed || delivered {
			// The row can be claimed by the manager that can see its pane
			// between this pass listing it and reaching here, and a status
			// derived without that pane must not land on top of the claim.
			stored, changed, previous, err := p.store.UpdateStatusOnSocket(sess, newStatus, socket)
			if err != nil {
				return Result{Err: err}
			}
			if stored == "" {
				continue // the rest we observed cannot authorize this row's end
			}
			sessions[i].Status = stored
			// Managers sharing a server derive the same transition; only
			// the one whose write moved the stored status announces it.
			// A claim or a delivery can move the stored status while the
			// listed row already matches, and that move is announced too.
			if changed {
				var banner notify.Event
				triggered := false
				if newStatus != sess.Status {
					banner, triggered = p.notifyTransition(sess, newStatus, panePrompts[sess.ID], paneLastLines[sess.ID])
				}
				p.emitSessionState(sess, stored, previous, banner, triggered)
			}
		}
		// A later session's failed write ends the pass before the marks are
		// swapped in, and the next pass must not announce this turn again.
		if mark, ok := turnMarks[sess.ID]; ok {
			p.turnMarks[sess.ID] = mark
		}
		if observed {
			due, err := p.afterTurnDue(sess, newStatus)
			if err != nil {
				return Result{Err: err}
			}
			if due {
				turnsEnded = append(turnsEnded, sess.ID)
			}
		}
	}
	if preview == "" && selectedID != "" {
		for _, sess := range sessions {
			if sess.ID == selectedID && !held[sess.ID] && (sess.Archived || panes[sess.ID].PID == 0) {
				snapshot, err := StoredPreview(p.store, p.tmux, sess.ID)
				if err != nil {
					return Result{Err: err}
				}
				preview = snapshot
				break
			}
		}
	}
	p.startCaptureIfIdle(sessions, panes, holdGeneration)
	p.paneHashes = paneHashes
	p.turnMarks = turnMarks
	followWarning := p.newFollowFailure(sessions, followFailures)

	groups, err := p.store.Groups()
	if err != nil {
		return Result{Err: err}
	}
	// Counted after the delivery loop, so a message typed into a pane on
	// this pass has already dropped out of the badge.
	queued, err := p.store.QueuedCounts()
	if err != nil {
		return Result{Err: err}
	}
	profiles, err := p.store.EnvProfiles()
	if err != nil {
		return Result{Err: err}
	}
	envNames := make([]string, len(profiles))
	envKeys := make(map[string][]string, len(profiles))
	envStamps := make(map[string]string, len(profiles))
	for i, profile := range profiles {
		envNames[i] = profile.Name
		envKeys[profile.Name] = slices.Sorted(maps.Keys(profile.Vars))
		envStamps[profile.Name] = catalog.VarsStamp(profile)
	}
	names := make([]string, len(groups))
	paths := make(map[string]string, len(groups))
	worktrees := make(map[string]string, len(groups))
	bases := make(map[string]string, len(groups))
	environments := make(map[string]string, len(groups))
	archivedGroups := make(map[string]bool, len(groups))
	for i, g := range groups {
		names[i] = g.Name
		paths[g.Name] = g.Path
		if g.Worktree != "" {
			worktrees[g.Name] = g.Worktree
		}
		if g.Base != "" {
			bases[g.Name] = g.Base
		}
		if g.Environment != "" {
			environments[g.Name] = g.Environment
		}
		if g.Archived {
			archivedGroups[g.Name] = true
		}
	}

	if agents.Count > 0 {
		agents.CPU = fleetCPU(agents.CPU, cpuSecDelta, haveDelta, elapsed, ncpu)
		agents.RAM = sysstat.HostRAMPercent(agents.RSS, memTotal)
	}
	p.prevTreeCPU = nextTreeCPU
	p.prevTreeAt = now

	msg := Snapshot{
		TmuxSocket:     socket,
		LeadingManager: leading,
		Sessions:       sessions,
		ListedAt:       listedAt,
		Groups:         names,
		GroupPaths:     paths,
		GroupWorktrees: worktrees,
		GroupBases:     bases,
		GroupEnvs:      environments,
		EnvProfiles:    envNames,
		EnvKeys:        envKeys,
		EnvStamps:      envStamps,
		ArchivedGroups: archivedGroups,
		Proc:           proc,
		ProcFor:        selectedID,
		Preview:        preview,
		Agents:         agents,
		QueuedMessages: queued,
		PaneLines:      paneLastLines,
		PanePrompts:    panePrompts,
		Panes:          panes,
		TurnsEnded:     turnsEnded,
		FollowWarning:  followWarning,
		DeliveryErr:    errors.Join(deliveryErrs...),
	}
	if p.takeFocus != nil {
		if id, ok := p.takeFocus(); ok {
			msg.FocusID = id
		}
	}
	if msg.HookFailures, err = p.store.HookFailures(); err != nil {
		return Result{Err: err}
	}
	if msg.HooksConfigError, err = p.store.HooksConfigError(); err != nil {
		return Result{Err: err}
	}
	if msg.NotifyNotCarried, err = p.store.Setting(store.NotifyCommandNotCarriedKey); err != nil {
		return Result{Err: err}
	}
	if msg.NotifyFailed, err = p.store.Setting(store.NotifyCommandFailedKey); err != nil {
		return Result{Err: err}
	}
	if sampleStats {
		p.statsSampledAt = sampledAt
		msg.Snap = sysstat.Sample("/")
		msg.SnapOK = true
	}
	return Result{Snapshot: msg}
}

// afterTurnDue reports whether the archive or kill a session asked for is
// due: this pass read it at rest, and the request stamped the row working,
// so that rest came after the call. A request older than the agent now in
// the pane came from a run a restart or revive already ended, and is dropped.
func (p *Runner) afterTurnDue(sess store.Session, current string) (bool, error) {
	if sess.AfterTurn == "" {
		return false, nil
	}
	if sess.StaleAfterTurn() {
		return false, ignoreDeletedSession(p.store.ClearStaleAfterTurn(sess))
	}
	if !slices.Contains(status.Resting, current) {
		return false, nil
	}
	// A vanished pane, queued launch note or busy run can defer
	// settlement. Don't let teardown remove the report it needs.
	msg, queued, err := p.store.HeadMessage(sess.ID)
	if err != nil {
		return false, err
	}
	if queued && !msg.SubmittedAt.IsZero() {
		return p.settleSubmit(sess, msg, current, false)
	}
	// A send claimed before the stop can still record a submit. Even a
	// dead pane must wait for that verdict or expire an abandoned claim.
	if queued && !msg.ClaimedAt.IsZero() {
		return false, p.reconcileInboxClaim(sess, msg)
	}
	return true, nil
}

const (
	// inboxPruneEvery keeps the delivered-message sweep off the hot path;
	// at the default 2s interval this is roughly every ten minutes.
	inboxPruneEvery = 300
	// inboxClaimGrace is how long a claim may sit undelivered before the
	// message counts as abandoned. Claiming and pasting are two steps, and
	// nothing stops a second manager polling the same store, so a claim
	// that is milliseconds old belongs to a paste in flight; only one this
	// old belongs to a manager that died between the two.
	inboxClaimGrace = 30 * time.Second
)

// statsSampleEvery is the wall-clock spacing between machine-gauge
// samples: twice the poll interval, matching the every-other-pass cadence
// this replaced. statsSampleSlack is the wake jitter a due sample still
// fires within, so pass latency cannot defer it by a whole poll.
const (
	statsSampleEvery = 2 * config.PollInterval
	statsSampleSlack = 250 * time.Millisecond
)

// launchPromptGrace releases pending input for a session whose prompt
// scrolled out of the pane, or whose agent never drew it there.
const launchPromptGrace = 30 * time.Second

// reflowSessions drops activity-region hashes for ids and runs reflow
// while the Runner is paused (runMu held). A poll must not capture mid-
// resize against a pre-resize hash: that comparison treats reflow as
// streaming and flashes every session as working for one tick.
func (p *Runner) ReflowSessions(ids []string, reflow func()) error {
	p.runMu.Lock()
	defer p.runMu.Unlock()
	if p.stopped {
		return errors.New("execution runner stopped before UI effect")
	}
	for _, id := range ids {
		delete(p.paneHashes, id)
		delete(p.quietSince, id)
	}
	reflow()
	return nil
}

// intervalCPU is the CPU time pid spent since the last pass. A pid that
// pass skipped (held, or new) has no baseline, and its whole cumulative
// time is no interval.
// fleetCPU adds the pcpu of pids sampled for the first time to the interval
// time of the rest. The two are separate estimates, so their sum is capped.
func fleetCPU(firstSamplePCPU, intervalSeconds float64, haveDelta bool, elapsed float64, ncpu int) float64 {
	cpu := sysstat.HostCPUPercent(firstSamplePCPU, ncpu)
	if haveDelta {
		cpu = min(cpu+sysstat.HostCPUFromDelta(intervalSeconds, elapsed, ncpu), 100)
	}
	return cpu
}

func intervalCPU(prev map[int]float64, pid int, seconds float64) (float64, bool) {
	before, seen := prev[pid]
	if !seen {
		return 0, false
	}
	return max(seconds-before, 0), true
}

// HoldSessions runs a lifecycle action on ids while the poll carries on
// with every other pane. It waits out a pass in flight, so no status read
// before the action lands after it, then keeps later passes off the held
// panes until work returns.
func (p *Runner) HoldSessions(ids []string, work func()) error {
	p.runMu.Lock()
	if p.stopped {
		p.runMu.Unlock()
		return errors.New("execution runner stopped before UI effect")
	}
	for _, id := range ids {
		delete(p.paneHashes, id)
		delete(p.quietSince, id)
	}
	p.holdMu.Lock()
	if p.held == nil {
		p.held = map[string]bool{}
		p.holdChangedAt = map[string]uint64{}
	}
	p.holdSeq++
	for _, id := range ids {
		p.held[id] = true
		p.holdChangedAt[id] = p.holdSeq
	}
	p.holdMu.Unlock()
	p.runMu.Unlock()
	defer func() {
		p.holdMu.Lock()
		p.holdSeq++
		for _, id := range ids {
			delete(p.held, id)
			p.holdChangedAt[id] = p.holdSeq
		}
		p.holdMu.Unlock()
	}()
	work()
	return nil
}

const notificationsSetting = "notifications"
const notifyFinishedSetting = "notify_finished"
