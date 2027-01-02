package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
)

const ioTimeout = 3 * time.Second

// SystemStream serves the system event journal over WebSockets.
type SystemStream struct {
	journal *event.Journal
	mu      sync.Mutex
	active  int
	stopped bool
	drained chan struct{}
}

func NewSystemStream(journal *event.Journal) *SystemStream {
	return &SystemStream{journal: journal, drained: make(chan struct{})}
}

func (s *SystemStream) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.stopped {
		s.stopped = true
		if s.active == 0 {
			close(s.drained)
		}
	}
}

func (s *SystemStream) Wait(ctx context.Context) error {
	select {
	case <-s.drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *SystemStream) reserve() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.active >= event.MaxSubscribers {
		return false
	}
	s.active++
	return true
}

func (s *SystemStream) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active--
	if s.stopped && s.active == 0 {
		close(s.drained)
	}
}

func (s *SystemStream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.serve(w, r, middleware.SameOrigin)
}

// Handler returns an HTTP handler that validates browser WebSocket Origin
// headers with originAllowed (defaulting to middleware.SameOrigin).
func (s *SystemStream) Handler(originAllowed func(*http.Request) bool) http.HandlerFunc {
	if originAllowed == nil {
		originAllowed = middleware.SameOrigin
	}
	return func(w http.ResponseWriter, r *http.Request) {
		s.serve(w, r, originAllowed)
	}
}

func (s *SystemStream) serve(w http.ResponseWriter, r *http.Request, originAllowed func(*http.Request) bool) {
	if !originAllowed(r) {
		httpkit.WriteProblem(w, http.StatusForbidden, "origin_forbidden")
		return
	}
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	id, after, err := event.ParseCursor(query)
	if queryErr != nil || err != nil || (after == nil) != (id == "") {
		httpkit.WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
		return
	}
	if !s.reserve() {
		httpkit.WriteProblem(w, http.StatusServiceUnavailable, "stream_unavailable")
		return
	}
	defer s.release()
	history, sub, err := s.journal.Subscribe(id, after)
	if err != nil {
		if errors.Is(err, event.ErrReset) {
			httpkit.WriteProblem(w, http.StatusConflict, "stream_reset")
		} else {
			httpkit.WriteProblem(w, http.StatusServiceUnavailable, "stream_unavailable")
		}
		return
	}
	defer s.journal.Unsubscribe(sub)

	// Origin was already validated above via originAllowed (same-origin,
	// MOBIUS_SERVER_CORS_ORIGINS, or dev loopback).
	conn, err := httpkit.AcceptSocket(w, r)
	if err != nil {
		return
	}
	conn.SetReadLimit(1024)
	ctx, cancel := context.WithCancel(r.Context())
	done := make(chan struct{})
	readResult := make(chan error, 1)
	go func() {
		defer close(done)
		_, _, err := conn.Read(ctx)
		readResult <- err
	}()
	defer func() {
		cancel()
		_ = conn.CloseNow()
		<-done
	}()
	peerFinished := func(err error) {
		if err == nil {
			_ = conn.Close(websocket.StatusPolicyViolation, "application messages are unsupported")
		}
	}
	closeStream := func() {
		_ = conn.Close(websocket.StatusGoingAway, "reconnect using the last applied cursor")
	}
	write := func(envelope event.Envelope) bool {
		deadline, release := context.WithTimeout(ctx, ioTimeout)
		defer release()
		return wsjson.Write(deadline, conn, envelope) == nil
	}

	for _, envelope := range history.Events {
		select {
		case err := <-readResult:
			peerFinished(err)
			return
		case <-sub.Done:
			closeStream()
			return
		default:
			if !write(envelope) {
				return
			}
		}
	}
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	for {
		select {
		case err := <-readResult:
			peerFinished(err)
			return
		case <-sub.Done:
			closeStream()
			return
		case envelope := <-sub.Events:
			if !write(envelope) {
				return
			}
		case <-ping.C:
			deadline, cancel := context.WithTimeout(ctx, ioTimeout)
			err := conn.Ping(deadline)
			cancel()
			if err != nil {
				return
			}
		}
	}
}
