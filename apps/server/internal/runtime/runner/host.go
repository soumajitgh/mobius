package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/proc"
)

const (
	// cancelGrace is how long a cancelled turn may take to wind down before
	// the host gives up on the harness and exits.
	cancelGrace = 15 * time.Second
	// shutdownGrace is how long a shutdown waits for a running turn.
	shutdownGrace = 5 * time.Second
	// setModelTimeout bounds one model switch.
	setModelTimeout = 30 * time.Second
)

var errTooLarge = errors.New("request is too large")

// SessionHost runs a session's harness until stdin closes: it reads a
// StartRequest line, opens or resumes the harness session, reports ready, and
// then runs the Command lines it reads, one turn at a time.
func SessionHost(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	proc.AdoptOrphans()
	defer proc.ReapDescendants()
	out := &emitter{enc: json.NewEncoder(stdout)}
	err := sessionHost(ctx, bufio.NewReaderSize(stdin, 64<<10), out, openHarness)
	if err != nil {
		out.emit(protocol.Event{Type: protocol.EventError, Error: err.Error()})
	}
	return err
}

// opener opens a session's harness; tests replace openHarness.
type opener func(ctx context.Context, req protocol.StartRequest, hooks harnessHooks) (*harnessSession, error)

func sessionHost(ctx context.Context, input *bufio.Reader, out *emitter, open opener) error {
	var req protocol.StartRequest
	if err := readRequest(input, &req); err != nil {
		return err
	}
	out.setRedactor(secretstore.NewRedactor(harness.SecretValues(req)...))
	// Updates replayed while the harness loads the session are already in
	// the transcript; only a running turn's updates are forwarded, except for
	// available_commands_update which arrives right after session/new or
	// session/load and may also change between turns.
	var current atomic.Pointer[translator]
	var cmdMu sync.Mutex
	var startupCommands []protocol.AvailableCommand
	readySent := false
	perms := newPermissions(out)
	h, err := open(ctx, req, harnessHooks{
		updates: func(params json.RawMessage) {
			if cmds, ok := parseAvailableCommandsUpdate(params); ok {
				cmdMu.Lock()
				if !readySent {
					startupCommands = cmds
					cmdMu.Unlock()
					return
				}
				cmdMu.Unlock()
				out.emit(protocol.Event{Type: protocol.EventCommandsUpdated, Commands: cmds})
				return
			}
			if t := current.Load(); t != nil {
				t.update(params)
			}
		},
		browser: func(running bool) {
			out.emit(protocol.Event{Type: protocol.EventBrowser, Browser: &protocol.BrowserStatus{Running: running}})
		},
		// Only a running turn can ask; a request outside one is refused.
		permission: func(ctx context.Context, params json.RawMessage) any {
			t := current.Load()
			if t == nil {
				return refusePermission(params)
			}
			t.breakMessage()
			return perms.request(ctx, params)
		},
	})
	if err != nil {
		return err
	}
	defer h.close()
	cmdMu.Lock()
	if len(startupCommands) > 0 {
		h.ready.Commands = startupCommands
	}
	readySent = true
	cmdMu.Unlock()
	out.emit(h.ready)

	commands := make(chan protocol.Command)
	go readCommands(input, commands)

	host := &sessionHostState{ctx: ctx, h: h, out: out, current: &current, perms: perms}
	gone := h.gone()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-gone:
			return err
		case <-host.turn.finishedChan():
			host.endTurn()
		case <-host.turn.abandonedChan():
			return errors.New("the harness did not stop the cancelled turn")
		case c, open := <-commands:
			if !open || c.Type == protocol.CommandShutdown {
				host.shutdown()
				return nil
			}
			host.run(c)
		}
	}
}

// sessionHostState is the host's command loop state. Only the loop reads or
// changes it; a turn's goroutine reports through the turn's channels.
type sessionHostState struct {
	ctx     context.Context
	h       *harnessSession
	out     *emitter
	current *atomic.Pointer[translator]
	perms   *permissions
	// turn is the running turn, or nil.
	turn *turn
}

// turn is one prompt running in the harness.
type turn struct {
	// stop cancels the prompt request.
	stop context.CancelFunc
	// finished is closed once the prompt returns; ended is set before.
	finished chan struct{}
	ended    protocol.Event
	// cancelled is set once the turn was asked to stop.
	cancelled bool
	// abandoned is closed if a cancelled turn does not stop in time.
	abandoned chan struct{}
}

// finishedChan and abandonedChan return nil, which blocks forever in a
// select, when no turn is running.
func (t *turn) finishedChan() <-chan struct{} {
	if t == nil {
		return nil
	}
	return t.finished
}

