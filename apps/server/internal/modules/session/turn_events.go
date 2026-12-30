package session

import (
	"context"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// turnState folds a turn's runner events into transcript events.
type turnState struct {
	m       *Manager
	session Session
	// prefix keeps the turn's item IDs apart from other turns'.
	prefix string

	// The message or thought that chunks currently extend.
	item     string
	itemType EventType
	text     strings.Builder

	tools map[string]*toolState
	// requests holds unanswered permission requests by item ID.
	requests map[string]Event
	turn     *turn

	ended      bool
	stopReason string
	problem    string
}

// toolState is what the log holds of one tool call. Like OpenHands, the log
// keeps a call's first state and its final one; the progress between them
// reaches clients as transient events only, since each repeats the whole
// output so far.
type toolState struct {
	last   ToolCall
	stored bool
	final  bool
	// dirty marks progress the log does not hold.
	dirty bool
}

func (st *turnState) handle(e protocol.Event) {
	ctx := context.WithoutCancel(st.m.ctx)
	id := st.session.ID
	switch e.Type {
	case protocol.EventChunk:
		typ := EventAgentMessage
		if e.Kind == protocol.ChunkThought {
			typ = EventAgentThought
		}
		item := st.prefix + e.Item
		if item != st.item || typ != st.itemType {
			st.flush()
			st.item, st.itemType = item, typ
		}
		if st.text.Len() < maxStoredText {
			st.text.WriteString(e.Text)
		}
		st.m.publish(id, Event{Type: typ, ItemID: item, Text: e.Text, Delta: true, Time: time.Now().UTC()})
	case protocol.EventToolCall:
		st.flush()
		if e.Tool == nil {
			return
		}
		item, call := st.prefix+e.Item, toolCall(*e.Tool)
		ts := st.tools[item]
		if ts == nil {
			ts = &toolState{}
			st.tools[item] = ts
		}
		if ts.final {
			return
		}
		ts.last = *call
		if !ts.stored || toolFinished(call.Status) {
			ts.stored, ts.final, ts.dirty = true, toolFinished(call.Status), false
			st.m.recordOrLog(ctx, id, Event{Type: EventToolCall, ItemID: item, Tool: call})
			return
		}
		ts.dirty = true
		st.m.publish(id, Event{Type: EventToolCall, ItemID: item, Tool: call, Transient: true, Time: time.Now().UTC()})
	case protocol.EventPlan:
		st.flush()
		plan := make([]PlanEntry, 0, len(e.Plan))
		for _, p := range e.Plan {
			plan = append(plan, PlanEntry{Content: p.Content, Status: p.Status, Priority: p.Priority})
		}
		st.m.recordOrLog(ctx, id, Event{Type: EventPlan, ItemID: st.prefix + e.Item, Plan: plan})
	case protocol.EventPermissionRequested:
		st.flush()
		item := st.prefix + e.Item
		request := Event{Type: EventPermissionRequested, ItemID: item, Permission: &Permission{}}
		if e.Tool != nil {
			request.Tool = toolCall(*e.Tool)
		}
		for _, o := range e.Options {
			request.Permission.Options = append(request.Permission.Options, PermissionOption{ID: o.ID, Name: o.Name, Kind: o.Kind})
		}
		st.requests[item] = request
		st.turn.mu.Lock()
		st.turn.pending[item] = pendingRequest{runnerItem: e.Item, options: request.Permission.Options}
		st.turn.mu.Unlock()
		st.m.recordOrLog(ctx, id, request)
		st.m.notify(st.session, NotifyApproval, "The agent is waiting for your approval.")
	case protocol.EventPermissionResolved:
		st.resolve(st.prefix+e.Item, e.Option, e.Outcome == "cancelled")
	case protocol.EventTurnEnded:
		st.flush()
		st.ended = true
		if e.Error != "" {
			st.problem = "The turn failed: " + e.Error
		} else {
			st.stopReason = e.StopReason
		}
	}
}

// flush stores the message or thought the chunks built, which replaces its
// streamed copy on every page.
func (st *turnState) flush() {
	if st.item == "" {
		return
	}
	text := strings.ToValidUTF8(st.text.String(), "�")
	if len(text) > maxStoredText {
		cut := maxStoredText
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	st.m.recordOrLog(context.WithoutCancel(st.m.ctx), st.session.ID, Event{Type: st.itemType, ItemID: st.item, Text: text})
	st.item, st.itemType = "", ""
	st.text.Reset()
}

// settleTools stores the last state of tool calls that never finished. A turn
// that did not end normally leaves them failed.
func (st *turnState) settleTools() {
	normal := st.ended && st.problem == "" && st.stopReason != "cancelled"
	for item, ts := range st.tools {
		if ts.final {
			continue
		}
		call := ts.last
		if !normal {
			call.Status = ToolFailed
		} else if !ts.dirty {
			continue
		}
		st.m.recordOrLog(context.WithoutCancel(st.m.ctx), st.session.ID, Event{Type: EventToolCall, ItemID: item, Tool: &call})
	}
}

// resolve records the answer to a permission request. The resolved event
// keeps the request's tool and options, so it replaces the request whole.
func (st *turnState) resolve(item, selected string, cancelled bool) {
	request, ok := st.requests[item]
	if !ok {
		return
	}
	delete(st.requests, item)
	st.turn.mu.Lock()
	delete(st.turn.pending, item)
	st.turn.mu.Unlock()
	permission := &Permission{Options: request.Permission.Options, Selected: selected, Cancelled: cancelled || selected == ""}
	st.m.recordOrLog(context.WithoutCancel(st.m.ctx), st.session.ID, Event{
		Type: EventPermissionResolved, ItemID: item, Tool: request.Tool, Permission: permission,
	})
}

// settleRequests resolves the requests the turn ended without answering.
func (st *turnState) settleRequests() {
	for item := range st.requests {
		st.resolve(item, "", true)
	}
}

func toolCall(t protocol.ToolCall) *ToolCall {
	out := &ToolCall{Title: t.Title, Kind: t.Kind, Status: t.Status, Locations: t.Locations}
	for _, c := range t.Content {
		out.Content = append(out.Content, ToolContent{Type: c.Type, Text: c.Text, Path: c.Path, OldText: c.OldText, NewText: c.NewText})
	}
	return out
}
