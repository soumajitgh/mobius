package webui_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/soumajitgh/mobius/apps/server/internal/webui"
	"go.uber.org/zap"
)

func TestNewDevProxy(t *testing.T) {
	var gotPath, gotQuery, gotHost, gotForwardedHost string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotHost = r.Host
		gotForwardedHost = r.Header.Get("X-Forwarded-Host")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "<!doctype html><script src='/web/@vite/client'></script>")
	}))
	defer upstream.Close()

	proxy, err := webui.NewDevProxy(upstream.URL, zap.NewNop().Sugar())
	if err != nil {
		t.Fatalf("NewDevProxy: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/web/sessions/abc?tab=logs", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if gotPath != "/web/sessions/abc" || gotQuery != "tab=logs" {
		t.Errorf("upstream path/query = %q?%q, want /web/sessions/abc?tab=logs", gotPath, gotQuery)
	}
	if gotHost != strings.TrimPrefix(upstream.URL, "http://") {
		t.Errorf("upstream Host = %q, want %q", gotHost, strings.TrimPrefix(upstream.URL, "http://"))
	}
	if gotForwardedHost != "127.0.0.1:8080" {
		t.Errorf("X-Forwarded-Host = %q, want 127.0.0.1:8080", gotForwardedHost)
	}
	if !strings.Contains(rec.Body.String(), "/web/@vite/client") {
		t.Errorf("unexpected body: %q", rec.Body.String())
	}
}

func TestNewDevProxyWebSocket(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			Subprotocols:       []string{"vite-hmr"},
			InsecureSkipVerify: true,
		})
		if err != nil {
			t.Errorf("accept: %v", err)
			return
		}
		defer conn.CloseNow()
		msgType, payload, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		_ = conn.Write(r.Context(), msgType, append([]byte("hmr:"), payload...))
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}))
	defer upstream.Close()

	proxy, err := webui.NewDevProxy(upstream.URL, zap.NewNop().Sugar())
	if err != nil {
		t.Fatalf("NewDevProxy: %v", err)
	}
	frontend := httptest.NewServer(proxy)
	defer frontend.Close()

	ctx := context.Background()
	wsURL := "ws" + strings.TrimPrefix(frontend.URL, "http") + "/web/?token=abc"
	conn, resp, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{
		Subprotocols: []string{"vite-hmr"},
	})
	if err != nil {
		t.Fatalf("dial websocket: %v", err)
	}
	defer conn.CloseNow()
	if resp.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("ws status = %d, want 101", resp.StatusCode)
	}
	if err := conn.Write(ctx, websocket.MessageText, []byte("ping")); err != nil {
		t.Fatalf("write: %v", err)
	}
	_, msg, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(msg) != "hmr:ping" {
		t.Errorf("ws reply = %q, want hmr:ping", string(msg))
	}
}

func TestNewDevProxyUnavailable(t *testing.T) {
	upstream := httptest.NewServer(http.NewServeMux())
	target := upstream.URL
	upstream.Close()

	proxy, err := webui.NewDevProxy(target, zap.NewNop().Sugar())
	if err != nil {
		t.Fatalf("NewDevProxy: %v", err)
	}

	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8080/web/", nil)
	rec := httptest.NewRecorder()
	proxy.ServeHTTP(rec, req)

	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), target) {
		t.Errorf("error body = %q, want target %q", rec.Body.String(), target)
	}
}

func TestNewDevProxyInvalidTarget(t *testing.T) {
	for _, bad := range []string{"", "not-a-url", "ftp://localhost:5173"} {
		if _, err := webui.NewDevProxy(bad, nil); err == nil {
			t.Errorf("NewDevProxy(%q) succeeded, want error", bad)
		}
	}
}
