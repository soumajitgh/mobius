package acp

import (
	"context"
	"encoding/json"
	"net"
	"testing"
	"time"

	sdk "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/server/runner/agent"
	"github.com/soumajitgh/mobius/server/runner/protocol"
	"github.com/stretchr/testify/require"
)

func TestPromptResponseWaitsForPriorUpdates(t *testing.T) {
	side, peer := net.Pipe()
	defer side.Close()
	defer peer.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	entered := make(chan agent.Update, 1)
	unblock := make(chan struct{})
	c := New(side, side, "/workspace", "mobius/coder", 4<<20, func(u agent.Update) {
		entered <- u
		select {
		case <-unblock:
		case <-ctx.Done():
		}
	})
	replies := make(chan error, 1)
	go func() {
		var request struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(peer).Decode(&request); err != nil {
			replies <- err
			return
		}
		send := json.NewEncoder(peer)
		err := send.Encode(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
			"sessionId": "native", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "last delta"}},
		}})
		if err == nil {
			err = send.Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": map[string]string{"stopReason": "end_turn"}})
		}
		replies <- err
	}()
	sent := make(chan struct{})
	terminal := make(chan string, 1)
	fail := make(chan error, 1)
	go func() {
		result, err := c.Prompt(ctx, "native", []protocol.Content{{Type: "text", Text: "test"}}, func() { close(sent) })
		if err != nil {
			fail <- err
			return
		}
		terminal <- result
	}()
	select {
	case update := <-entered:
		require.Equal(t, "last delta", update.Text)
	case err := <-fail:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoError(t, <-replies)
	select {
	case <-sent:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-terminal:
		t.Fatal("terminal response overtook a pending notification")
	default:
	}
	close(unblock)
	select {
	case result := <-terminal:
		require.Equal(t, "end_turn", result)
	case err := <-fail:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestPermissionSelectsOnlyEphemeralRejection(t *testing.T) {
	var updates []agent.Update
	c := callbacks{publish: func(u agent.Update) { updates = append(updates, u) }}
	request := sdk.RequestPermissionRequest{SessionId: "session", ToolCall: sdk.ToolCallUpdate{ToolCallId: "tool"},
		Options: []sdk.PermissionOption{
			{OptionId: "allow", Kind: sdk.PermissionOptionKindAllowOnce},
			{OptionId: "no", Kind: sdk.PermissionOptionKindRejectOnce},
		}}
	response, err := c.RequestPermission(t.Context(), request)
	require.NoError(t, err)
	require.NotNil(t, response.Outcome.Selected)
	require.Equal(t, sdk.PermissionOptionId("no"), response.Outcome.Selected.OptionId)
	require.Equal(t, "approval.requested", updates[0].Kind)
	require.Equal(t, "rejected", updates[1].Status)
	request.Options = request.Options[:1]
	response, err = c.RequestPermission(t.Context(), request)
	require.NoError(t, err)
	require.NotNil(t, response.Outcome.Cancelled)
}
