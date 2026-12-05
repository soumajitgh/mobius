package client

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/runner/protocol"
	runnerhttp "github.com/soumajitgh/mobius/server/runner/server"
	"github.com/stretchr/testify/require"
)

func newTestClient(t *testing.T, handler http.Handler, token string, timeout time.Duration) *Client {
	t.Helper()
	s := httptest.NewServer(handler)
	t.Cleanup(s.Close)
	client, err := New(s.Listener.Addr().(*net.TCPAddr).AddrPort(), token, timeout)
	require.NoError(t, err)
	return client
}

func TestRunnerClient(t *testing.T) {
	info := protocol.Info{SandboxID: "sandbox-abc", Generation: 2, RunnerVersion: "0.1.0", APIVersion: "v1"}
	var ready atomic.Bool
	r := runnerhttp.New(info, "secret_token", ready.Load, slog.New(slog.DiscardHandler))
	c := newTestClient(t, r, "secret_token", time.Second)
	require.NoError(t, c.Health(t.Context()))
	require.ErrorIs(t, c.Ready(t.Context()), ErrNotReady)
	ready.Store(true)
	require.NoError(t, c.Ready(t.Context()))
	got, err := c.Info(t.Context())
	require.NoError(t, err)
	require.Equal(t, info, got)
	require.NoError(t, c.Verify(t.Context(), info.SandboxID, info.Generation))
	require.ErrorIs(t, c.Verify(t.Context(), info.SandboxID, 1), ErrIdentity)
	require.ErrorIs(t, c.Verify(t.Context(), "unexpected-id", info.Generation), ErrIdentity)

	wrong := newTestClient(t, r, "wrong_token", time.Second)
	var response *ResponseError
	require.ErrorAs(t, wrong.Health(t.Context()), &response)
	require.Equal(t, http.StatusUnauthorized, response.Status)
}

func TestRunnerClientRejectsInvalidResponses(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"malformed", `{`},
		{"missing fields", `{"sandbox_id":"sandbox-abc"}`},
		{"trailing JSON", `{"sandbox_id":"sandbox-abc","generation":2,"runner_version":"0.1.0","api_version":"v1"}{}`},
		{"incompatible version", `{"sandbox_id":"sandbox-abc","generation":2,"runner_version":"0.1.0","api_version":"v2"}`},
		{"oversize", strings.Repeat(" ", maxResponseBytes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, tc.body)
			}), "secret_token", time.Second)
			require.ErrorIs(t, c.Verify(t.Context(), "sandbox-abc", 2), ErrProtocol)
		})
	}
}

func TestRunnerClientDoesNotFollowRedirects(t *testing.T) {
	var followed atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		followed.Store(true)
	}))
	defer target.Close()
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}), "secret_token", time.Second)
	require.ErrorIs(t, c.Health(t.Context()), ErrProtocol)
	require.False(t, followed.Load())
}

func TestRunnerClientTransportFailures(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		<-r.Context().Done()
	}), "secret_token", 100*time.Millisecond)
	require.ErrorIs(t, c.Health(t.Context()), context.DeadlineExceeded)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, c.Health(ctx), context.Canceled)

	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := server.Listener.Addr().(*net.TCPAddr).AddrPort()
	server.Close()
	disconnected, err := New(endpoint, "secret_token", time.Second)
	require.NoError(t, err)
	require.ErrorIs(t, disconnected.Health(t.Context()), ErrTransport)
}

func TestRunnerClientBoundsResponseHeaders(t *testing.T) {
	c := newTestClient(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Oversized", strings.Repeat("x", maxResponseBytes*2))
		fmt.Fprint(w, `{"status":"healthy"}`)
	}), "secret_token", time.Second)
	require.ErrorIs(t, c.Health(t.Context()), ErrTransport)
}
