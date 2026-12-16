package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
)

// browserStreamWriteTimeout bounds writing one browser frame; a phone that
// cannot take a picture in this time is dropped and reconnects.
const browserStreamWriteTimeout = 15 * time.Second

// browserStream streams a session's browser: the latest state and picture,
// then each change. See BrowserStreamFrame and BrowserStreamMessage.
func (h sessionHandlers) browserStream(w http.ResponseWriter, r *http.Request) {
	viewer, ok := h.Sessions.(sessionBrowser)
	if !ok || viewer == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	mode := session.BrowserThumbnail
	if raw := r.URL.Query().Get("mode"); raw != "" {
		mode = session.BrowserMode(raw)
		if !mode.Valid() {
			WriteProblem(w, http.StatusBadRequest, "invalid_input")
			return
		}
	}
	conn, sess, ctx, cancel, ok := h.acceptSessionSocket(w, r)
	if !ok {
		return
	}
	defer cancel()
	defer conn.CloseNow()

	view, err := viewer.AttachBrowser(ctx, sess.ID, mode)
	if errors.Is(err, session.ErrBrowserNotRunning) {
		reason := NotRunning
		_ = writeBrowserFrame(ctx, conn, BrowserStreamFrame{Frame: Ended, Reason: &reason})
		_ = conn.Close(websocket.StatusNormalClosure, "browser not running")
		return
	}
	if err != nil {
		_ = conn.Close(wsCloseNotFound, "session not found")
		return
	}
	defer view.Close()

	// The client may switch modes; anything else ends the stream.
	readDone := make(chan error, 1)
	go func() {
		for {
			var msg BrowserStreamMessage
			if err := wsjson.Read(ctx, conn, &msg); err != nil {
				readDone <- err
				return
			}
			if msg.Type != Mode || msg.Mode == nil || !session.BrowserMode(*msg.Mode).Valid() {
				readDone <- nil
				return
			}
			view.SetMode(session.BrowserMode(*msg.Mode))
		}
	}()
	go func() {
		ticker := time.NewTicker(sessionStreamPing)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case err := <-readDone:
				if err == nil {
					_ = conn.Close(websocket.StatusPolicyViolation, "unexpected client message")
				}
				cancel()
				return
			case <-ticker.C:
				pingCtx, done := context.WithTimeout(ctx, sessionStreamWriteTimeout)
				err := conn.Ping(pingCtx)
				done()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	for {
		update, err := view.Next(ctx)
		if errors.Is(err, session.ErrBrowserViewEnded) {
			reason := SandboxStopped
			_ = writeBrowserFrame(ctx, conn, BrowserStreamFrame{Frame: Ended, Reason: &reason})
			_ = conn.Close(websocket.StatusNormalClosure, "browser view ended")
			return
		}
		if err != nil {
			if h.Stopping != nil && h.Stopping.Err() != nil {
				_ = conn.Close(websocket.StatusGoingAway, "server restarting")
			}
			return
		}
		var frame BrowserStreamFrame
		switch {
		case update.State != nil:
			frame = BrowserStreamFrame{Frame: State, State: browserStateView(*update.State)}
		case update.Frame != nil:
			f := update.Frame
			frame = BrowserStreamFrame{Frame: Image, Image: &BrowserImage{
				Tab: f.Tab, Width: f.Width, Height: f.Height, Time: f.Time, Data: f.JPEG,
			}}
		default:
			continue
		}
		if writeBrowserFrame(ctx, conn, frame) != nil {
			return
		}
	}
}

func writeBrowserFrame(ctx context.Context, conn *websocket.Conn, frame BrowserStreamFrame) error {
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	writeCtx, done := context.WithTimeout(ctx, browserStreamWriteTimeout)
	defer done()
	return conn.Write(writeCtx, websocket.MessageText, raw)
}

func browserStateView(st session.BrowserState) *BrowserState {
	out := &BrowserState{Running: st.Running, Tabs: make([]BrowserTab, 0, len(st.Tabs))}
	for _, t := range st.Tabs {
		out.Tabs = append(out.Tabs, BrowserTab{Id: t.ID, Url: t.URL, Title: t.Title})
	}
	if st.Active != "" {
		active := st.Active
		out.Active = &active
	}
	return out
}

// acceptSessionSocket authorizes a WebSocket for one of the owner's sessions
// and accepts it. The client authenticates with a Bearer header or, without
// one, with an auth message first. On failure it has answered the request or
// closed the socket and returns false.
func (h sessionHandlers) acceptSessionSocket(w http.ResponseWriter, r *http.Request) (*websocket.Conn, *session.Session, context.Context, context.CancelFunc, bool) {
	fail := func() (*websocket.Conn, *session.Session, context.Context, context.CancelFunc, bool) {
		return nil, nil, nil, nil, false
	}
	if !sameOriginRequest(r) {
		WriteProblem(w, http.StatusForbidden, "origin_forbidden")
		return fail()
	}
	if h.Identity == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return fail()
	}
	sessionID := chi.URLParam(r, "sessionId")
	if !nanoid.Valid(sessionID) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return fail()
	}
	var sess *session.Session
	if token, present := extractBearerToken(r); present {
		p, ok := h.authenticateToken(r.Context(), token)
		if !ok {
			w.Header().Set("WWW-Authenticate", `Bearer realm="mobius", error="invalid_token"`)
			WriteProblem(w, http.StatusUnauthorized, "invalid_credentials")
			return fail()
		}
		s, err := h.Sessions.Get(r.Context(), sessionID)
		if err != nil {
			h.fail(w, "get session for socket", err)
			return fail()
		}
		if s == nil || s.OwnerID != p.User.ID {
			WriteProblem(w, http.StatusNotFound, "not_found")
			return fail()
		}
		sess = s
	}

	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return fail()
	}
	conn.SetReadLimit(4096)
	ctx, cancel := context.WithCancel(r.Context())
	if h.Stopping != nil {
		stop := context.AfterFunc(h.Stopping, cancel)
		inner := cancel
		cancel = func() { stop(); inner() }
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
		p, ok := h.authenticateToken(ctx, strings.TrimSpace(msg.Token))
		if !ok {
			_ = conn.Close(wsCloseUnauthorized, "invalid credentials")
			cancel()
			return fail()
		}
		s, err := h.Sessions.Get(ctx, sessionID)
		if err != nil || s == nil || s.OwnerID != p.User.ID {
			_ = conn.Close(wsCloseNotFound, "session not found")
			cancel()
			return fail()
		}
		sess = s
	}
	return conn, sess, ctx, cancel, true
}
