package runner

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/soumajitgh/mobius/server/runner/protocol"
	runnerhttp "github.com/soumajitgh/mobius/server/runner/server"
)

// Run serves the private API until ctx is canceled or the listener fails.
func Run(ctx context.Context, cfg Config, host string, log *slog.Logger) error {
	if host != "127.0.0.1" && host != "0.0.0.0" {
		return fmt.Errorf("Runner listen host must be 127.0.0.1 or 0.0.0.0")
	}
	var listen net.ListenConfig
	listener, err := listen.Listen(ctx, "tcp4", net.JoinHostPort(host, strconv.Itoa(int(cfg.Port))))
	if err != nil {
		return fmt.Errorf("listen for Runner requests: %w", err)
	}
	return serve(ctx, cfg, listener, log)
}

func serve(ctx context.Context, cfg Config, listener net.Listener, log *slog.Logger) error {
	defer listener.Close()
	if err := ctx.Err(); err != nil {
		return err
	}
	var ready atomic.Bool
	info := protocol.Info{
		SandboxID: cfg.SandboxID, Generation: cfg.Generation,
		RunnerVersion: protocol.RunnerVersion, APIVersion: protocol.APIVersion,
	}
	server := &http.Server{
		Handler:           runnerhttp.New(info, cfg.token, ready.Load, log),
		ReadHeaderTimeout: 3 * time.Second,
		ReadTimeout:       5 * time.Second,
		WriteTimeout:      5 * time.Second,
		IdleTimeout:       30 * time.Second,
		MaxHeaderBytes:    8 << 10,
	}
	done := make(chan error, 1)
	ready.Store(true)
	go func() { done <- server.Serve(listener) }()
	log.Info("Runner listening", "address", listener.Addr().String())
	select {
	case err := <-done:
		ready.Store(false)
		return err
	case <-ctx.Done():
		ready.Store(false)
	}
	log.Info("Runner shutting down")
	shutdown, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
	defer cancel()
	shutdownErr := server.Shutdown(shutdown)
	if shutdownErr != nil {
		shutdownErr = errors.Join(shutdownErr, server.Close())
	}
	serveErr := <-done
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(serveErr, shutdownErr)
}
