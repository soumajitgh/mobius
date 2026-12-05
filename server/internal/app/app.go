package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/event"
	"github.com/soumajitgh/mobius/server/internal/httpserver"
	"github.com/soumajitgh/mobius/server/internal/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/system"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

type Application struct {
	db       *database.SQLite
	identity *identity.Service
	Projects *Projects
}

// Open prepares durable storage and wires the server-side services.
func Open(ctx context.Context, cfg config.Config, lookup func(string) (string, bool), logger *zap.SugaredLogger) (_ *Application, err error) {
	path, err := database.PrepareDataDir(cfg.DataDir)
	if err != nil {
		return nil, err
	}
	db, err := database.OpenSQLite(ctx, path)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = db.Pool.Close()
		}
	}()
	logger.Infow("opened SQLite database", "version", db.Version)

	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		return nil, fmt.Errorf("configure database migrations: %w", err)
	}
	applied, err := provider.Up(ctx)
	if err != nil {
		return nil, fmt.Errorf("apply SQLite migrations to %q: %w", path, err)
	}
	if len(applied) > 0 {
		logger.Infow("applied database migrations", "count", len(applied))
	}
	return &Application{
		db:       db,
		identity: identity.New(identitysqlite.New(db.DB), cfg.Secret, logger),
		Projects: NewProjects(db.DB, cfg.DataDir, lookup, logger),
	}, nil
}

func (a *Application) Close() error { return a.db.Pool.Close() }

func Run(ctx context.Context, cfg config.Config, logger *zap.SugaredLogger) error {
	application, err := Open(ctx, cfg, os.LookupEnv, logger)
	if err != nil {
		return err
	}
	defer application.Close()

	listener, err := net.Listen("tcp", cfg.Address())
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Address(), err)
	}
	defer listener.Close()
	return runListener(ctx, listener, cfg, application.identity, logger)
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
