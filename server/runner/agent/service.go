package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/server/runner/event"
	"github.com/soumajitgh/mobius/server/runner/protocol"
)

type Config struct {
	InitTimeout, SessionTimeout, CancelTimeout, TurnTimeout time.Duration
}

type Service struct {
	cfg     Config
	factory Factory
	spool   *event.Service
	life    context.Context
	cancel  context.CancelFunc

	mu             sync.Mutex
	state, failure string
	closed         bool
	current        *connection
	busy           chan struct{}
	active         *turn
	caps           protocol.Capabilities
	session        string
}

type connection struct {
	adapter Adapter
}

type turn struct {
	id                     string
	updates                chan Update
	stop                   chan struct{}
	done                   chan struct{}
	pressure               chan struct{}
	stopOnce, pressureOnce sync.Once
	finishing              bool // Protected by Service.mu.
}

func New(cfg Config, factory Factory, spool *event.Service) *Service {
	life, cancel := context.WithCancel(context.Background())
	return &Service{cfg: cfg, factory: factory, spool: spool, life: life, cancel: cancel, state: "uninitialized"}
}

func (s *Service) Status() protocol.AgentStatus {
	s.mu.Lock()
	status := protocol.AgentStatus{State: s.state, Failure: s.failure}
	if s.active != nil {
		status.ActiveTurnID = s.active.id
	}
	s.mu.Unlock()
	status.Spool = s.spool.Status()
	if id := s.spool.Session(); id != "" {
		status.Session = &protocol.Session{NativeID: id}
	}
	return status
}

func (s *Service) Capabilities() protocol.Capabilities {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.caps
}

func (s *Service) Initialize(request context.Context) (protocol.Capabilities, error) {
	s.mu.Lock()
	switch {
	case s.closed:
		s.mu.Unlock()
		return protocol.Capabilities{}, ErrUnavailable
	case s.busy != nil || s.active != nil:
		s.mu.Unlock()
		return protocol.Capabilities{}, ErrConflict
	case s.state == "initialized" || s.state == "ready":
		caps := s.caps
		s.mu.Unlock()
		return caps, nil
	case s.current != nil:
		s.mu.Unlock()
		return protocol.Capabilities{}, ErrUnavailable
	}
	c := &connection{}
	done := make(chan struct{})
	s.busy, s.state, s.failure = done, "initializing", ""
	s.mu.Unlock()

	ctx, cancel := s.operation(request, s.cfg.InitTimeout)
	defer cancel()
	adapter, err := s.factory(ctx, func(update Update) { s.enqueue(c, update) })
	if err == nil {
		c.adapter = adapter
	}
	var caps protocol.Capabilities
	if err == nil {
		caps, err = adapter.Initialize(ctx)
	}
	s.mu.Lock()
	if err == nil && s.closed {
		err = ErrUnavailable
	}
	if err == nil {
		err = s.spool.Publish(event.EventTurn("agent.initialized", "", caps))
	}
	if err == nil {
		s.current, s.caps, s.state = c, caps, "initialized"
		s.endOperation(done)
		s.mu.Unlock()
		go s.watch(c)
		return caps, nil
	}
	s.state, s.failure = "failed", "initialization_failed"
	_ = s.spool.Publish(event.EventTurn("agent.failed", "", protocol.TurnOutcome{Failure: s.failure}))
	s.mu.Unlock()
	if c.adapter != nil {
		err = errors.Join(err, s.stopAdapter(c))
	}
	s.mu.Lock()
	s.endOperation(done)
	s.mu.Unlock()
	return protocol.Capabilities{}, errors.Join(ErrUnavailable, err)
}

func (s *Service) operation(parent context.Context, budget time.Duration) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithTimeout(parent, budget)
	stop := context.AfterFunc(s.life, cancel)
	return ctx, func() { stop(); cancel() }
}

// endOperation releases the lifecycle slot while the caller holds mu.
func (s *Service) endOperation(done chan struct{}) {
	close(done)
	s.busy = nil
}

func (s *Service) watch(c *connection) {
	select {
	case <-s.life.Done():
		return
	case <-c.adapter.Done():
	}
	s.mu.Lock()
	if s.current != c || s.closed || s.state == "failed" {
		s.mu.Unlock()
		return
	}
	if s.active != nil {
		s.mu.Unlock()
		// runTurn observes the same connection closure and records the outcome.
		return
	}
	s.state, s.failure = "failed", "agent_disconnected"
	_ = s.spool.Publish(event.EventTurn("agent.failed", "", protocol.TurnOutcome{Failure: s.failure}))
	s.mu.Unlock()
	s.retire(c)
}

func (s *Service) stopAdapter(c *connection) error {
	ctx, cancel := context.WithTimeout(context.Background(), s.cfg.CancelTimeout)
	defer cancel()
	return c.adapter.Shutdown(ctx)
}

func (s *Service) retire(c *connection) {
	err := s.stopAdapter(c)
	s.mu.Lock()
	if s.current == c {
		if err != nil {
			s.failure = "process_cleanup_failed"
		} else {
			s.current, s.session, s.caps = nil, "", protocol.Capabilities{}
		}
	}
	s.mu.Unlock()
}

