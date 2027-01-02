package app

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"runtime"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	gitgitea "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/gitea"
	gitgithub "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/github"
	gitgitlab "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/gitlab"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/drafts"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/providers"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/providers/antigravity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/providers/chatgpt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/providers/claude"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/push"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox/docker"
	"github.com/soumajitgh/mobius/apps/server/migrations"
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
	projects, err := project.New(ctx, db.DB, cfg.DataDir.ProjectsPath())
	if err != nil {
		return fmt.Errorf("initialize projects: %w", err)
	}
	gitService, err := gitprovider.New(db.DB, cfg.Secret, gitprovider.NewRegistry(
		gitgithub.New(nil),
		gitgitlab.New(nil),
		gitgitea.New(nil),
	))
	if err != nil {
		return fmt.Errorf("configure Git providers: %w", err)
	}
	secretStore, err := secretstore.New(db.DB, cfg.Secret)
	if err != nil {
		return fmt.Errorf("configure secret store: %w", err)
	}
	secretRegistry := secretstore.NewRegistry(secretStore, gitService.SecretSource())
	identityStore := identitysqlite.New(db.DB)
	syncKeys := syncEnvironmentKeysHook(identityStore, llmService, cfg.LLMEnvironment)
	syncGit := syncGitTokensHook(identityStore, gitService, cfg.GitEnvironment, cfg.GitHosts, logger)
	identityService := identity.New(identityStore, cfg.Secret, logger, syncKeys, syncGit)

	// Docker is required: every session runs in its own sandbox container.
	ping, cancel := context.WithTimeout(ctx, 5*time.Second)
	engine, err := docker.New(ping)
	cancel()
	if err != nil {
		return fmt.Errorf("session sandboxes require Docker Engine on this host: %w", err)
	}
	defer engine.Close()
	workspace, err := project.NewWorkspace(cfg.DataDir.ProjectsPath())
	if err != nil {
		return err
	}
	sandboxes, err := sandbox.New(sandboxStoreAdapter{db: db.DB}, workspace, engine, cfg.SandboxLimits, cfg.SandboxImages)
	if err != nil {
		return err
	}
	claudeCLI := claude.New(cfg.DataDir.ClaudeLoginsPath(), sandboxes)
	antigravityCLI := antigravity.New(cfg.DataDir.AntigravityLoginsPath(), sandboxes)
	llmService.CLIs = map[string]llm.CLILogin{llm.ProviderClaude: claudeCLI, llm.ProviderAntigravity: antigravityCLI}
	sandboxes.UseHarnesses(cfg.DataDir.HarnessesPath())
	sandboxes.UseLogins(sandbox.Logins{
		Roots:      []string{cfg.DataDir.ClaudeLoginsPath(), cfg.DataDir.AntigravityLoginsPath()},
		ForProfile: llmService.ProfileLogin,
	})
	// Stop every running session container owned by this server on shutdown,
	// after sessions.Close finishes active turns and before engine.Close.
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := sandboxes.StopAll(stopCtx); err != nil {
			logger.Warnw("stop session containers on shutdown", "error", err)
		}
	}()
	recovery, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = sandboxes.Recover(recovery)
	cancel()
	if err != nil {
		logger.Warnw("remove orphan session containers", "error", err)
	}
	harnesses, err := harness.New(ctx, harness.Options{
		DB: db.DB, Root: cfg.DataDir.HarnessesPath(), Sandbox: sandboxes, CheckRequest: session.CheckRequest, Logger: logger,
	})
	if err != nil {
		return fmt.Errorf("initialize harness versions: %w", err)
	}
	program := func(kind, name string) func() (string, func()) {
		return func() (string, func()) {
			version, release := harnesses.Acquire(kind)
			return protocol.HarnessBinary(kind, version, name), release
		}
	}
	claudeCLI.Program = program(session.HarnessClaude, "claude")
	antigravityCLI.Program = program(session.HarnessAntigravity, "antigravity")
	devices := push.NewDevices(db.DB)
	var notifier session.Notifier
	if cfg.ExpoPush {
		expo := push.NewExpo(ctx, devices, push.ExpoURL, logger)
		defer expo.Close()
		notifier = pushNotifierAdapter{expo: expo}
	}
	// The collector only reads host counters and Docker stats; it never runs commands.
	collector := monitoring.New(monitoring.Options{
		DataDir: cfg.DataDir.ProjectsPath(), Containers: sandboxMetricsAdapter{metrics: sandboxes.Metrics()}, CPULimit: cfg.SandboxLimits.CPUs,
		Store: monitoring.NewStore(db.DB), Logger: logger,
	})
	sessions, err := session.New(ctx, db.DB, session.Options{
		TaskHost: &session.TaskHost{Latest: collector.Latest, Cores: runtime.GOMAXPROCS(0), SandboxCPUs: cfg.SandboxLimits.CPUs, SandboxBytes: cfg.SandboxLimits.MemoryBytes},
		Runtime:  sandboxes, Workspace: workspace, Projects: projects, Git: gitService,
		GitIdentity: identityStore.GitIdentity,
		Secrets:     secretRegistry, Profiles: llmService, Versions: harnesses,
		TitleGenerator:   drafts.NewEinoTitleGenerator(llmService, llmService.WorkflowDefaults()),
		PRDraftGenerator: prDraftAdapter{gen: drafts.NewEinoPRDraftGenerator(llmService, llmService.WorkflowDefaults())},
		Notifier:         notifier, Logger: logger,
	})
	if err != nil {
		return err
	}
	// Closing cancels running turns and records them before the database closes.
	defer sessions.Close()
	llmService.ClearSessionModel = sessions.ClearSessionModel

	restore, cancel := context.WithTimeout(ctx, 5*time.Second)
	err = collector.Restore(restore)
	cancel()
	if err != nil {
		logger.Warnw("restore metric history", "error", err)
	}
	collecting, stopCollecting := context.WithCancel(ctx)
	collected := make(chan struct{})
	go func() {
		defer close(collected)
		collector.Run(collecting)
	}()
	// Stop before the database closes so the last minute is saved.
	defer func() {
		stopCollecting()
		<-collected
	}()
	updating, stopUpdating := context.WithCancel(ctx)
	updated := make(chan struct{})
	go func() {
		defer close(updated)
		harnesses.Run(updating)
	}()
	// Stop before the database and the Docker client close.
	defer func() {
		stopUpdating()
		<-updated
	}()
	pruning, stopPruning := context.WithCancel(ctx)
	pruned := make(chan struct{})
	go func() {
		defer close(pruned)
		runDatabaseRetention(pruning, identityStore, sessions, logger)
	}()
	// Stop before the database closes.
	defer func() {
		stopPruning()
		<-pruned
	}()
	var hooks []StartupHook
	if !cfg.Production && cfg.DevRootUser != nil {
		hooks = append(hooks, syncDevRootUserHook(identityService, *cfg.DevRootUser))
	}
	cfg.DevRootUser = nil
	hooks = append(hooks, extraHooks...)
	hooks = append(hooks, syncKeys, syncGit)
	cfg.LLMEnvironment = llm.EnvironmentKeys{}
	cfg.GitEnvironment = nil
	if err := runStartupHooks(ctx, hooks); err != nil {
		return err
	}

	listener, err := net.Listen("tcp", cfg.Address())
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.Address(), err)
	}
	defer listener.Close()
	return runListener(ctx, listener, restapi.Services{
		Config: cfg, Logger: logger,
		Identity: identityService, LLM: llmService, Git: gitService,
		Projects: projects, Sessions: sessions, Conversations: sessions,
		SandboxImages: sandboxes, Harnesses: harnesses, Monitor: collector,
	})
}

