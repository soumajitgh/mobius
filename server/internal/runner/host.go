package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync/atomic"
	"time"

	acp "github.com/coder/acp-go-sdk"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/secretstore"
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

// SessionHost runs a session's harness until stdin closes: it reads a
// StartRequest line, opens or resumes the harness session, reports ready, and
// then runs the Command lines it reads, one turn at a time.
func SessionHost(ctx context.Context, stdin io.Reader, stdout io.Writer) error {
	adoptOrphans()
	defer reapDescendants()
	out := &emitter{enc: json.NewEncoder(stdout)}
	err := sessionHost(ctx, bufio.NewReaderSize(stdin, 64<<10), out, openHarness)
	if err != nil {
		out.emit(protocol.Event{Type: protocol.EventError, Error: err.Error()})
	}
	return err
}

// opener opens a session's harness; tests replace openHarness.
type opener func(ctx context.Context, req protocol.StartRequest, hooks harnessHooks) (*harness, error)

func sessionHost(ctx context.Context, input *bufio.Reader, out *emitter, open opener) error {
	var req protocol.StartRequest
	if err := readRequest(input, &req); err != nil {
		return err
	}
	out.setRedactor(secretstore.NewRedactor(requestSecretValues(req)...))
	// Updates replayed while the harness loads the session are already in
	// the transcript; only a running turn's updates are forwarded.
	var current atomic.Pointer[translator]
	perms := newPermissions(out)
	h, err := open(ctx, req, harnessHooks{
		updates: func(params json.RawMessage) {
			if t := current.Load(); t != nil {
				t.update(params)
			}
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
	out.emit(h.ready)

	commands := make(chan protocol.Command)
	go readCommands(input, commands)

	host := &sessionHostState{ctx: ctx, h: h, out: out, current: &current, perms: perms}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-h.process.exited:
			return errors.New("the harness exited")
		case <-h.process.conn.Done():
			return errors.New("the harness closed its connection")
		case <-host.turnDone:
			host.endTurn()
		case <-host.abandoned:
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

// sessionHostState is the host's command loop state. Only the loop touches
// it, except for the channels the turn goroutine closes.
type sessionHostState struct {
	ctx     context.Context
	h       *harness
	out     *emitter
	current *atomic.Pointer[translator]
	perms   *permissions

	// The running turn, if any.
	turnDone  chan struct{}
	stopTurn  context.CancelFunc
	cancelled bool
	abandoned chan struct{}
}

func (s *sessionHostState) running() bool { return s.stopTurn != nil }

func (s *sessionHostState) run(c protocol.Command) {
	switch c.Type {
	case protocol.CommandPrompt:
		if s.running() {
			s.out.emit(protocol.Event{Type: protocol.EventTurnEnded, Error: "a turn is already running"})
			return
		}
		s.startTurn(c.Text)
	case protocol.CommandCancel:
		s.cancel()
	case protocol.CommandPermissionReply:
		// An answer to a request that is no longer pending is dropped; the
		// server learns the outcome from permission_resolved.
		s.perms.reply(c.Item, c.Option)
	case protocol.CommandSetModel:
		if s.running() {
			s.out.emit(protocol.Event{Type: protocol.EventModelSet, Error: "a turn is running"})
			return
		}
		if c.Model == "" {
			s.out.emit(protocol.Event{Type: protocol.EventModelSet, Error: "no model was given"})
			return
		}
		ctx, cancel := context.WithTimeout(s.ctx, setModelTimeout)
		err := selectModel(ctx, s.h.process.conn, s.h.session, c.Model)
		cancel()
		if err != nil {
			s.out.emit(protocol.Event{Type: protocol.EventModelSet, Error: err.Error()})
			return
		}
		s.out.emit(protocol.Event{Type: protocol.EventModelSet, Model: c.Model})
	}
}

func (s *sessionHostState) startTurn(text string) {
	turn, stop := context.WithCancel(s.ctx)
	done := make(chan struct{})
	s.turnDone, s.stopTurn, s.cancelled = done, stop, false
	t := newTranslator(s.out)
	s.current.Store(t)
	go func() {
		defer close(done)
		response, err := acp.SendRequest[struct {
			StopReason string `json:"stopReason"`
		}](s.h.process.conn, turn, acp.AgentMethodSessionPrompt, map[string]any{
			"sessionId": s.h.session,
			"prompt":    []map[string]string{{"type": "text", "text": text}},
		})
		switch {
		case err != nil && turn.Err() != nil && s.ctx.Err() == nil:
			s.out.emit(protocol.Event{Type: protocol.EventTurnEnded, StopReason: "cancelled"})
		case err != nil:
			s.out.emit(protocol.Event{Type: protocol.EventTurnEnded, Error: describe(err).Error()})
		default:
			s.out.emit(protocol.Event{Type: protocol.EventTurnEnded, StopReason: response.StopReason})
		}
	}()
}

// cancel asks the harness to stop the turn. A harness that does not stop
// within cancelGrace leaves the host unusable, so the host then exits.
func (s *sessionHostState) cancel() {
	if !s.running() || s.cancelled {
		return
	}
	s.cancelled = true
	s.perms.cancelAll()
	_ = s.h.process.conn.SendNotification(s.ctx, acp.AgentMethodSessionCancel, map[string]string{"sessionId": s.h.session})
	abandoned := make(chan struct{})
	s.abandoned = abandoned
	done, stop := s.turnDone, s.stopTurn
	go func() {
		select {
		case <-done:
		case <-time.After(cancelGrace):
			stop()
			close(abandoned)
		}
	}()
}

func (s *sessionHostState) endTurn() {
	s.current.Store(nil)
	s.perms.cancelAll()
	s.stopTurn()
	s.turnDone, s.stopTurn, s.abandoned = nil, nil, nil
}

// shutdown cancels a running turn and waits briefly for it to end.
func (s *sessionHostState) shutdown() {
	if !s.running() {
		return
	}
	done := s.turnDone
	s.cancel()
	select {
	case <-done:
	case <-time.After(shutdownGrace):
	}
	s.stopTurn()
}

func requestSecretValues(req protocol.StartRequest) []string {
	vals := make([]string, 0, 1+len(req.Secrets)+len(req.Redact))
	if req.Key != "" {
		vals = append(vals, req.Key)
	}
	for _, v := range req.Secrets {
		if v != "" {
			vals = append(vals, v)
		}
	}
	vals = append(vals, req.Redact...)
	return vals
}
