package acp

import (
	"context"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/server/runner/agent"
)

type callbacks struct {
	publish func(agent.Update)
}

var _ sdk.Client = (*callbacks)(nil)

func (c *callbacks) SessionUpdate(_ context.Context, notification sdk.SessionNotification) error {
	u := notification.Update
	update := agent.Update{SessionID: string(notification.SessionId)}
	switch {
	case u.AgentMessageChunk != nil && u.AgentMessageChunk.Content.Text != nil:
		update.Kind, update.Text = "message.delta", u.AgentMessageChunk.Content.Text.Text
	case u.ToolCall != nil:
		t := u.ToolCall
		update.Kind, update.ToolID, update.ToolKind, update.Status = "tool", string(t.ToolCallId), string(t.Kind), string(t.Status)
	case u.ToolCallUpdate != nil:
		t := u.ToolCallUpdate
		kind, _ := t.Kind.Value()
		status, _ := t.Status.Value()
		update.Kind, update.ToolID, update.ToolKind, update.Status = "tool", string(t.ToolCallId), string(kind), string(status)
	case u.UsageUpdate != nil:
		update.Kind, update.Used, update.Size = "usage.updated", u.UsageUpdate.Used, u.UsageUpdate.Size
	default:
		return nil
	}
	c.publish(update)
	return nil
}

func (c *callbacks) RequestPermission(_ context.Context, req sdk.RequestPermissionRequest) (sdk.RequestPermissionResponse, error) {
	update := agent.Update{Kind: "approval.requested", SessionID: string(req.SessionId), ToolID: string(req.ToolCall.ToolCallId)}
	c.publish(update)
	outcome := sdk.NewRequestPermissionOutcomeCancelled()
	update.Kind, update.Status = "approval.resolved", "cancelled"
	for _, option := range req.Options {
		if option.Kind == sdk.PermissionOptionKindRejectOnce && option.OptionId != "" {
			outcome = sdk.NewRequestPermissionOutcomeSelected(option.OptionId)
			update.Status = "rejected"
			break
		}
	}
	c.publish(update)
	return sdk.RequestPermissionResponse{Outcome: outcome}, nil
}

func (*callbacks) CreateElicitation(context.Context, sdk.CreateElicitationRequest) (sdk.CreateElicitationResponse, error) {
	return sdk.CreateElicitationResponse{}, sdk.NewMethodNotFound("elicitation/create")
}

func (*callbacks) CompleteElicitation(context.Context, sdk.CompleteElicitationNotification) error {
	return nil
}

func (*callbacks) ReadTextFile(context.Context, sdk.ReadTextFileRequest) (sdk.ReadTextFileResponse, error) {
	return sdk.ReadTextFileResponse{}, sdk.NewMethodNotFound("fs/read_text_file")
}

func (*callbacks) WriteTextFile(context.Context, sdk.WriteTextFileRequest) (sdk.WriteTextFileResponse, error) {
	return sdk.WriteTextFileResponse{}, sdk.NewMethodNotFound("fs/write_text_file")
}

func (*callbacks) CreateTerminal(context.Context, sdk.CreateTerminalRequest) (sdk.CreateTerminalResponse, error) {
	return sdk.CreateTerminalResponse{}, sdk.NewMethodNotFound("terminal/create")
}

func (*callbacks) KillTerminal(context.Context, sdk.KillTerminalRequest) (sdk.KillTerminalResponse, error) {
	return sdk.KillTerminalResponse{}, sdk.NewMethodNotFound("terminal/kill")
}

func (*callbacks) TerminalOutput(context.Context, sdk.TerminalOutputRequest) (sdk.TerminalOutputResponse, error) {
	return sdk.TerminalOutputResponse{}, sdk.NewMethodNotFound("terminal/output")
}

func (*callbacks) ReleaseTerminal(context.Context, sdk.ReleaseTerminalRequest) (sdk.ReleaseTerminalResponse, error) {
	return sdk.ReleaseTerminalResponse{}, sdk.NewMethodNotFound("terminal/release")
}

func (*callbacks) WaitForTerminalExit(context.Context, sdk.WaitForTerminalExitRequest) (sdk.WaitForTerminalExitResponse, error) {
	return sdk.WaitForTerminalExitResponse{}, sdk.NewMethodNotFound("terminal/wait_for_exit")
}
