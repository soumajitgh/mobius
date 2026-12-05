package agent

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/server/runner/event"
	"github.com/soumajitgh/mobius/server/runner/protocol"
)

type reply struct {
	reason string
	err    error
}

func (s *Service) runTurn(c *connection, t *turn, session string, content []protocol.Content) {
	select {
	case <-t.stop:
		s.finishTurn(c, t, "interrupted", protocol.TurnOutcome{StopReason: "cancelled"}, false)
		return
	default:
	}
	if err := s.spool.Publish(event.EventTurn("turn.started", t.id, struct{}{})); err != nil {
		s.finishTurn(c, t, "failed", protocol.TurnOutcome{Failure: "event_spool_unavailable"}, false)
		return
	}
	ctx, release := context.WithCancel(s.life)
	defer release()
	replies := make(chan reply, 1)
	dispatched := make(chan struct{})
	promptDone := make(chan struct{})
	go func() {
		defer close(promptDone)
		reason, err := c.adapter.Prompt(ctx, session, content, func() { close(dispatched) })
		replies <- reply{reason, err}
	}()
	limit := time.NewTimer(s.cfg.TurnTimeout)
	defer limit.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()

	n := normalizer{spool: s.spool, turn: t.id, tools: make(map[string]toolState)}
	var result reply
	var timeout <-chan time.Time
	var cancelTimer *time.Timer
	var cancelled <-chan error
	var failure string
	var stop, pressure, lifetime = (<-chan struct{})(t.stop), (<-chan struct{})(t.pressure), limit.C
	beginCancel := func() {
		if cancelTimer != nil {
			return
		}
		timer := time.NewTimer(s.cfg.CancelTimeout)
		cancelTimer, timeout = timer, timer.C
		ack := make(chan error, 1)
		cancelled = ack
		go func() {
			ctx, release := context.WithTimeout(ctx, s.cfg.CancelTimeout)
			defer release()
			select {
			case <-dispatched:
				ack <- c.adapter.Cancel(ctx, session)
			case <-promptDone:
				ack <- nil
			case <-ctx.Done():
				ack <- ctx.Err()
			}
		}()
	}
	defer func() {
		if cancelTimer != nil {
			cancelTimer.Stop()
		}
	}()
loop:
	for {
		select {
		case update := <-t.updates:
			if failure != "event_backpressure" && n.add(update) != nil {
				failure = "event_backpressure"
				beginCancel()
			}
		case <-tick.C:
			if failure != "event_backpressure" && n.flush() != nil {
				failure = "event_backpressure"
				beginCancel()
			}
		case <-pressure:
			pressure = nil
			failure = "event_backpressure"
			beginCancel()
		case <-stop:
			stop = nil
			beginCancel()
		case <-lifetime:
			lifetime = nil
			if failure == "" {
				failure = "turn_deadline"
			}
			beginCancel()
		case err := <-cancelled:
			cancelled = nil
			if err != nil {
				result.err = ErrProtocol
				if failure == "" {
					failure = "cancel_failed"
				}
				break loop
			}
		case <-timeout:
			result.err = ErrProtocol
			if failure == "" {
				failure = "cancel_timeout"
			}
			break loop
		case result = <-replies:
			// A cancel write in flight must finish before another prompt can begin.
			if cancelled != nil {
				select {
				case err := <-cancelled:
					if err != nil {
						result.err = ErrProtocol
					}
				case <-timeout:
					result.err = ErrProtocol
				case <-s.life.Done():
					result.err = ErrProtocol
				}
			}
			break loop
		case <-c.adapter.Done():
			select {
			case result = <-replies:
			default:
				result.err = ErrProtocol
			}
			break loop
		case <-s.life.Done():
			result.err = ErrProtocol
			break loop
		}
	}
	// The SDK completes response-scoped callbacks before returning Prompt.
	// Freeze intake and drain the callbacks already queued for this turn.
	s.mu.Lock()
	t.finishing = true
	close(t.updates)
	s.mu.Unlock()
	select {
	case <-t.pressure:
		failure = "event_backpressure"
	default:
	}
	for update := range t.updates {
		if failure != "event_backpressure" && n.add(update) != nil {
			failure = "event_backpressure"
		}
	}
	if failure != "event_backpressure" && n.flush() != nil {
		failure = "event_backpressure"
	}
	outcome := "completed"
	failed := result.err != nil && !errors.Is(result.err, ErrRejected)
	switch {
	case failed:
		outcome = "unknown"
		if failure == "" {
			failure = "agent_disconnected"
		}
	case errors.Is(result.err, ErrRejected) || failure == "event_backpressure":
		outcome = "failed"
		if failure == "" {
			failure = "prompt_rejected"
		}
	case result.reason == "cancelled":
		outcome = "interrupted"
	case result.reason == "end_turn" || result.reason == "max_tokens" ||
		result.reason == "max_turn_requests" || result.reason == "refusal":
	default:
		outcome, failure, failed = "unknown", "invalid_stop_reason", true
	}
	s.finishTurn(c, t, outcome, protocol.TurnOutcome{StopReason: result.reason, Failure: failure}, failed)
}

