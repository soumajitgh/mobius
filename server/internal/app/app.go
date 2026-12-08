package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/agent/environment"
	envsqlite "github.com/soumajitgh/mobius/server/internal/agent/environment/sqlite"
	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/event"
	"github.com/soumajitgh/mobius/server/internal/httpserver"
	"github.com/soumajitgh/mobius/server/internal/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/llm/filestore"
	"github.com/soumajitgh/mobius/server/internal/llm/providers"
	"github.com/soumajitgh/mobius/server/internal/llm/providers/chatgpt"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/runner"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/system"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

// StartupHook runs after dependencies and migrations initialize and before the HTTP listener starts.
type StartupHook func(context.Context) error

func Run(ctx context.Context, cfg config.Config, logger *zap.SugaredLogger, extraHooks ...StartupHook) error {
	llmStore, err := filestore.New(cfg.DataDir.LLMStorePath(), cfg.Secret)
	if err != nil {
		return fmt.Errorf("configure LLM store: %w", err)
	}
	if err := llmStore.Check(ctx); err != nil {
		return fmt.Errorf("open LLM store: %w", err)
	}
	llmService := llm.NewService(llmStore, providers.NewValidator(nil), chatgpt.New(nil))

	var sandboxes *sandbox.DockerSandbox
	if cfg.WorkspaceRoot != "" || cfg.EnvironmentBase != "" {
		ping, cancel := context.WithTimeout(ctx, 5*time.Second)
		if cfg.WorkspaceRoot != "" {
			sandboxes, err = sandbox.NewDocker(ping, cfg.WorkspaceRoot)
		} else {
			sandboxes, err = sandbox.NewEnvironmentDocker(ping)
		}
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

	path := cfg.DataDir.DatabasePath()
	if err := database.PrepareSQLite(path); err != nil {
		return err
	}
	db, err := database.OpenSQLite(ctx, path)
	if err != nil {
		return err
	}
	defer db.Pool.Close()
	logger.Infow("opened SQLite database", "version", db.Version)

	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		return fmt.Errorf("configure database migrations: %w", err)
	}
	applied, err := provider.Up(ctx)
	if err != nil {
		return fmt.Errorf("apply SQLite migrations to %q: %w", path, err)
	}
	if len(applied) > 0 {
		logger.Infow("applied database migrations", "count", len(applied))
	}
	if _, err := project.New(ctx, db.Pool, cfg.DataDir.ProjectsPath()); err != nil {
		return fmt.Errorf("initialize projects: %w", err)
	}
	identityStore := identitysqlite.New(db.DB)
	syncKeys := syncEnvironmentKeysHook(identityStore, llmStore, cfg.LLMEnvironment)
	identityService := identity.New(identityStore, cfg.Secret, logger, syncKeys)

	var environments *environment.Manager
	if cfg.EnvironmentBase != "" {

		base, err := environment.LoadBase(cfg.EnvironmentBase)
		if err != nil {
			return fmt.Errorf("load environment base: %w", err)
		}
		environments, err = environment.New(ctx, envsqlite.Store{DB: db.Pool}, sandboxes, environment.EinoModels(llmService), base, cfg.EnvironmentLimits)
		if err != nil {
			return fmt.Errorf("initialize environment agent: %w", err)
		}
		defer environments.Close()
	}
	var hooks []StartupHook
	if !cfg.Production && cfg.DevRootUser != nil {
		hooks = append(hooks, syncDevRootUserHook(identityService, *cfg.DevRootUser))
	}
	cfg.DevRootUser = nil
	hooks = append(hooks, extraHooks...)
	hooks = append(hooks, syncKeys)
	cfg.LLMEnvironment = llm.EnvironmentKeys{}
	if err := runStartupHooks(ctx, hooks); err != nil {
		return err
	}

	listener, err := net.Listen("tcp", cfg.Address())
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Address(), err)
	}
	defer listener.Close()
	return runListener(ctx, listener, cfg, identityService, llmService, environments, logger)
}

func runListener(ctx context.Context, listener net.Listener, cfg config.Config, identityService *identity.Service, llmService *llm.Service, environments *environment.Manager, logger *zap.SugaredLogger) error {
	journal := event.New(cfg.EventRetention)
	service := system.New(journal, time.Now)
	stream := httpserver.NewStream(journal, api.WriteProblem)
	server := httpserver.New(httpserver.Router(ctx, service, journal, stream, identityService, llmService, environments, cfg, logger), logger)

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

func runStartupHooks(ctx context.Context, hooks []StartupHook) error {
	for _, hook := range hooks {
		if hook == nil {
			continue
		}
		if err := hook(ctx); err != nil {
			return err
		}
	}
	return nil
}

func syncDevRootUserHook(identityService *identity.Service, root config.DevRootUser) StartupHook {
	return func(ctx context.Context) error {
		_, err := identityService.SyncRootUser(ctx, identity.BootstrapInput{
			Email:        root.Email,
			Password:     root.Password,
			Confirmation: root.Password,
		})
		if err != nil {
			var fields identity.Fields
			if errors.As(err, &fields) {
				return fmt.Errorf("sync development root user: %w (%v)", err, fields)
			}
			return fmt.Errorf("sync development root user: %w", err)
		}
		return nil
	}
}

func syncEnvironmentKeysHook(identityStore *identitysqlite.Store, llmStore *filestore.Store, keys llm.EnvironmentKeys) StartupHook {
	return func(ctx context.Context) error {
		var credentialOwner uuid.UUID
		if len(keys.Connections) != 0 {
			account, err := identityStore.Owner(ctx)
			if errors.Is(err, identity.ErrMissing) {
				return llmStore.SyncEnvironmentKeys(ctx, uuid.Nil, nil)
			} else if err != nil {
				return fmt.Errorf("look up environment credential owner: %w", err)
			}
			credentialOwner = account.ID
		}
		if err := llmStore.SyncEnvironmentKeys(ctx, credentialOwner, keys.Connections); err != nil {
			return fmt.Errorf("sync environment provider credentials: %w", err)
		}
		return nil
	}
}
