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
	"github.com/soumajitgh/mobius/server/internal/realtime"
	"github.com/soumajitgh/mobius/server/internal/system"
	systempostgres "github.com/soumajitgh/mobius/server/internal/system/postgres"
	"go.uber.org/zap"
)

func Run(ctx context.Context, cfg config.Config, logger *zap.SugaredLogger) error {
	if cfg.Database != nil {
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
		err = systempostgres.Check(ping, db)
		cancel()
		if err != nil {
			return fmt.Errorf("connect to PostgreSQL: %w", err)
		}
		logger.Info("connected to PostgreSQL")
	}

	listener, err := net.Listen("tcp", cfg.Address())
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Address(), err)
	}
	defer listener.Close()
	return runListener(ctx, listener, cfg.EventRetention, logger)
}

func runListener(ctx context.Context, listener net.Listener, retention int, logger *zap.SugaredLogger) error {
	journal := event.New(retention)
	service := system.New(journal, time.Now)
	stream := realtime.New(journal, api.WriteProblem)
	server := httpserver.New(httpserver.Router(service, journal, stream, logger), logger)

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
