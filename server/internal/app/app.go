package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/event"
	"github.com/soumajitgh/mobius/server/internal/httpserver"
	"github.com/soumajitgh/mobius/server/internal/identity"
	identitypostgres "github.com/soumajitgh/mobius/server/internal/identity/postgres"
	"github.com/soumajitgh/mobius/server/internal/runner"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/system"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

func Run(ctx context.Context, cfg config.Config, logger *zap.SugaredLogger) error {
	if cfg.WorkspaceRoot != "" {
		ping, cancel := context.WithTimeout(ctx, 5*time.Second)
		sandboxes, err := sandbox.NewDocker(ping, cfg.WorkspaceRoot)
		cancel()
		if err != nil {
			return fmt.Errorf("initialize sandbox: %w", err)
		}
		defer sandboxes.Close()
	}

	if cfg.RunnerURL != "" {
		probe, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := runner.CheckHealth(probe, cfg.RunnerURL)
		cancel()
		if err != nil {
			return fmt.Errorf("connect to sandbox runner: %w", err)
		}
		logger.Info("sandbox runner is healthy")
	}

	db, err := database.Open(*cfg.Database)
	if err != nil {
		return fmt.Errorf("initialize PostgreSQL: %w", err)
	}
	pool, err := db.DB()
	if err != nil {
		return fmt.Errorf("get PostgreSQL connection pool: %w", err)
	}
	defer pool.Close()

	ping, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = database.Check(ping, db)
	cancel()
	if err != nil {
		return fmt.Errorf("connect to PostgreSQL: %w", err)
	}
	provider, err := migrations.Provider(pool, nil)
	if err != nil {
		return fmt.Errorf("configure database migrations: %w", err)
	}
	applied, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply database migrations: %w", err)
	}
	if len(applied) > 0 {
		logger.Infow("applied database migrations", "count", len(applied))
	}
	identityService := identity.New(identitypostgres.New(db), cfg.Secret, logger)

	listener, err := net.Listen("tcp", cfg.Address())
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Address(), err)
	}
	defer listener.Close()
	return runListener(ctx, listener, cfg, identityService, logger)
}

func runListener(ctx context.Context, listener net.Listener, cfg config.Config, identityService *identity.Service, logger *zap.SugaredLogger) error {
	journal := event.New(cfg.EventRetention)
	service := system.New(journal, time.Now)
	stream := httpserver.NewStream(journal, api.WriteProblem)
	server := httpserver.New(httpserver.Router(service, journal, stream, identityService, cfg, logger), logger)

	if err := service.Start(); err != nil {
		return fmt.Errorf("initialize system: %w", err)
	}
	logger.Infof("HTTP server listening address=%s", listener.Addr())

	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()

	var serveErr error
	served := false
	select {
	case serveErr = <-done:
		served = true
	case <-ctx.Done():
	}
	service.Stop()
	stream.Stop()

	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	logger.Info("shutting down HTTP server")
	httpErr := server.Shutdown(shutdown)
	if httpErr != nil {
		_ = server.Close()
	}
	streamErr := stream.Wait(shutdown)
	if !served {
		serveErr = <-done
	}
	if errors.Is(serveErr, http.ErrServerClosed) {
		serveErr = nil
	}
	return errors.Join(serveErr, httpErr, streamErr)
}