func (s *Service) Session(ctx context.Context, resume string) (protocol.Session, error) {
	if resume != "" && !protocol.ValidID(resume) {
		return protocol.Session{}, ErrInvalid
	}
	s.mu.Lock()
	if s.closed || s.current == nil {
		s.mu.Unlock()
		return protocol.Session{}, ErrUnavailable
	}
	existing := s.spool.Session()
	if s.state == "ready" && s.active == nil && s.busy == nil && (resume == "" || resume == s.session) {
		id := s.session
		s.mu.Unlock()
		return protocol.Session{NativeID: id}, nil
	}
	if s.state != "initialized" || s.busy != nil || s.active != nil ||
		(existing != "" && (resume == "" || existing != resume)) {
		s.mu.Unlock()
		return protocol.Session{}, ErrConflict
	}
	c, done := s.current, make(chan struct{})
	s.busy = done
	s.mu.Unlock()

	ctx, cancel := s.operation(ctx, s.cfg.SessionTimeout)
	defer cancel()
	var session protocol.Session
	var err error
	kind := "session.ready"
	if resume == "" {
		session, err = c.adapter.CreateSession(ctx)
	} else {
		kind = "session.resumed"
		session, err = c.adapter.ResumeSession(ctx, resume)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.endOperation(done)
	if s.closed || s.current != c || s.state != "initialized" {
		return protocol.Session{}, ErrUnavailable
	}
	if err != nil {
		if errors.Is(err, ErrProtocol) || errors.Is(err, ErrModelPolicy) {
			// An unconfirmed session creation must not be retried on this connection.
			s.state, s.failure = "failed", "session_outcome_unknown"
			if errors.Is(err, ErrModelPolicy) {
				s.failure = "model_policy_failed"
			}
			_ = s.spool.Publish(event.EventTurn("agent.failed", "", protocol.TurnOutcome{Failure: s.failure}))
			go s.retire(c)
		}
		return protocol.Session{}, err
	}
	if err := s.spool.Publish(event.EventTurn(kind, "", session)); err != nil {
		s.state, s.failure = "failed", "session_persistence_failed"
		go s.retire(c)
		return protocol.Session{}, err
	}
	s.state, s.session, s.failure = "ready", session.NativeID, ""
	s.caps.ModelSelection = true
	return session, nil
}

func validateTurn(request protocol.TurnRequest) (string, error) {
	if !protocol.ValidID(request.TurnID) || len(request.Content) == 0 || len(request.Content) > 64 {
		return "", ErrInvalid
	}
	size, hasText := 0, false
	for _, c := range request.Content {
		if c.Type != "text" || !utf8.ValidString(c.Text) {
			return "", ErrInvalid
		}
		size += len(c.Text)
		hasText = hasText || strings.TrimSpace(c.Text) != ""
	}
	if size > protocol.MaxPromptBytes || !hasText {
		return "", ErrInvalid
	}
	raw, err := json.Marshal(request.Content)
	if err != nil {
		return "", ErrInvalid
	}
	digest := sha256.Sum256(raw)
	return hex.EncodeToString(digest[:]), nil
}

func (s *Service) StartTurn(request protocol.TurnRequest) (protocol.Turn, error) {
	digest, err := validateTurn(request)
	if err != nil {
		return protocol.Turn{}, err
	}
	if old, ok, err := s.spool.Lookup(request.TurnID, digest); ok {
		return old, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok, err := s.spool.Lookup(request.TurnID, digest); ok {
		return old, err
	}
	if s.closed || s.current == nil || s.state == "failed" {
		return protocol.Turn{}, ErrUnavailable
	}
	if s.state != "ready" || s.active != nil || s.busy != nil {
		return protocol.Turn{}, ErrConflict
	}
	accepted, err := s.spool.Accept(request.TurnID, digest)
	if err != nil {
		return protocol.Turn{}, err
	}
	t := &turn{id: request.TurnID, updates: make(chan Update, 128), stop: make(chan struct{}),
		done: make(chan struct{}), pressure: make(chan struct{})}
	s.active, s.state, s.failure = t, "running", ""
	go s.runTurn(s.current, t, s.session, request.Content)
	return accepted, nil
}

func (s *Service) Turn(id string) (protocol.Turn, error) {
	if !protocol.ValidID(id) {
		return protocol.Turn{}, ErrInvalid
	}
	result, ok, err := s.spool.Lookup(id, "")
	if !ok {
		return protocol.Turn{}, ErrNotFound
	}
	return result, err
}

func (s *Service) Interrupt(id string) error {
	if !protocol.ValidID(id) {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.active == nil || s.active.id != id {
		return ErrConflict
	}
	s.active.stopOnce.Do(func() { close(s.active.stop) })
	return nil
}

func (s *Service) enqueue(c *connection, update Update) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.active
	if s.current != c || t == nil || t.finishing || update.SessionID != s.session {
		return
	}
	// Callbacks feed a bounded queue and never wait on disk.
	if len(update.Text) <= protocol.MaxPromptBytes {
		select {
		case t.updates <- update:
			return
		default:
		}
	}
	t.pressureOnce.Do(func() { close(t.pressure) })
}

func (s *Service) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.closed = true
	t, busy, c := s.active, s.busy, s.current
	if t != nil {
		t.stopOnce.Do(func() { close(t.stop) })
	}
	s.mu.Unlock()
	// Reserve most of the Runner's remaining budget for process and spool cleanup.
	grace := s.cfg.CancelTimeout
	if deadline, ok := ctx.Deadline(); ok {
		grace = min(grace, time.Until(deadline)/4)
	}
	if t != nil {
		wait, release := context.WithTimeout(ctx, grace)
		select {
		case <-t.done:
		case <-wait.Done():
		}
		release()
	}
	s.cancel()
	var err error
	if c != nil {
		err = c.adapter.Shutdown(ctx)
	}
	if busy != nil {
		select {
		case <-busy:
		case <-ctx.Done():
			err = errors.Join(err, ctx.Err())
		}
	}
	if t != nil {
		select {
		case <-t.done:
		case <-ctx.Done():
			err = errors.Join(err, ctx.Err())
		}
	}
	if c != nil {
		// The turn terminal event was committed first.
		err = errors.Join(err, s.spool.Publish(event.EventTurn("agent.stopped", "", struct{}{})))
	}
	return err
}