// runListener serves the API on listener until ctx ends. It adds the system
// status and its event journal, which live as long as the listener, to services.
func runListener(ctx context.Context, listener net.Listener, services restapi.Services) error {
	logger := services.Logger
	journal := event.New(services.Config.EventRetention)
	status := system.New(journal, time.Now)
	stream := restapi.NewSystemStream(journal)
	services.Journal, services.System, services.SystemStream = journal, status, stream
	server := restapi.NewServer(restapi.Router(ctx, services), logger)

	if err := status.Start(); err != nil {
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
	status.Stop()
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

func syncEnvironmentKeysHook(identityStore *identitysqlite.Store, llmService *llm.Service, keys llm.EnvironmentKeys) StartupHook {
	return func(ctx context.Context) error {
		var credentialOwner uuid.UUID
		if len(keys.Connections) != 0 {
			account, err := identityStore.Owner(ctx)
			if errors.Is(err, identity.ErrMissing) {
				return llmService.SyncEnvironmentKeys(ctx, uuid.Nil, nil)
			} else if err != nil {
				return fmt.Errorf("look up environment credential owner: %w", err)
			}
			credentialOwner = account.ID
		}
		if err := llmService.SyncEnvironmentKeys(ctx, credentialOwner, keys.Connections); err != nil {
			return fmt.Errorf("sync environment provider credentials: %w", err)
		}
		return nil
	}
}

// syncGitTokensHook stores Git provider tokens from server variables for the
// sole account. It runs at startup and after onboarding. A token the provider
// refuses or cannot verify is logged and shown in Settings without stopping
// the server.
func syncGitTokensHook(identityStore *identitysqlite.Store, git *gitprovider.Service, tokens gitprovider.EnvironmentTokens, hosts gitprovider.EnvironmentHosts, logger *zap.SugaredLogger) StartupHook {
	return func(ctx context.Context) error {
		owner := uuid.Nil
		if len(tokens) != 0 {
			account, err := identityStore.Owner(ctx)
			if err != nil && !errors.Is(err, identity.ErrMissing) {
				return fmt.Errorf("look up environment Git token owner: %w", err)
			}
			if err == nil {
				owner = account.ID
			}
		}
		synced, err := git.SyncEnvironmentWithHosts(ctx, owner, tokens, hosts)
		if err != nil {
			return fmt.Errorf("sync environment Git provider tokens: %w", err)
		}
		for _, c := range synced {
			variable := gitprovider.EnvironmentVariable(c.Provider)
			if c.Problem == nil {
				logger.Infow("synced Git provider token from the environment", "provider", c.Provider, "variable", variable, "login", c.Login)
				continue
			}
			logger.Warnw("environment Git provider token is not verified", "provider", c.Provider, "variable", variable, "status", c.Status, "reason", c.Problem.Error())
		}
		return nil
	}
}

const (
	retentionInterval       = time.Hour
	revokedSessionRetention = 7 * 24 * time.Hour
	terminalTaskRetention   = 30 * 24 * time.Hour
)

func runDatabaseRetention(ctx context.Context, identityStore *identitysqlite.Store, sessions *session.Manager, logger *zap.SugaredLogger) {
	prune := func() {
		now := time.Now().UTC()
		if _, err := identityStore.PruneSessions(ctx, now, now.Add(-revokedSessionRetention)); err != nil && ctx.Err() == nil {
			logger.Warnw("prune expired auth sessions", "error", err)
		}
		if _, err := sessions.PruneTasks(ctx, now.Add(-terminalTaskRetention)); err != nil && ctx.Err() == nil {
			logger.Warnw("prune terminal agent tasks", "error", err)
		}
	}
	prune()
	ticker := time.NewTicker(retentionInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			prune()
		}
	}
}
