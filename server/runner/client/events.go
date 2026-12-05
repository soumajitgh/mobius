package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/runner/protocol"
)

type EventStream struct {
	conn  *websocket.Conn
	state protocol.Stream
	after uint64
}

func (c *Client) SubscribeEvents(ctx context.Context, sandboxID string, generation int64, after *protocol.Cursor) (*EventStream, error) {
	if !protocol.ValidID(sandboxID) || generation <= 0 {
		return nil, ErrProtocol
	}
	path := protocol.EventsPath
	if after != nil {
		if after.Generation != generation {
			return nil, ErrIdentity
		}
		q := url.Values{
			"after":        {strconv.FormatUint(after.SourceSequence, 10)},
			"source_epoch": {after.SourceEpoch},
			"generation":   {strconv.FormatInt(after.Generation, 10)},
		}
		path += "?" + q.Encode()
	}
	connect, cancel := context.WithTimeout(ctx, c.http.Timeout)
	defer cancel()
	// The bounded context covers only the handshake and initial hello.
	httpClient := *c.http
	httpClient.Timeout = 0
	conn, response, err := websocket.Dial(connect, c.origin+path, &websocket.DialOptions{
		HTTPClient: &httpClient, HTTPHeader: http.Header{"Authorization": {"Bearer " + c.token}},
	})
	if err != nil {
		if response != nil {
			defer response.Body.Close()
			body, _ := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes))
			return nil, responseError(response.StatusCode, body)
		}
		return nil, fmt.Errorf("%w: event handshake failed", ErrTransport)
	}
	conn.SetReadLimit(protocol.MaxEventBytes + 512)
	var frame protocol.EventFrame
	if wsjson.Read(connect, conn, &frame) != nil || frame.Stream == nil || frame.Event != nil {
		_ = conn.CloseNow()
		return nil, ErrProtocol
	}
	state := *frame.Stream
	if _, err := uuid.Parse(state.SourceEpoch); err != nil || state.Acknowledged > state.HighWater ||
		state.SandboxID != sandboxID || state.Generation != generation ||
		(after != nil && (state.SourceEpoch != after.SourceEpoch || after.SourceSequence < state.Acknowledged || after.SourceSequence > state.HighWater)) {
		_ = conn.CloseNow()
		return nil, ErrIdentity
	}
	sequence := state.Acknowledged
	if after != nil {
		sequence = after.SourceSequence
	}
	return &EventStream{conn: conn, state: state, after: sequence}, nil
}

func (s *EventStream) Stream() protocol.Stream { return s.state }

func (s *EventStream) Next(ctx context.Context) (protocol.Event, error) {
	var frame protocol.EventFrame
	if err := wsjson.Read(ctx, s.conn, &frame); err != nil {
		return protocol.Event{}, fmt.Errorf("%w: %w", ErrTransport, err)
	}
	e := frame.Event
	if e == nil || frame.Stream != nil || e.SandboxID != s.state.SandboxID || e.Generation != s.state.Generation ||
		e.SourceEpoch != s.state.SourceEpoch || e.SourceSequence != s.after+1 || e.SchemaVersion != protocol.EventSchemaVersion ||
		e.Type == "" || e.OccurredAt.IsZero() || len(e.Payload) == 0 || e.Payload[0] != '{' {
		_ = s.conn.CloseNow()
		return protocol.Event{}, ErrProtocol
	}
	s.after = e.SourceSequence
	return *e, nil
}

func (s *EventStream) Close() error { return s.conn.CloseNow() }

// AcknowledgeEvents confirms a cursor the caller has durably persisted.
func (c *Client) AcknowledgeEvents(ctx context.Context, cursor protocol.Cursor) error {
	return c.agentRequest(ctx, http.MethodPost, protocol.EventAckPath, cursor, &protocol.Status{}, http.StatusOK, false)
}
