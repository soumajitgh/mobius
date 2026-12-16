package httpserver

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/soumajitgh/mobius/server/internal/platform/event"
)

const ioTimeout = 3 * time.Second

type Stream struct {
	journal *event.Journal
	problem func(http.ResponseWriter, int, string)
	mu      sync.Mutex
	active  int
	stopped bool
	drained chan struct{}
}

func NewStream(journal *event.Journal, problem func(http.ResponseWriter, int, string)) *Stream {
	return &Stream{journal: journal, problem: problem, drained: make(chan struct{})}
}

func (s *Stream) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.stopped {
		s.stopped = true
		if s.active == 0 {
			close(s.drained)
		}
	}
}

func (s *Stream) Wait(ctx context.Context) error {
	select {
	case <-s.drained:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Stream) reserve() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || s.active >= event.MaxSubscribers {
		return false
	}
	s.active++
	return true
}

func (s *Stream) release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active--
	if s.stopped && s.active == 0 {
		close(s.drained)
	}
}

func sameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	origin, err := url.Parse(origins[0])
	if err != nil || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return origin.Scheme == scheme && strings.EqualFold(origin.Host, r.Host)
}

func (s *Stream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		s.problem(w, http.StatusForbidden, "origin_forbidden")
		return
	}
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	id, after, err := event.ParseCursor(query)
	if queryErr != nil || err != nil || (after == nil) != (id == "") {
		s.problem(w, http.StatusBadRequest, "invalid_cursor")
		return
	}
	if !s.reserve() {
		s.problem(w, http.StatusServiceUnavailable, "stream_unavailable")
		return
	}
	defer s.release()
	history, sub, err := s.journal.Subscribe(id, after)
	if err != nil {
		if errors.Is(err, event.ErrReset) {
			s.problem(w, http.StatusConflict, "stream_reset")
		} else {
			s.problem(w, http.StatusServiceUnavailable, "stream_unavailable")
		}
		return
	}
	defer s.journal.Unsubscribe(sub)

	conn, err := websocket.Accept(w, r, nil)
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
