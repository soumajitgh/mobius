package server

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/runner/agent"
	runnerclient "github.com/soumajitgh/mobius/server/runner/client"
	"github.com/soumajitgh/mobius/server/runner/event"
	"github.com/soumajitgh/mobius/server/runner/protocol"
	"github.com/stretchr/testify/require"
)

type fakeAgent struct {
	publish                func(agent.Update)
	begun, cancelled, done chan struct{}
	once                   sync.Once
}

func (f *fakeAgent) Initialize(context.Context) (protocol.Capabilities, error) {
	return protocol.Capabilities{ProtocolVersion: 1, ResumeSession: true}, nil
}
func (f *fakeAgent) CreateSession(context.Context) (protocol.Session, error) {
	return protocol.Session{NativeID: "native"}, nil
}
func (f *fakeAgent) ResumeSession(_ context.Context, id string) (protocol.Session, error) {
	return protocol.Session{NativeID: id}, nil
}
func (f *fakeAgent) Prompt(ctx context.Context, id string, content []protocol.Content, dispatched func()) (string, error) {
	dispatched()
	close(f.begun)
	f.publish(agent.Update{SessionID: id, Kind: "message.delta", Text: content[0].Text})
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case <-f.cancelled:
		return "cancelled", nil
	}
}
func (f *fakeAgent) Cancel(context.Context, string) error {
	f.once.Do(func() { close(f.cancelled) })
	return nil
}
func (f *fakeAgent) Done() <-chan struct{} { return f.done }
func (f *fakeAgent) Shutdown(context.Context) error {
	select {
	case <-f.done:
	default:
		close(f.done)
	}
	return nil
}

func TestAgentPrivateAPIAndDurableConsumer(t *testing.T) {
	spool, err := event.Open(t.TempDir(), "sandbox", 1, event.DefaultSpoolBytes)
	require.NoError(t, err)
	t.Cleanup(func() { _ = spool.Close() })
	fake := &fakeAgent{begun: make(chan struct{}), cancelled: make(chan struct{}), done: make(chan struct{})}
	svc := agent.New(agent.Config{InitTimeout: time.Second, SessionTimeout: time.Second, CancelTimeout: time.Second, TurnTimeout: time.Minute},
		func(_ context.Context, publish func(agent.Update)) (agent.Adapter, error) {
			fake.publish = publish
			return fake, nil
		}, spool)
	ctx, stop := context.WithTimeout(t.Context(), 10*time.Second)
	defer stop()
	h := New(protocol.Info{SandboxID: "sandbox", Generation: 1}, "valid_token", func() bool { return true },
		slog.New(slog.DiscardHandler), AgentAPI{Agent: svc, Events: spool, StreamContext: ctx})
	remote := httptest.NewServer(h)
	t.Cleanup(remote.Close)
	addr, err := netip.ParseAddrPort(strings.TrimPrefix(remote.URL, "http://"))
	require.NoError(t, err)
	client, err := runnerclient.New(addr, "valid_token", time.Second)
	require.NoError(t, err)
	wrong, err := runnerclient.New(addr, "wrong_token", time.Second)
	require.NoError(t, err)
	_, err = wrong.AgentStatus(ctx)
	var response *runnerclient.ResponseError
	require.ErrorAs(t, err, &response)
	require.Equal(t, protocol.Unauthorized, response.Code)
	_, err = wrong.SubscribeEvents(ctx, "sandbox", 1, nil)
	require.ErrorAs(t, err, &response)
	require.Equal(t, protocol.Unauthorized, response.Code)

	_, err = client.InitializeAgent(ctx)
	require.NoError(t, err)
	session, err := client.CreateSession(ctx)
	require.NoError(t, err)
	require.Equal(t, "native", session.NativeID)
	stream, err := client.SubscribeEvents(ctx, "sandbox", 1, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = stream.Close() })
	req := protocol.TurnRequest{TurnID: "test-turn", Content: []protocol.Content{{Type: "text", Text: "hello"}}}
	accepted, err := client.StartTurn(ctx, req)
	require.NoError(t, err)
	require.Equal(t, "accepted", accepted.Status)
	<-fake.begun
	duplicate, err := client.StartTurn(ctx, req)
	require.NoError(t, err)
	require.Equal(t, accepted.AcceptedSequence, duplicate.AcceptedSequence)
	req.Content[0].Text = "different"
	_, err = client.StartTurn(ctx, req)
	require.ErrorAs(t, err, &response)
	require.Equal(t, protocol.Conflict, response.Code)
	require.Error(t, client.InterruptTurn(ctx, "different"))
	require.NoError(t, client.InterruptTurn(ctx, "test-turn"))

	// One disk file contains the committed events and their implicit contiguous
	// cursor. Sync precedes acknowledgement. An unacknowledged read is replayed.
	consumerFile := filepath.Join(t.TempDir(), "events.jsonl")
	durable, err := os.OpenFile(consumerFile, os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)
	defer durable.Close()
	var terminal protocol.Event
	for {
		e, err := stream.Next(ctx)
		require.NoError(t, err)
		require.NoError(t, json.NewEncoder(durable).Encode(e))
		if e.Type == "turn.interrupted" {
			terminal = e
			break
		}
	}
	require.NoError(t, durable.Sync())
	require.Zero(t, spool.Status().Acknowledged)
	require.NoError(t, stream.Close())
	// The consumer has committed these events, but the Runner never received
	// its acknowledgment. A replay can safely use the persisted cursor to
	// recognize the same source events.
	var replay *runnerclient.EventStream
	require.Eventually(t, func() bool {
		var err error
		replay, err = client.SubscribeEvents(ctx, "sandbox", 1, nil)
		return err == nil
	}, time.Second, 10*time.Millisecond)
	for {
		e, err := replay.Next(ctx)
		require.NoError(t, err)
		require.Equal(t, terminal.SourceEpoch, e.SourceEpoch)
		require.LessOrEqual(t, e.SourceSequence, terminal.SourceSequence)
		if e.SourceSequence == terminal.SourceSequence {
			require.Equal(t, terminal, e)
			break
		}
	}
	require.NoError(t, replay.Close())
	cursor := protocol.Cursor{Generation: 1, SourceEpoch: terminal.SourceEpoch, SourceSequence: terminal.SourceSequence}
	require.NoError(t, client.AcknowledgeEvents(ctx, cursor))
	require.Equal(t, terminal.SourceSequence, spool.Status().Acknowledged)
	stale := cursor
	stale.SourceSequence--
	_, err = client.SubscribeEvents(ctx, "sandbox", 1, &stale)
	require.ErrorAs(t, err, &response)
	require.Equal(t, protocol.CursorExpired, response.Code)
	result, err := client.Turn(ctx, "test-turn")
	require.NoError(t, err)
	require.Equal(t, "interrupted", result.Status)
	require.NoError(t, svc.Shutdown(ctx))
}
