package web

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/server/internal/modules/session"
	sessionsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/sessions"
)

// streamCursor is the last stored event the browser has: the EventSource's
// Last-Event-ID after a reconnect, else the page's ?after.
func streamCursor(r *http.Request) int64 {
	value := r.Header.Get("Last-Event-ID")
	if value == "" {
		value = r.URL.Query().Get("after")
	}
	after, err := strconv.ParseInt(value, 10, 64)
	if err != nil || after < 0 {
		return 0
	}
	return after
}

// sessionStream sends a session's events as server-sent events:
//
//   - item: a stored event, with its sequence number as the event ID and the
//     item's HTML as data. An element with the same ID replaces the old one.
//   - item without an ID: a transient state, such as a tool call's progress,
//     which the next entry with its ID replaces. It does not move the cursor.
//   - delta: JSON {"item", "kind", "text"} extending a streaming message.
//   - state: "running" or "idle" as turns start and end.
//
// A 204 tells the browser not to reconnect.
func (a projectAdmin) sessionStream(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	if a.Conversations == nil || s.Status != session.Ready {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Shutdown waits for open requests; the browser reconnects afterwards.
	if a.stopping != nil {
		defer context.AfterFunc(a.stopping, cancel)()
	}
	events, err := a.Conversations.Subscribe(ctx, s.ID, streamCursor(r))
	if err != nil {
		a.logger.Warnw("subscribe to session", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}

	// The stream outlives the server's read and write timeouts; each write
	// sets its own deadline instead.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(frame []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		if _, err := w.Write(frame); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send([]byte("retry: 3000\n\n")) {
		return
	}
	heartbeat := time.NewTicker(streamHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if !send([]byte(": keepalive\n\n")) {
				return
			}
		case e, open := <-events:
			if !open {
				return
			}
			frame, err := streamFrame(ctx, e)
			if err != nil {
				a.logger.Warnw("render session event", "session", s.ID, "seq", e.Seq, "error", err)
				continue
			}
			if len(frame) > 0 && !send(frame) {
				return
			}
		}
	}
}

// streamFrame encodes one event for sessionStream; it may be empty.
func streamFrame(ctx context.Context, e session.Event) ([]byte, error) {
	var out bytes.Buffer
	if e.Type == session.EventTitleChanged {
		if e.Text != "" {
			writeSSE(&out, "title", "", e.Text)
		}
		return out.Bytes(), nil
	}
	if e.Delta {
		kind := sessionsview.ChatAgent
		if e.Type == session.EventAgentThought {
			kind = sessionsview.ChatThought
		} else if e.Type != session.EventAgentMessage {
			return nil, nil
		}
		data, err := json.Marshal(map[string]string{"item": chatItemID(e), "kind": kind, "text": e.Text})
		if err != nil {
			return nil, err
		}
		writeSSE(&out, "delta", "", string(data))
		return out.Bytes(), nil
	}
	switch e.Type {
	case session.EventTurnStarted:
		writeSSE(&out, "state", "", "running")
	case session.EventTurnEnded, session.EventError:
		writeSSE(&out, "state", "", "idle")
	}
	var html bytes.Buffer
	if item, ok := chatItem(e); ok {
		if err := sessionsview.ChatEntry(item).Render(ctx, &html); err != nil {
			return nil, err
		}
	}
	switch {
	case e.Seq > 0:
		// Every stored event moves the cursor, even one the page doesn't show.
		writeSSE(&out, "item", strconv.FormatInt(e.Seq, 10), html.String())
	case e.Transient && html.Len() > 0:
		writeSSE(&out, "item", "", html.String())
	}
	return out.Bytes(), nil
}

// writeSSE writes one server-sent event; each data line gets its own field.
func writeSSE(out *bytes.Buffer, name, id, data string) {
	if id != "" {
		out.WriteString("id: " + id + "\n")
	}
	out.WriteString("event: " + name + "\n")
	for _, line := range strings.Split(strings.ReplaceAll(data, "\r", ""), "\n") {
		out.WriteString("data: " + line + "\n")
	}
	out.WriteString("\n")
}
