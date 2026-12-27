package mcpserver

import (
	"context"
	"errors"

	"github.com/YoanWai/agent-manager/internal/remote"
	"github.com/YoanWai/agent-manager/internal/sessioncmd"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type moveSessionArgs struct {
	SessionID string `json:"session_id" jsonschema:"session id returned by list_sessions"`
	Group     string `json:"group" jsonschema:"existing group path to file it under, from list_groups; empty for the root group"`
}

type reorderArgs struct {
	Target    string `json:"target" jsonschema:"session id from list_sessions or group path from list_groups"`
	Direction string `json:"direction,omitempty" jsonschema:"up or down to move one row; leave empty when position is set"`
	Position  *int   `json:"position,omitempty" jsonschema:"0-based place among its siblings to move it to, instead of a direction"`
}

// addPlacementTools adds the tools that change where a row sits in the
// user's list: its group and its place among its siblings.
func addPlacementTools(server *mcp.Server, noCaller error, sessions sessionCommands, remotes *remoteHosts, sessionID string) {
	addTool(server, noCaller, &mcp.Tool{
		Name: "move_session",
		Description: "File a session under another group, the way the user's move key does; terminals nested under it go with it. " +
			"Use it when the user asks to file or tidy sessions into the group their work belongs to. The group must already exist: call list_groups, or create_group first. " +
			"Only where the row is filed changes; the agent keeps running.",
		Annotations: toolAnnotations(false, false, false),
	}, func(ctx context.Context, req *mcp.CallToolRequest, args moveSessionArgs) (*mcp.CallToolResult, sessioncmd.Session, error) {
		move := func() (sessioncmd.Session, error) { return sessions.Move(sessionID, args.SessionID, args.Group) }
		if ref, ok := remote.ParseRef(args.SessionID); ok {
			move = func() (sessioncmd.Session, error) { return remotes.move(ctx, ref, args.Group) }
		}
		moved, err := move()
		if err != nil {
			return nil, sessioncmd.Session{}, err
		}
		return textContent("moved " + sessioncmd.FormatSession(moved)), moved, nil
	})

	addTool(server, noCaller, &mcp.Tool{
		Name: "reorder",
		Description: "Move a session or a group among its siblings in the user's list, the way the user's K and J keys do; the order persists. " +
			"Use it when the user asks to put a session or group higher, lower or at a given place in the list. " +
			"Pass direction up or down for one row, or position for a 0-based place among the rows at its level. move_session files a session under another group instead.",
		Annotations: toolAnnotations(false, false, false),
	}, func(ctx context.Context, req *mcp.CallToolRequest, args reorderArgs) (*mcp.CallToolResult, sessioncmd.Reordered, error) {
		if err := localOnly("reorder", args.Target); err != nil {
			return nil, sessioncmd.Reordered{}, err
		}
		delta, to := 0, -1
		switch {
		case args.Position != nil && args.Direction == "" && *args.Position >= 0:
			to = *args.Position
		case args.Position == nil && args.Direction == "up":
			delta = -1
		case args.Position == nil && args.Direction == "down":
			delta = 1
		default:
			return nil, sessioncmd.Reordered{}, errors.New("pass direction up or down, or a position of 0 or more, not both")
		}
		result, err := sessions.Reorder(sessionID, args.Target, delta, to)
		if err != nil {
			return nil, sessioncmd.Reordered{}, err
		}
		return textContent(sessioncmd.FormatReordered(result)), result, nil
	})
}