func (s *Service) finishTurn(c *connection, t *turn, outcome string, detail protocol.TurnOutcome, failed bool) {
	s.mu.Lock()
	if err := s.spool.Publish(event.EventTurn("turn."+outcome, t.id, detail)); err != nil {
		detail.Failure, failed = "terminal_persistence_failed", true
	}
	if failed {
		s.state = "failed"
		_ = s.spool.Publish(event.EventTurn("agent.failed", "", protocol.TurnOutcome{Failure: detail.Failure}))
	} else {
		s.state = "ready"
	}
	s.failure, s.active = detail.Failure, nil
	close(t.done)
	closed := s.closed
	s.mu.Unlock()
	if failed && !closed {
		s.retire(c)
	}
}

type toolState struct {
	ID     string `json:"tool_id"`
	Kind   string `json:"kind,omitempty"`
	Status string `json:"status,omitempty"`
}

type normalizer struct {
	spool *event.Service
	turn  string
	text  strings.Builder
	tools map[string]toolState
}

func (n *normalizer) flush() error {
	if n.text.Len() == 0 {
		return nil
	}
	payload := struct {
		MessageID string `json:"message_id"`
		Text      string `json:"text"`
	}{n.turn, n.text.String()}
	n.text.Reset()
	return n.spool.Publish(event.EventTurn("message.delta", n.turn, payload))
}

func (n *normalizer) add(u Update) error {
	if u.Kind == "message.delta" {
		if n.text.Len()+len(u.Text) > 16<<10 {
			if err := n.flush(); err != nil {
				return err
			}
		}
		n.text.WriteString(u.Text)
		return nil
	}
	if err := n.flush(); err != nil {
		return err
	}
	switch u.Kind {
	case "tool":
		if !protocol.ValidID(u.ToolID) {
			return nil
		}
		state, exists := n.tools[u.ToolID]
		kind := "tool.updated"
		if !exists {
			if len(n.tools) >= 4096 {
				return event.ErrFull
			}
			state.ID = u.ToolID
			kind = "tool.started"
		}
		switch u.ToolKind {
		case "read", "edit", "delete", "move", "search", "execute", "think", "fetch", "switch_mode", "other":
			state.Kind = u.ToolKind
		}
		switch u.Status {
		case "pending", "in_progress":
			state.Status = u.Status
		case "completed":
			state.Status, kind = u.Status, "tool.completed"
		case "failed":
			state.Status, kind = u.Status, "tool.failed"
		}
		n.tools[u.ToolID] = state
		return n.spool.Publish(event.EventTurn(kind, n.turn, state))
	case "approval.requested", "approval.resolved":
		if protocol.ValidID(u.ToolID) {
			return n.spool.Publish(event.EventTurn(u.Kind, n.turn, toolState{ID: u.ToolID, Status: u.Status}))
		}
	case "usage.updated":
		payload := struct {
			Used uint64 `json:"used"`
			Size uint64 `json:"size"`
		}{u.Used, u.Size}
		return n.spool.Publish(event.EventTurn(u.Kind, n.turn, payload))
	}
	return nil
}
