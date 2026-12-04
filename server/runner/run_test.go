package runner

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/runner/client"
	"github.com/stretchr/testify/require"
)

func TestRunnerListenerLifecycle(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	addr := listener.Addr().(*net.TCPAddr).AddrPort()
	cfg := Config{Port: addr.Port(), SandboxID: "sandbox-1", Generation: 2,
		ShutdownTimeout: time.Second, token: "lifecycle_token"}
	log := slog.New(slog.DiscardHandler)
	require.ErrorContains(t, Run(t.Context(), cfg, "127.0.0.1", log), "listen for Runner requests")

	c, err := client.New(netip.AddrPortFrom(addr.Addr(), addr.Port()), cfg.token, time.Second)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- serve(ctx, cfg, listener, log) }()
	require.NoError(t, c.Ready(t.Context()))
	require.NoError(t, c.Verify(t.Context(), cfg.SandboxID, cfg.Generation))
	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("Runner did not stop")
	}
	require.ErrorIs(t, c.Health(t.Context()), client.ErrTransport)
}

func TestRunnerClosedListenerFails(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, listener.Close())
	require.ErrorIs(t, serve(t.Context(), Config{}, listener, slog.New(slog.DiscardHandler)), net.ErrClosed)
}

func TestRunnerDrainsActiveRequests(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	log := &shutdownLog{entered: make(chan struct{}), release: make(chan struct{}), shutdown: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		done <- serve(ctx, Config{ShutdownTimeout: 2 * time.Second, token: "lifecycle_token"}, listener, slog.New(log))
	}()

	conn, err := net.Dial("tcp4", listener.Addr().String())
	require.NoError(t, err)
	defer conn.Close()
	req, err := http.NewRequest(http.MethodGet, "http://"+listener.Addr().String()+"/internal/v1/health", nil)
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer lifecycle_token")
	require.NoError(t, req.Write(conn))
	select {
	case <-log.entered:
	case <-time.After(time.Second):
		t.Fatal("request did not reach the Runner")
	}
	cancel()
	select {
	case <-log.shutdown:
	case <-time.After(time.Second):
		t.Fatal("shutdown did not start")
	}
	select {
	case err := <-done:
		t.Fatalf("Runner exited before the handler finished: %v", err)
	default:
	}
	close(log.release)
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(3 * time.Second):
		t.Fatal("Runner did not finish draining")
	}
}

type shutdownLog struct {
	entered, release, shutdown chan struct{}
}

func (*shutdownLog) Enabled(context.Context, slog.Level) bool { return true }
func (l *shutdownLog) WithAttrs([]slog.Attr) slog.Handler     { return l }
func (l *shutdownLog) WithGroup(string) slog.Handler          { return l }
func (l *shutdownLog) Handle(ctx context.Context, r slog.Record) error {
	switch r.Message {
	case "Runner HTTP request":
		close(l.entered)
		select {
		case <-l.release:
		case <-time.After(3 * time.Second):
		}
	case "Runner shutting down":
		close(l.shutdown)
	}
	return nil
}
