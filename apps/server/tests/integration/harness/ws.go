package harness

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// WSConn wraps a coder/websocket connection with timeout-bounded test helpers.
type WSConn struct {
	Conn *websocket.Conn
}

// DialWS opens a WebSocket connection to path and returns any handshake HTTP
// response and error so callers can assert rejected upgrades.
func (a *App) DialWS(t *testing.T, path string, headers http.Header) (*WSConn, *Response, error) {
	t.Helper()

	wsURL := "ws" + strings.TrimPrefix(a.Server.URL, "http") + path
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		HTTPClient: a.Server.Client(),
		HTTPHeader: headers,
	})
	var wrappedResp *Response
	if resp != nil {
		var raw []byte
		if resp.Body != nil {
			raw, _ = io.ReadAll(resp.Body)
			_ = resp.Body.Close()
		}
		wrappedResp = &Response{
			Method:     http.MethodGet,
			Path:       path,
			StatusCode: resp.StatusCode,
			Header:     resp.Header.Clone(),
			Body:       raw,
		}
	}
	if err != nil {
		return nil, wrappedResp, err
	}
	ws := &WSConn{Conn: conn}
	t.Cleanup(func() {
		_ = conn.CloseNow()
	})
	return ws, wrappedResp, nil
}

// MustDialWS opens a WebSocket connection or fails the test immediately.
func (a *App) MustDialWS(t *testing.T, path string, headers http.Header) *WSConn {
	t.Helper()
	ws, resp, err := a.DialWS(t, path, headers)
	if err != nil {
		if resp != nil {
			t.Fatalf("dial WS %s failed (status=%d): %v; body=%s", path, resp.StatusCode, err, string(resp.Body))
		}
		t.Fatalf("dial WS %s failed: %v", path, err)
	}
	return ws
}

// ReadJSON reads a single JSON frame into dst within timeout.
func (w *WSConn) ReadJSON(t *testing.T, timeout time.Duration, dst any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	if err := wsjson.Read(ctx, w.Conn, dst); err != nil {
		t.Fatalf("read WebSocket JSON frame: %v", err)
	}
}

// WriteText sends a text message on the WebSocket within timeout.
func (w *WSConn) WriteText(t *testing.T, timeout time.Duration, msg string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	if err := w.Conn.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		t.Fatalf("write WebSocket text frame: %v", err)
	}
}

// ExpectClose waits for the peer to close the WebSocket and returns the close status code.
func (w *WSConn) ExpectClose(t *testing.T, timeout time.Duration) websocket.StatusCode {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	defer cancel()
	for {
		_, _, err := w.Conn.Read(ctx)
		if err != nil {
			return websocket.CloseStatus(err)
		}
	}
}

// Close closes the WebSocket cleanly with StatusNormalClosure.
func (w *WSConn) Close() {
	_ = w.Conn.Close(websocket.StatusNormalClosure, "test complete")
}