func (t *turn) abandonedChan() <-chan struct{} {
	if t == nil {
		return nil
	}
	return t.abandoned
}

func (s *sessionHostState) run(c protocol.Command) {
	switch c.Type {
	case protocol.CommandPrompt:
		if s.turn != nil {
			s.out.emit(protocol.Event{Type: protocol.EventTurnEnded, Error: "a turn is already running"})
			return
		}
		s.startTurn(c.Text, c.References, c.Images)
	case protocol.CommandCancel:
		s.cancel()
	case protocol.CommandPermissionReply:
		// An answer to a request that is no longer pending is dropped; the
		// server learns the outcome from permission_resolved.
		s.perms.reply(c.Item, c.Option)
	case protocol.CommandSetModel:
		s.out.emit(s.setModel(c.Model))
	}
}

func (s *sessionHostState) setModel(model string) protocol.Event {
	switch {
	case s.turn != nil:
		return protocol.Event{Type: protocol.EventModelSet, Error: "a turn is running"}
	case model == "":
		return protocol.Event{Type: protocol.EventModelSet, Error: "no model was given"}
	}
	ctx, cancel := context.WithTimeout(s.ctx, setModelTimeout)
	defer cancel()
	if err := s.h.setModel(ctx, model); err != nil {
		return protocol.Event{Type: protocol.EventModelSet, Error: err.Error()}
	}
	return protocol.Event{Type: protocol.EventModelSet, Model: model}
}

func (s *sessionHostState) startTurn(text string, refs []protocol.FileReference, images []protocol.ImageAttachment) {
	ctx, stop := context.WithCancel(s.ctx)
	t := &turn{stop: stop, finished: make(chan struct{})}
	s.turn = t
	s.current.Store(newTranslator(s.out))
	go func() {
		defer close(t.finished)
		reason, err := s.h.prompt(ctx, text, refs, images)
		switch {
		case err != nil && ctx.Err() != nil && s.ctx.Err() == nil:
			t.ended = protocol.Event{Type: protocol.EventTurnEnded, StopReason: "cancelled"}
		case err != nil:
			t.ended = protocol.Event{Type: protocol.EventTurnEnded, Error: err.Error()}
		default:
			t.ended = protocol.Event{Type: protocol.EventTurnEnded, StopReason: reason}
		}
	}()
}

// cancel asks the harness to stop the turn. A harness that does not stop
// within cancelGrace leaves the host unusable, so the host then exits.
func (s *sessionHostState) cancel() {
	t := s.turn
	if t == nil || t.cancelled {
		return
	}
	t.cancelled = true
	s.perms.cancelAll()
	s.h.cancel(s.ctx)
	abandoned := make(chan struct{})
	t.abandoned = abandoned
	go func() {
		select {
		case <-t.finished:
		case <-time.After(cancelGrace):
			t.stop()
			close(abandoned)
		}
	}()
}

// endTurn clears the finished turn and then reports how it ended, so a
// command sent after turn_ended never finds the turn still running.
func (s *sessionHostState) endTurn() {
	t := s.turn
	s.turn = nil
	s.current.Store(nil)
	s.perms.cancelAll()
	t.stop()
	s.out.emit(t.ended)
}

// shutdown cancels a running turn and waits briefly for it to end.
func (s *sessionHostState) shutdown() {
	t := s.turn
	if t == nil {
		return
	}
	s.cancel()
	select {
	case <-t.finished:
		s.endTurn()
	case <-time.After(shutdownGrace):
		t.stop()
	}
}

// readRequest decodes the first line of input into req.
func readRequest(input *bufio.Reader, req any) error {
	var line []byte
	for {
		chunk, more, err := input.ReadLine()
		if err != nil {
			return fmt.Errorf("read request: %w", err)
		}
		line = append(line, chunk...)
		if len(line) > protocol.MaxRequestBytes {
			return errTooLarge
		}
		if !more {
			break
		}
	}
	if err := json.Unmarshal(line, req); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}
	return nil
}

// readCommands sends each command line until input ends.
func readCommands(input *bufio.Reader, commands chan<- protocol.Command) {
	defer close(commands)
	for {
		var c protocol.Command
		err := readRequest(input, &c)
		var syntax *json.SyntaxError
		var mistyped *json.UnmarshalTypeError
		switch {
		case err == nil:
			commands <- c
		case errors.As(err, &syntax), errors.As(err, &mistyped), errors.Is(err, errTooLarge):
			// A line that does not decode is skipped.
		default:
			// Input ended or broke.
			return
		}
	}
}
