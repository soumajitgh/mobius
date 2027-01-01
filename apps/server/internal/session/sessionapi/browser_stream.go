package sessionapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

const browserStreamWriteTimeout = 15 * time.Second

func (h sessionHandlers) browserStream(w http.ResponseWriter, r *http.Request) {
	if h.browser == nil {
		rest.WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	mode := session.BrowserThumbnail
	if raw := r.URL.Query().Get("mode"); raw != "" {
		mode = session.BrowserMode(raw)
		if !mode.Valid() {
			rest.SendProblem(w, rest.Invalid(rest.FieldErrors{"mode": "invalid"}))
			return
		}
	}
	conn, sess, ctx, cancel, ok := h.acceptSessionSocket(w, r, "WS /api/v1/sessions/browser/stream")
	if !ok {
		return
	}
	defer cancel()
	defer conn.CloseNow()

	view, err := h.browser.AttachBrowser(ctx, sess.ID, mode)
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
