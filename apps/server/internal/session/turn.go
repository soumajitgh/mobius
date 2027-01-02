package session

import (
	"context"
	"fmt"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// turnHost returns a host running launch for the session, starting one when
// there is none or the profile changed since it started.
func (m *Manager) turnHost(ctx context.Context, s Session, launch protocol.StartRequest) (*host, string) {
	m.mu.Lock()
	h := m.liveHost(s.ID)
	var from protocol.StartRequest
	if h != nil {
		from = h.launch
	}
	m.mu.Unlock()
	if h != nil {
		switch {
		case liveSwitch(from, launch) && from.Model == launch.Model:
			return h, ""
		case liveSwitch(from, launch):
			m.setModel(s.ID, h, launch)
			m.mu.Lock()
			current := m.liveHost(s.ID)
			m.mu.Unlock()
			if current == h {
				return h, ""
			}
		default:
			// The profile was edited since the harness started.
			if m.dropHostIf(s.ID, h) {
				h.stop()
			}
		}
	}
	start, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	h, ready, problem := m.startHost(start, s, launch)
	if problem != "" {
		return nil, problem
	}
	if ready.Harness != s.Harness || ready.HarnessSession != s.HarnessSessionID || ready.Commands != nil || ready.PromptCapabilities != nil {
		m.noteHarnessReady(context.WithoutCancel(ctx), s.ID, ready)
	}
	m.mu.Lock()
	m.adoptHost(s.ID, s.ProjectID, h)
	m.holdHost(h)
	m.mu.Unlock()
	return h, ""
}

// runTurn sends the message to the session's harness and records what it
// reports until the turn ends.
func (m *Manager) runTurn(ctx context.Context, s Session, t *turn, state *turnState, launch protocol.StartRequest, text string, refs []FileReference, images []ImageAttachment) {
	h, problem := m.turnHost(ctx, s, launch)
	if problem != "" {
		if t.wasCancelled() {
			state.ended, state.stopReason = true, "cancelled"
			return
		}
		state.problem = problem
		return
	}
	if !t.attach(h) {
		state.ended, state.stopReason = true, "cancelled"
		return
	}
	ended := make(chan struct{})
	h.setSink(func(e protocol.Event) {
		if state.ended {
			return
		}
		state.handle(e)
		if state.ended {
			close(ended)
		}
	})
	// Clearing the sink waits for an event being handled, so the turn's
	// state is settled before it is recorded.
	defer h.setSink(nil)
	cmd := protocol.Command{
		Type:       protocol.CommandPrompt,
		Text:       text,
		References: referencesToProtocol(refs),
		Images:     imagesToProtocol(images),
	}
	if err := h.send(cmd); err != nil {
		h.setSink(nil)
		<-h.done
		state.problem = m.hostProblem(ctx, s, h.exit, "turn")
		return
	}
	// Only this goroutine can dispatch a cancel. Wait until the prompt was
	// written and finish the cancel write before another turn can reuse h.
	select {
	case <-t.cancelled:
		sent := make(chan struct{})
		go func() { defer close(sent); _ = h.send(protocol.Command{Type: protocol.CommandCancel}) }()
		select {
		case <-sent:
		case <-ctx.Done():
			if m.dropHostIf(s.ID, h) {
				h.kill()
			}
		}
	case <-ended:
		return
	case <-h.done:
	case <-ctx.Done():
	}
	select {
	case <-ended:
	case <-h.done:
		h.setSink(nil)
		if !state.ended {
			state.problem = m.hostProblem(ctx, s, h.exit, "turn")
		}
	case <-ctx.Done():
		h.setSink(nil)
		// The harness did not end the turn in time; start it afresh next time.
		if m.dropHostIf(s.ID, h) {
			h.kill()
		}
		switch {
		case state.ended:
		case t.wasCancelled():
			state.ended, state.stopReason = true, "cancelled"
		case m.ctx.Err() != nil:
			state.problem = "The server stopped during this turn."
		default:
			state.problem = fmt.Sprintf("The turn did not finish within %s.", turnTimeout)
		}
	}
}

// finishTurn records how the turn ended and frees the session for the next
// one. It holds m.mu while it records, so a new turn's events never come
// before this one's end.
func (m *Manager) finishTurn(id string, state *turnState) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), 10*time.Second)
	defer cancel()
	state.flush()
	state.settleTools()
	state.settleRequests()
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.turns, id)
	if h := m.liveHost(id); h != nil {
		m.armIdle(id, h)
	}
	if state.problem != "" {
		m.recordOrLog(ctx, id, Event{Type: EventError, Text: state.problem})
		state.stopReason = "error"
	}
	m.recordOrLog(ctx, id, Event{Type: EventTurnEnded, ItemID: state.turn.id, StopReason: state.stopReason})
	switch state.stopReason {
	case "cancelled":
		// The user stopped it; there is nothing to tell them.
	case "error":
		m.notify(state.session, NotifyTurnFailed, "The turn failed.")
	default:
		m.notify(state.session, NotifyTurnEnded, "The agent finished.")
		m.launchPRSync(state.session)
	}
}
