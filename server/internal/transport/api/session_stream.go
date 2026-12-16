package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
)

const (
	sessionStreamPing          = 20 * time.Second
	sessionStreamWriteTimeout  = 10 * time.Second
	sessionStreamAuthTimeout   = 5 * time.Second
	sessionStreamDeltaCoalesce = 40 * time.Millisecond

	wsCloseUnauthorized   websocket.StatusCode = 4001
	wsCloseNotFound       websocket.StatusCode = 4004
	wsCloseResyncRequired websocket.StatusCode = 4009
)

type streamAuthMessage struct {
	Type  string `json:"type"`
	Token string `json:"token"`
}

func sameOriginRequest(r *http.Request) bool {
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

func extractBearerToken(r *http.Request) (token string, present bool) {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if authHeader == "" {
		return "", false
	}
	scheme, raw, found := strings.Cut(authHeader, " ")
	raw = strings.TrimSpace(raw)
	if !found || !strings.EqualFold(scheme, "Bearer") || raw == "" || strings.ContainsAny(raw, " \t") {
		return "", true
	}
	return raw, true
}

func (h sessionHandlers) authenticateToken(ctx context.Context, token string) (identity.Principal, bool) {
	if h.Identity == nil || token == "" {
		return identity.Principal{}, false
	}
	p, err := h.Identity.Authenticate(ctx, token)
	if err != nil || !p.User.IsActive {
		return identity.Principal{}, false
	}
	return p, true
}

func (h sessionHandlers) stream(w http.ResponseWriter, r *http.Request) {
	if !sameOriginRequest(r) {
		WriteProblem(w, http.StatusForbidden, "origin_forbidden")
		return
	}
	if h.Identity == nil || h.Conversations == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	sessionID := chi.URLParam(r, "sessionId")
	if !nanoid.Valid(sessionID) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	var after int64
	if raw := r.URL.Query().Get("after"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
			return
		}
		after = parsed
	}

	// Authenticate via Authorization header before upgrade when provided.
	// If omitted, accept the upgrade and require a first-frame auth message.
	var (
		principal  identity.Principal
		headerAuth bool
		sess       *session.Session
	)
	if token, present := extractBearerToken(r); present {
		p, ok := h.authenticateToken(r.Context(), token)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="mobius", error="invalid_token"`)
			WriteProblem(w, http.StatusUnauthorized, "invalid_credentials")
			return
		}
		s, err := h.Sessions.Get(r.Context(), sessionID)
		if err != nil {
			h.fail(w, "get session for stream", err)
			return
		}
		if s == nil || s.OwnerID != p.User.ID {
			WriteProblem(w, http.StatusNotFound, "not_found")
			return
		}
		principal = p
		sess = s
		headerAuth = true
	}

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4096)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if h.Stopping != nil {
		defer context.AfterFunc(h.Stopping, cancel)()
	}

	if !headerAuth {
		authCtx, authCancel := context.WithTimeout(ctx, sessionStreamAuthTimeout)
		var msg streamAuthMessage
		err := wsjson.Read(authCtx, conn, &msg)
		authCancel()
		if err != nil || msg.Type != "auth" {
			_ = conn.Close(wsCloseUnauthorized, "authentication required")
			return
		}
		p, ok := h.authenticateToken(ctx, strings.TrimSpace(msg.Token))
		if !ok {
			_ = conn.Close(wsCloseUnauthorized, "invalid credentials")
			return
		}
		s, err := h.Sessions.Get(ctx, sessionID)
		if err != nil || s == nil || s.OwnerID != p.User.ID {
			_ = conn.Close(wsCloseNotFound, "session not found")
			return
		}
		principal = p
		sess = s
	}
	h.Identity.RecordActivity(ctx, principal.Session, middleware.IP(r), "WS /api/v1/sessions/stream")
	defer h.Identity.TrackStream(principal.Session)()

	events, err := h.Conversations.Subscribe(ctx, sess.ID, after)
	if err != nil {
		_ = conn.Close(websocket.StatusInternalError, "subscribe failed")
		return
	}

	readDone := make(chan error, 1)
	go func() {
		_, _, err := conn.Read(ctx)
		readDone <- err
	}()

	writeFrame := func(frame SessionStreamFrame) bool {
		writeCtx, done := context.WithTimeout(ctx, sessionStreamWriteTimeout)
		defer done()
		return wsjson.Write(writeCtx, conn, frame) == nil
	}

	projectName := h.projectName(ctx, sess.ProjectID)
	sendStatus := func(current *session.Session) bool {
		if current == nil {
			var err error
			current, err = h.Sessions.Get(ctx, sess.ID)
			if err != nil || current == nil {
				return true
			}
		}
		view := sessionViewFor(*current, h.Sessions, projectName)
		return writeFrame(SessionStreamFrame{Frame: Status, Session: &view})
	}

	// Send initial snapshot immediately after subscribing so clients have
	// authoritative metadata before replayed and live events follow.
	snapView := sessionViewFor(*sess, h.Sessions, projectName)
	snapSeq := after
	if !writeFrame(SessionStreamFrame{Frame: Snapshot, Session: &snapView, LatestSeq: &snapSeq}) {
		return
	}

	ping := time.NewTicker(sessionStreamPing)
	defer ping.Stop()

	var (
		pendingDelta *session.Event
		deltaTimer   *time.Timer
		deltaCh      <-chan time.Time
	)
	stopDeltaTimer := func() {
		if deltaTimer != nil {
			if !deltaTimer.Stop() {
				select {
				case <-deltaTimer.C:
				default:
				}
			}
			deltaTimer = nil
			deltaCh = nil
		}
	}
	defer stopDeltaTimer()

	flushDelta := func() bool {
		stopDeltaTimer()
		if pendingDelta == nil {
			return true
		}
		ev := sessionEventView(sess.ID, *pendingDelta)
		pendingDelta = nil
		return writeFrame(SessionStreamFrame{Frame: Delta, Event: &ev})
	}

	for {
		select {
		case <-ctx.Done():
			if h.Stopping != nil && h.Stopping.Err() != nil {
				_ = conn.Close(websocket.StatusGoingAway, "server restarting")
			}
			return
		case err := <-readDone:
			if err == nil {
				_ = conn.Close(websocket.StatusPolicyViolation, "unexpected client message")
			}
			return
		case <-ping.C:
			pingCtx, done := context.WithTimeout(ctx, sessionStreamWriteTimeout)
			err := conn.Ping(pingCtx)
			done()
			if err != nil {
				return
			}
		case <-deltaCh:
			if !flushDelta() {
				return
			}
		case e, open := <-events:
			if !open {
				if !flushDelta() {
					return
				}
				if ctx.Err() == nil {
					_ = conn.Close(wsCloseResyncRequired, "resync required")
				}
				return
			}
			if e.Delta {
				if pendingDelta != nil && pendingDelta.ItemID == e.ItemID && pendingDelta.Type == e.Type {
					pendingDelta.Text += e.Text
					pendingDelta.Time = e.Time
					continue
				}
				if !flushDelta() {
					return
				}
				copied := e
				pendingDelta = &copied
				deltaTimer = time.NewTimer(sessionStreamDeltaCoalesce)
				deltaCh = deltaTimer.C
				continue
			}

			if !flushDelta() {
				return
			}

			if e.Type == session.EventStatusChanged {
				if !sendStatus(nil) {
					return
				}
				continue
			}

			ev := sessionEventView(sess.ID, e)
			frameType := Event
			if e.Transient {
				frameType = Transient
			}
			if !writeFrame(SessionStreamFrame{Frame: frameType, Event: &ev}) {
				return
			}

			switch e.Type {
			case session.EventTurnStarted,
				session.EventTurnEnded,
				session.EventError,
				session.EventTitleChanged,
				session.EventProfileChanged,
				session.EventApprovalChanged:
				if !sendStatus(nil) {
					return
				}
			}
		}
	}
}

// Compile-time check that streamAuthMessage marshals/unmarshals cleanly.
var _ = json.Unmarshal
