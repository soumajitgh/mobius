package sessionapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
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

func (h sessionHandlers) authenticateToken(ctx context.Context, token string) (identity.Principal, error) {
	if h.Identity == nil {
		return identity.Principal{}, errors.New("identity service unavailable")
	}
	if token == "" {
		return identity.Principal{}, identity.ErrDenied
	}
	p, err := h.Identity.Authenticate(ctx, token)
	if err != nil {
		return identity.Principal{}, err
	}
	if !p.User.IsActive {
		return identity.Principal{}, identity.ErrDenied
	}
	return p, nil
}

// acceptSessionSocket authorizes a WebSocket for one of the owner's sessions
// and accepts it. Clients authenticate with an Authorization: Bearer header or,
// when omitted, a first-frame {"type":"auth","token":"..."} message. On
// success, the returned cancel func releases both the request context and
// active stream tracking.
func (h sessionHandlers) acceptSessionSocket(w http.ResponseWriter, r *http.Request, action string) (*websocket.Conn, *session.Session, context.Context, context.CancelFunc, bool) {
	fail := func() (*websocket.Conn, *session.Session, context.Context, context.CancelFunc, bool) {
		return nil, nil, nil, nil, false
	}
	originAllowed := h.OriginAllowed
	if originAllowed == nil {
		originAllowed = middleware.SameOrigin
	}
	if !originAllowed(r) {
		rest.WriteProblem(w, http.StatusForbidden, "origin_forbidden")
		return fail()
	}
	if h.Identity == nil {
		rest.WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return fail()
	}
	ready, err := h.Identity.Initialized(r.Context())
	if err != nil {
		rest.WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return fail()
	}
	if !ready {
		rest.WriteProblem(w, http.StatusConflict, "onboarding_required")
		return fail()
	}
	sessionID := chi.URLParam(r, "sessionId")
	if !nanoid.Valid(sessionID) {
		rest.WriteProblem(w, http.StatusNotFound, "not_found")
		return fail()
	}

	var (
		principal identity.Principal
		sess      *session.Session
	)
	if token, present := middleware.ExtractBearer(r); present {
		p, err := h.authenticateToken(r.Context(), token)
		if err != nil {
			if !errors.Is(err, identity.ErrDenied) {
				rest.WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
				return fail()
			}
			w.Header().Set("WWW-Authenticate", `Bearer realm="mobius", error="invalid_token"`)
			rest.WriteProblem(w, http.StatusUnauthorized, "invalid_credentials")
			return fail()
		}
		s, err := h.Sessions.Get(r.Context(), sessionID)
		if err != nil {
			rest.SendProblem(w, h.fail("get session for socket", err))
			return fail()
		}
		if s == nil || s.OwnerID != p.User.ID {
			rest.WriteProblem(w, http.StatusNotFound, "not_found")
			return fail()
		}
		principal = p
		sess = s
	}

	// Origin was already validated above via originAllowed (same-origin,
	// MOBIUS_SERVER_CORS_ORIGINS, or dev loopback).
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return fail()
	}
	conn.SetReadLimit(4096)

	ctx, baseCancel := context.WithCancel(r.Context())
	cancel := baseCancel
	if h.Stopping != nil {
		stop := context.AfterFunc(h.Stopping, baseCancel)
		cancel = func() {
			stop()
			baseCancel()
		}
	}

	if sess == nil {
		authCtx, authCancel := context.WithTimeout(ctx, sessionStreamAuthTimeout)
		var msg streamAuthMessage
		err := wsjson.Read(authCtx, conn, &msg)
		authCancel()
		if err != nil || msg.Type != "auth" {
			_ = conn.Close(wsCloseUnauthorized, "authentication required")
			cancel()
			return fail()
		}
		p, err := h.authenticateToken(ctx, strings.TrimSpace(msg.Token))
		if err != nil {
			if !errors.Is(err, identity.ErrDenied) {
				_ = conn.Close(websocket.StatusInternalError, "authentication unavailable")
			} else {
				_ = conn.Close(wsCloseUnauthorized, "invalid credentials")
			}
			cancel()
			return fail()
		}
		s, err := h.Sessions.Get(ctx, sessionID)
		if err != nil || s == nil || s.OwnerID != p.User.ID {
			_ = conn.Close(wsCloseNotFound, "session not found")
			cancel()
			return fail()
		}
		principal = p
		sess = s
	}

	h.Identity.RecordActivity(ctx, principal.Session, middleware.IP(r), action)
	untrack := h.Identity.TrackStream(principal.Session)
	prevCancel := cancel
	cancel = func() {
		untrack()
		prevCancel()
	}
	return conn, sess, ctx, cancel, true
}

func (h sessionHandlers) stream(w http.ResponseWriter, r *http.Request) {
	if h.Conversations == nil {
		rest.WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	var after int64
	if raw := r.URL.Query().Get("after"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			rest.WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
			return
		}
		after = parsed
	}

	conn, sess, ctx, cancel, ok := h.acceptSessionSocket(w, r, "WS /api/v1/sessions/stream")
	if !ok {
		return
	}
	defer cancel()
	defer conn.CloseNow()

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
		view := h.sessionView(*current, projectName)
		return writeFrame(SessionStreamFrame{Frame: Status, Session: &view})
	}

	snapView := h.sessionView(*sess, projectName)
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

var _ = json.Unmarshal
