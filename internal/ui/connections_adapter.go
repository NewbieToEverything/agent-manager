package ui

import (
	"slices"
	"strings"

	"github.com/YoanWai/agent-manager/internal/catalog"
	"github.com/YoanWai/agent-manager/internal/config"
	"github.com/YoanWai/agent-manager/internal/remote"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/YoanWai/agent-manager/internal/store"
	uiconnections "github.com/YoanWai/agent-manager/internal/ui/connections"
	uilink "github.com/YoanWai/agent-manager/internal/ui/connections/link"
	uidialogs "github.com/YoanWai/agent-manager/internal/ui/dialogs"
	uieffects "github.com/YoanWai/agent-manager/internal/ui/effects"
	uiframe "github.com/YoanWai/agent-manager/internal/ui/frame"
	"github.com/YoanWai/agent-manager/internal/ui/presentation"
	uiquick "github.com/YoanWai/agent-manager/internal/ui/quick"
	uirail "github.com/YoanWai/agent-manager/internal/ui/rail"
	uisession "github.com/YoanWai/agent-manager/internal/ui/session"
	uilifecycle "github.com/YoanWai/agent-manager/internal/ui/session/lifecycle"
	"github.com/YoanWai/agent-manager/internal/ui/spawn"
	uilaunch "github.com/YoanWai/agent-manager/internal/ui/spawn/launch"
	uitheme "github.com/YoanWai/agent-manager/internal/ui/theme"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// connectionIntent runs a rail intent aimed at a connection or one of its
// rows, and reports whether it took it. Everything else stays with the
// local handlers; New Session and quick prompt mode open as usual and
// find their remote target when they submit.
func (m *Model) connectionIntent(intent uirail.Intent) (tea.Cmd, bool) {
	if intent.Kind == uirail.NewConnection {
		m.openConnectionDialog(remote.Connection{})
		return nil, true
	}
	if !intent.Target.Remote() {
		return nil, false
	}
	switch intent.Kind {
	case uirail.Quit, uirail.OpenSettings, uirail.Resize, uirail.OpenMessages, uirail.OpenHelp, uirail.Prompt, uirail.NewSession, uirail.CopyValue:
		return nil, false
	}
	row, ok := m.ssh.Row(intent.Target)
	if !ok {
		return nil, true
	}
	if row.Kind == uiconnections.ConnectionRow {
		switch intent.Kind {
		case uirail.RenameAction:
			conn, _ := m.ssh.Connection(row.Host)
			m.openConnectionDialog(conn)
			return nil, true
		case uirail.Delete:
			m.confirmRemoveConnection(row.Host)
			return nil, true
		case uirail.MoveToGroup:
			m.reportErr(row.Host + " is a connection, not a group to move")
			return nil, true
		}
	}
	if intent.Kind == uirail.NewGroup {
		m.openGroupForm()
		return nil, true
	}
	if intent.Kind == uirail.RenameAction {
		m.openRemoteRename(row)
		return nil, true
	}
	if intent.Kind == uirail.NewTerminal {
		group := row.Group
		return m.queueRemote(newTerminalCall(row.Host, group)), true
	}
	if row.Kind == uiconnections.GroupRow && intent.Kind == uirail.Delete {
		return m.confirmRemoteGroupDelete(row), true
	}
	if row.Kind == uiconnections.SessionRow {
		call := uiconnections.SessionCall(row, intent.Kind, m.listKeyHint)
		if cmd, ok := m.remoteSessionIntent(row, call); ok {
			return cmd, true
		}
	}
	if action, refused := uiconnections.Refusals[intent.Kind]; refused {
		m.reportErr(uirail.RemoteRefusal(action))
	}
	return nil, true
}

// remoteSessionIntent runs the call a remote session row took: an attach, a
// lifecycle call its confirm asks about first, or a refusal it names.
func (m *Model) remoteSessionIntent(row uiconnections.Row, call uiconnections.Call) (tea.Cmd, bool) {
	if !call.Answered {
		return nil, false
	}
	if call.Refusal != "" {
		m.reportErr(call.Refusal)
		return nil, true
	}
	if call.Op == uiconnections.OpAttach {
		return m.attachRemote(row), true
	}
	if call.Op == uiconnections.OpMove {
		m.openRemoteMove(row)
		return nil, true
	}
	if call.Op == uiconnections.OpNone {
		return nil, true
	}
	request := remoteCall(row.Host, row.Ref, row.Name)
	request.Op = remoteOp[call.Op]
	request.Dead = call.Dead
	if m.remoteAnyInFlight(request) {
		return nil, true
	}
	return m.confirmRemote(request, call, row.Terminals), true
}

// remotePendingAction is the row word each remote lifecycle call shows
// while it is on its way to the host.
var remotePendingAction = map[uilink.Op]uilifecycle.Action{
	uilink.Kill:          uilifecycle.Kill,
	uilink.CloseTerminal: uilifecycle.Kill,
	uilink.Revive:        uilifecycle.Revive,
	uilink.Archive:       uilifecycle.Archive,
	uilink.Restore:       uilifecycle.Restore,
	uilink.Delete:        uilifecycle.Remove,
	uilink.DeleteGroup:   uilifecycle.Remove,
}

// remoteLifecycleTargets are the session ids a remote call acts on: a group
// delete's confirmed members, an agent's delete with its nested terminals,
// or the one row of any other call.
func (m *Model) remoteLifecycleTargets(call uilink.Call) []string {
	switch call.Op {
	case uilink.DeleteGroup:
		return call.Sessions
	case uilink.Delete:
		return append([]string{call.Ref.ID}, m.ssh.Nested(call.Host, call.Ref.ID)...)
	}
	return []string{call.Ref.ID}
}

// remoteAdmissionIDs are the rows that must be idle before a remote call
// queues: its targets, and for a kill or revive the nested terminals too.
func (m *Model) remoteAdmissionIDs(call uilink.Call) []string {
	ids := m.remoteLifecycleTargets(call)
	if call.Op == uilink.Kill || call.Op == uilink.Revive {
		ids = append(ids, m.ssh.Nested(call.Host, call.Ref.ID)...)
	}
	return ids
}

// remoteLifecycleJobs are the lifecycle calls queued or running on the
// remote lane.
func (m *Model) remoteLifecycleJobs() []uilink.Call {
	var calls []uilink.Call
	for _, job := range append([]*uieffects.Job{m.effects.Remote.Active}, m.effects.Remote.Pending...) {
		if job == nil {
			continue
		}
		if call := job.Request.(uilink.Call); remotePendingAction[call.Op] != "" {
			calls = append(calls, call)
		}
	}
	return calls
}

// remoteLifecycleInFlight finds a lifecycle call queued or running for the
// session id on host.
func (m *Model) remoteLifecycleInFlight(host, id string) (uilifecycle.Action, bool) {
	for _, call := range m.remoteLifecycleJobs() {
		if call.Host == host && slices.Contains(m.remoteLifecycleTargets(call), id) {
			return remotePendingAction[call.Op], true
		}
	}
	return "", false
}

// remoteAnyInFlight reports whether a queued or running lifecycle call on
// host covers any of ids, counting the rows each call waits on, so a kill
// and a close of one of its agent's terminals refuse each other.
func (m *Model) remoteAnyInFlight(request uilink.Call) bool {
	ids := m.remoteAdmissionIDs(request)
	for _, call := range m.remoteLifecycleJobs() {
		if call.Host != request.Host {
			continue
		}
		busy := m.remoteAdmissionIDs(call)
		if slices.ContainsFunc(ids, func(id string) bool { return slices.Contains(busy, id) }) {
			return true
		}
		if request.Op == uilink.DeleteGroup && call.Op == uilink.DeleteGroup &&
			(uilifecycle.InSubtree(request.Name, call.Name) || uilifecycle.InSubtree(call.Name, request.Name)) {
			return true
		}
	}
	return false
}

// openRemoteRename types a remote agent's, terminal's or group's new name
// into its row, as r does here; an offline host refuses first.
func (m *Model) openRemoteRename(row uiconnections.Row) {
	if refusal, offline := m.ssh.Offline(row.Host); offline {
		m.reportErr(refusal)
		return
	}
	m.gens.dialog++
	call := remoteCall(row.Host, row.Ref, row.Name)
	call.Op, call.ComposerGen = uilink.Rename, int(m.gens.dialog)
	rename := uidialogs.RenameRemote(row.Host, row.Ref.ID, row.Name)
	if row.Kind == uiconnections.GroupRow {
		call.Op, call.Name = uilink.RenameGroup, row.Group
		rename = uidialogs.RenameRemoteGroup(row.Host, row.Group)
	}
	m.push(uidialogs.NewRenameSurface(remoteRenameRoot{m, call}, rename))
	m.clearErr()
}

// remoteOp is the call a remote row's lifecycle op makes.
var remoteOp = map[uiconnections.Op]uilink.Op{
	uiconnections.OpKill:          uilink.Kill,
	uiconnections.OpCloseTerminal: uilink.CloseTerminal,
	uiconnections.OpRevive:        uilink.Revive,
	uiconnections.OpArchive:       uilink.Archive,
	uiconnections.OpRestore:       uilink.Restore,
	uiconnections.OpDelete:        uilink.Delete,
}

// confirmRemote asks before a lifecycle call goes to the host; an offline
// host refuses before the question. A delete there takes the terminals under
// the agent, and names them as a local delete does.
func (m *Model) confirmRemote(request uilink.Call, call uiconnections.Call, terminals int) tea.Cmd {
	if refusal, offline := m.ssh.Offline(request.Host); offline {
		m.reportErr(refusal)
		return nil
	}
	subject := presentation.EscapeControlsInline(request.Name + " on " + request.Host)
	label := call.Verb + " " + subject + "?" + call.Consequence
	if call.Op == uiconnections.OpDelete {
		label = uisession.FollowConfirmLabel(call.Verb, subject, terminals, "kills its tmux session there.", "kills their tmux sessions there.")
	}
	m.openConfirm(confirmTarget{
		prompt: uidialogs.Confirm{Action: call.Action, Label: label},
		remote: &request,
	})
	return nil
}

// confirmRemoteGroupDelete asks before a group goes on its host with every
// session in it, counted from the snapshot the question shows; their ids go
// with the call, so the host refuses if that snapshot was stale. The
// archived view deletes only a group's archived rows, which the host has no
// call for.
func (m *Model) confirmRemoteGroupDelete(row uiconnections.Row) tea.Cmd {
	if m.rail.ShowArchived() {
		m.reportErr(uirail.RemoteRefusal("deleting a group from the archive"))
		return nil
	}
	if refusal, offline := m.ssh.Offline(row.Host); offline {
		m.reportErr(refusal)
		return nil
	}
	subgroups, sessions := m.ssh.Subtree(row.Host, row.Group)
	request := uilink.Call{Op: uilink.DeleteGroup, Host: row.Host, Name: row.Group, Sessions: sessions}
	if m.remoteAnyInFlight(request) {
		return nil
	}
	m.openConfirm(confirmTarget{
		prompt: uidialogs.Confirm{Action: uidialogs.ConfirmDelete, Group: true,
			Label: uisession.GroupDeleteLabel(presentation.EscapeControlsInline(row.Group+" on "+row.Host), subgroups, len(sessions), "kills their tmux sessions there.")},
		remote: &request,
	})
	return nil
}

// openRemoteMove opens the move card on a remote agent with the groups of
// its own host, since a move never crosses machines. The host refuses an
// archived group, so the card leaves those out but the agent's own, where
// enter leaves it in place as it does here.
func (m *Model) openRemoteMove(row uiconnections.Row) {
	if refusal, offline := m.ssh.Offline(row.Host); offline {
		m.reportErr(refusal)
		return
	}
	host, _ := m.ssh.Host(row.Host)
	var groups []string
	archived := map[string]bool{}
	for _, group := range host.Groups {
		groups = append(groups, group.Path)
		archived[group.Path] = group.Archived
	}
	hidden := func(path string) bool {
		return store.EffectivelyArchived(archived, path) && !uirail.InGroupSubtree(row.Group, path)
	}
	options, index := spawn.Options(groups, nil, hidden, row.Group)
	m.gens.dialog++
	m.push(uidialogs.NewMoveSurface(remoteMoveRoot{moveRoot{m}, row}, uidialogs.MoveSession(row.Ref.ID), spawn.Picker{Groups: options, GroupIndex: index}, m.prefs.glyphMode))
	m.clearErr()
}

// remoteMoveRoot is the root as the move card on a remote agent reaches it:
// the pick goes to the host, and the card closes as it does.
type remoteMoveRoot struct {
	moveRoot
	row uiconnections.Row
}

func (r remoteMoveRoot) PlaceMove(_ uidialogs.Move, picker *spawn.Picker) tea.Cmd {
	r.Pop()
	group := picker.GroupPath()
	current := r.row.Group
	if now, ok := r.ssh.Row(uirail.Selection{Kind: uirail.SessionRow, SessionID: r.row.Ref.ID, Host: r.row.Host}); ok {
		current = now.Group
	}
	if group == current {
		return nil
	}
	request := remoteCall(r.row.Host, r.row.Ref, r.row.Name)
	request.Op, request.Group = uilink.Move, group
	return r.queueRemote(request)
}

// queueRemote puts a call on the remote lane, unless the host's last
// refresh could not reach it.
func (m *Model) queueRemote(request uilink.Call) tea.Cmd {
	if refusal, offline := m.ssh.Offline(request.Host); offline {
		m.reportErr(refusal)
		return nil
	}
	if refusal, repeated := m.remoteRepeat(request); repeated {
		m.reportErr(refusal)
		return nil
	}
	if _, lifecycle := remotePendingAction[request.Op]; lifecycle {
		if m.remoteAnyInFlight(request) {
			return nil
		}
	}
	m.clearErr()
	m.enqueueEffect(request, 0, false)
	m.rebuildRows()
	if request.FromQuick() {
		m.acceptQuick(request.Submission)
	}
	return tea.Batch(m.nextEffectCmd(), m.startStartupTick())
}

// remoteRepeat refuses a second enter on a New Session form or a name field
// whose spawn or rename is still on its way to the host, as the local lane
// refuses one. Quick bar prompts and spawns queue instead.
func (m *Model) remoteRepeat(request uilink.Call) (string, bool) {
	refusal, guarded := map[uilink.Op]string{
		uilink.Spawn:       "this spawn is already in progress",
		uilink.Rename:      "this rename is already on its way",
		uilink.RenameGroup: "this rename is already on its way",
	}[request.Op]
	if !guarded || request.FromQuick() {
		return "", false
	}
	for _, job := range append([]*uieffects.Job{m.effects.Remote.Active}, m.effects.Remote.Pending...) {
		if job == nil {
			continue
		}
		if pending, ok := job.Request.(uilink.Call); ok && pending.Op == request.Op && !pending.FromQuick() && pending.ComposerGen == request.ComposerGen {
			return refusal, true
		}
	}
	return "", false
}

func (m *Model) confirmRemoveConnection(name string) {
	m.openConfirm(confirmTarget{
		prompt:     uidialogs.Confirm{Action: uidialogs.ConfirmRemoveConnection, Label: "remove connection " + name + "? Its sessions keep running on the host."},
		connection: name,
	})
}

// removeConnection is the confirmed removal; the connection's rows leave
// with it, and the host is never told.
func (m *Model) removeConnection(name string) {
	m.clearErr()
	m.enqueueEffect(uilink.SaveRequest{Op: uilink.SaveRemove, Name: name}, 0, false)
}

// attachRemote opens an SSH attach to the row's tmux session in this
// terminal; focus does the same, since a remote pane cannot be embedded.
func (m *Model) attachRemote(row uiconnections.Row) tea.Cmd {
	if refusal, offline := m.ssh.Offline(row.Host); offline {
		m.reportErr(refusal)
		return nil
	}
	return m.ssh.Attach(row)
}

// remoteQuickFacts aims the quick bar's target row at a connection: a
// remote session it answers, or the connection or remote group it spawns
// into, with the worktree left to the host until picked.
func (m *Model) remoteQuickFacts(facts *uiquick.Facts) {
	row, ok := m.remoteQuickTarget()
	if !ok {
		return
	}
	host := uitheme.SubtleStyle().Render(" on ") + lipgloss.NewStyle().Foreground(uitheme.ColorRemote()).Render(row.Host)
	if row.Kind == uiconnections.SessionRow {
		facts.Remote = lipgloss.NewStyle().Foreground(uitheme.ColorBright()).Bold(true).Render(presentation.EscapeControlsInline(row.Name)) + host
		return
	}
	facts.Remote = lipgloss.NewStyle().Foreground(uitheme.ColorAccent2()).Render(presentation.EscapeControlsInline(uiframe.DisplayGroup(row.Group))) + host
	facts.RemoteSpawn = true
	facts.WorktreeKnown, facts.WorktreeCapable = true, true
	q := m.quick()
	facts.WorktreeOn = q.WorktreeTouched() && q.Worktree()
	facts.WorktreeInherit = !q.WorktreeTouched()
}

// remoteQuickTarget is the connection row the quick bar is pointed at.
func (m *Model) remoteQuickTarget() (uiconnections.Row, bool) {
	return m.remoteRow()
}

// remoteQuickRow is the connection row a send or spawn the quick bar
// accepted goes to. taken says either end of the bar's aim is on a
// connection, and refused that the call cannot go, with the reason shown.
func (m *Model) remoteQuickRow() (row uiconnections.Row, taken, refused bool) {
	if refusal, lost := m.quickAimLost(); lost {
		m.reportErr(refusal)
		return uiconnections.Row{}, true, true
	}
	row, ok := m.remoteRow()
	if !ok {
		return uiconnections.Row{}, false, false
	}
	if len(m.quick().Attachments) > 0 {
		m.reportErr(uirail.RemoteRefusal("pasted images"))
		return row, true, true
	}
	return row, true, false
}

// remoteQuickSend types the prompt into a remote agent's pane the way a
// send does into a local one.
func (m *Model) remoteQuickSend(text string) (tea.Cmd, bool) {
	row, taken, refused := m.remoteQuickRow()
	if !taken || refused {
		return nil, taken
	}
	if row.Terminal {
		m.reportErr(uisession.ShellPromptHint(row.Name))
		return nil, true
	}
	request := m.quickRemoteRequest(row.Host, text)
	request.Op, request.Ref, request.Name = uilink.Type, row.Ref, row.Name
	return m.queueRemote(request), true
}

// remoteQuickSpawn starts the bar's spawn in a remote group, with the
// tool, model, effort and profile it shows.
func (m *Model) remoteQuickSpawn(spawned spawn.Request) (tea.Cmd, bool) {
	row, taken, refused := m.remoteQuickRow()
	if !taken || refused {
		return nil, taken
	}
	if strings.HasPrefix(spawned.Prompt, "-") {
		m.reportErr(`prompt cannot start with "-": the tool would read it as a flag`)
		return nil, true
	}
	group := row.Group
	request := m.quickRemoteRequest(row.Host, spawned.Prompt)
	request.Op = uilink.Spawn
	request.Spawn = sessioncmd.CreateSessionOptions{Tool: spawned.Tool, Group: &group, Prompt: spawned.Prompt}
	withRemoteChoice(&request.Spawn, config.Choice(spawned.Pick))
	if spawned.WorktreeSet {
		worktree := spawned.Worktree
		request.Spawn.Worktree = &worktree
	}
	return m.queueRemote(request), true
}

func (m *Model) quickRemoteRequest(host, text string) uilink.Call {
	q := m.quick()
	return uilink.Call{Host: host, Text: text, ComposerGen: q.Gen, Submission: q.Submission()}
}

// withRemoteChoice passes the choice as the host's spawn takes it: the
// model by its key, which names the provider where the CLI picks per
// provider.
func withRemoteChoice(opts *sessioncmd.CreateSessionOptions, choice config.Choice) {
	if choice.Model != "" {
		opts.Model = catalog.Model{ID: choice.Model, Provider: choice.Provider}.Key()
	}
	opts.Effort, opts.Profile = choice.Effort, choice.Profile
}

// quickAimLost refuses an enter whose target a refresh moved, when either
// end of the bar's aim is on a connection.
func (m *Model) quickAimLost() (string, bool) {
	selection, _ := m.rail.Selected()
	return m.ssh.AimLost(railSelection(m.quick().Aim), selection)
}

// remoteTarget is the connection and group a spawn from the selected row
// lands in, when that row is on a connection.
func (m *Model) remoteTarget() (formRemote, bool) {
	row, ok := m.remoteRow()
	if !ok {
		return formRemote{}, false
	}
	return formRemote{host: row.Host, group: row.Group}, true
}

// remoteFormSpawn turns the New Session form's spawn into the remote
// call: the tool, name, directory, prompt, choice and an explicit worktree
// pick go to the host, which resolves the rest.
func (m *Model) remoteFormSpawn(req uilaunch.Request) tea.Cmd {
	if len(req.Images) > 0 {
		m.reportErr(uirail.RemoteRefusal("pasted images"))
		return nil
	}
	target := m.form().Remote
	group := target.Group
	opts := sessioncmd.CreateSessionOptions{
		Tool: req.ToolName, Group: &group, Directory: strings.TrimSpace(req.RawDir), Prompt: req.Prompt,
	}
	withRemoteChoice(&opts, req.Choice)
	if !req.AutoNamed {
		opts.Name = req.Name
	}
	if !m.form().WorktreeAuto() {
		worktree := req.WantWorktree
		opts.Worktree = &worktree
	}
	return m.queueRemote(uilink.Call{Op: uilink.Spawn, Host: target.Host, Spawn: opts, ComposerGen: req.ComposerGen, FromForm: true})
}

// formRemote is the connection and group a New Session form spawns into,
// as the root's own connection rows name them.
type formRemote struct{ host, group string }

// remoteFormRequest takes the form requests that differ on a connection:
// the group is fixed, nothing is probed locally, and the spawn goes to the
// host.
func (m *Model) remoteFormRequest(request spawn.FormRequest) (tea.Cmd, bool) {
	f := m.form()
	if !f.Remote.On() {
		return nil, false
	}
	switch {
	case request.Group != 0, request.PickGroup, request.Probe:
		return nil, true
	case request.Toggle:
		f.SetWorktree(f.WorktreeAuto() || !f.Worktree())
		return nil, true
	case request.Spawn != nil:
		m.clearErr()
		return m.remoteFormSpawn(m.formSpawnRequest(*request.Spawn)), true
	}
	return nil, false
}

// remoteCall is one call to a connection's CLI, as the local sites build it:
// the host and the row it names, and no operation yet.
func remoteCall(host string, ref remote.Ref, name string) uilink.Call {
	return uilink.Call{Host: host, Ref: ref, Name: name}
}

// newTerminalCall opens a terminal in a connection's group.
func newTerminalCall(host, group string) uilink.Call {
	return uilink.Call{Op: uilink.NewTerminal, Host: host, Terminal: sessioncmd.CreateTerminalOptions{Group: &group}}
}
