package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/runner/agent"
	"github.com/soumajitgh/mobius/server/runner/protocol"
)

const eventWriteTimeout = 10 * time.Second

func readCursor(query url.Values) (*protocol.Cursor, error) {
	if len(query) == 0 {
		return nil, nil
	}
	if len(query) != 3 || len(query["generation"]) != 1 || len(query["source_epoch"]) != 1 || len(query["after"]) != 1 {
		return nil, agent.ErrInvalid
	}
	epoch := query.Get("source_epoch")
	generation, genErr := strconv.ParseInt(query.Get("generation"), 10, 64)
	after, seqErr := strconv.ParseUint(query.Get("after"), 10, 64)
	if _, err := uuid.Parse(epoch); err != nil || genErr != nil || seqErr != nil || generation <= 0 {
		return nil, agent.ErrInvalid
	}
	return &protocol.Cursor{Generation: generation, SourceEpoch: epoch, SourceSequence: after}, nil
}

func (a AgentAPI) streamEvents(w http.ResponseWriter, r *http.Request) {
	if a.Events == nil {
		writeAgentError(w, agent.ErrUnavailable)
		return
	}
	// This is a server-to-server endpoint. Browsers always supply Origin.
	if len(r.Header.Values("Origin")) != 0 {
		writeError(w, http.StatusForbidden, "ORIGIN_FORBIDDEN", "Browser origins are unsupported")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeAgentError(w, agent.ErrInvalid)
		return
	}
	cursor, err := readCursor(query)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	sub, stream, err := a.Events.Subscribe(cursor)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	defer sub.Close()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1024)
	ctx, release := context.WithCancel(r.Context())
	defer release()
	if a.StreamContext != nil {
		defer context.AfterFunc(a.StreamContext, release)()
	}
	ctx = conn.CloseRead(ctx)
	write := func(frame protocol.EventFrame) error {
		ctx, cancel := context.WithTimeout(ctx, eventWriteTimeout)
		defer cancel()
		return wsjson.Write(ctx, conn, frame)
	}
	if write(protocol.EventFrame{Stream: &stream}) != nil {
		return
	}
	for {
		wait, cancel := context.WithTimeout(ctx, 30*time.Second)
		page, err := sub.Next(wait)
		cancel()
		switch {
		case ctx.Err() != nil:
			return
		case errors.Is(err, context.DeadlineExceeded):
			ping, cancel := context.WithTimeout(ctx, eventWriteTimeout)
			err = conn.Ping(ping)
			cancel()
			if err != nil {
				return
			}
		case err != nil:
			return
		default:
			for _, item := range page {
				if write(protocol.EventFrame{Event: &item}) != nil {
					return
				}
			}
		}
	}
}

func (a AgentAPI) ackEvents(w http.ResponseWriter, r *http.Request) {
	if a.Events == nil {
		writeAgentError(w, agent.ErrUnavailable)
		return
	}
	var cursor protocol.Cursor
	if !readRequest(w, r, &cursor) {
		return
	}
	if _, err := uuid.Parse(cursor.SourceEpoch); err != nil || cursor.Generation <= 0 {
		writeAgentError(w, agent.ErrInvalid)
		return
	}
	writeResult(w, http.StatusOK, protocol.Status{Status: "acknowledged"}, a.Events.Acknowledge(cursor))
}
