package harness

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	gitgitea "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/gitea"
	gitgitlab "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/gitlab"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// App is an isolated, full-stack Mobius API server wired against a real
// migrated SQLite database, encrypted stores, and the production restapi
// middleware/router pipeline. External edges (Docker sandboxes, LLM network
// validators, harness release registries, container metrics) are replaced with
// programmable fakes.
type App struct {
	Server  *httptest.Server
	Config  config.Config
	Secret  string
	DataDir config.DataDir
	DB      *gorm.DB

	Journal      *event.Journal
	System       *system.Service
	SystemStream *restapi.SystemStream
	Identity     *identity.Service
	LLM          *llm.Service
	Git          *gitprovider.Service
	Projects     project.Manager
	Workspace    project.Workspace
	Sessions     *session.Manager
	Harnesses    *harness.Service
	Monitor      *monitoring.Collector

	Clock          *FakeClock
	Runner         *FakeRunner
	SandboxImages  *FakeSandboxCatalog
	HarnessSandbox *FakeHarnessSandbox
	HarnessSource  *FakeHarnessSource
	LLMValidator   *FakeLLMValidator
	ChatGPT        *FakeChatGPTAuth
	Containers     *FakeContainers

	cancel context.CancelFunc
}

type options struct {
	configMutators []func(*config.Config)
	logger         *zap.SugaredLogger
	skipStart      bool
	sandboxImages  []sandbox.ImageStatus
	runnerScript   RunnerScript
	gitProviders   []gitprovider.Provider
	prDrafter      session.PRDraftGenerator
	startTime      time.Time
	taskHost       *session.TaskHost
}

// Option customizes a test App instance.
type Option func(*options)

// WithProduction enables production mode (HTTPS enforcement, strict CORS, no /docs).
func WithProduction() Option {
	return func(o *options) {
		o.configMutators = append(o.configMutators, func(cfg *config.Config) {
			cfg.Production = true
		})
	}
}

// WithTrustedProxy configures a trusted reverse-proxy CIDR for X-Forwarded-* headers.
func WithTrustedProxy(cidr string) Option {
	return func(o *options) {
		o.configMutators = append(o.configMutators, func(cfg *config.Config) {
			cfg.Proxy = netip.MustParsePrefix(cidr)
		})
	}
}

// WithCORSOrigins configures allowed cross-origin browser origins.
func WithCORSOrigins(origins ...string) Option {
	return func(o *options) {
		o.configMutators = append(o.configMutators, func(cfg *config.Config) {
			cfg.CORSOrigins = append([]string(nil), origins...)
		})
	}
}

// WithDevAutolink enables the development auto-pairing endpoint.
func WithDevAutolink() Option {
	return func(o *options) {
		o.configMutators = append(o.configMutators, func(cfg *config.Config) {
			cfg.DevAutolink = true
		})
	}
}

// WithEventRetention sets the system event journal ring buffer size.
func WithEventRetention(n int) Option {
	return func(o *options) {
		o.configMutators = append(o.configMutators, func(cfg *config.Config) {
			cfg.EventRetention = n
		})
	}
}

// WithNotStarted leaves system.Service unstarted so tests can observe pre-ready state.
func WithNotStarted() Option {
	return func(o *options) {
		o.skipStart = true
	}
}

// WithSandboxImages configures the sandbox images exposed by the fake catalog.
func WithSandboxImages(images ...sandbox.ImageStatus) Option {
	return func(o *options) {
		o.sandboxImages = append([]sandbox.ImageStatus(nil), images...)
	}
}

// WithRunnerScript sets the script executed by FakeRunner on ExecSession calls.
func WithRunnerScript(script RunnerScript) Option {
	return func(o *options) {
		o.runnerScript = script
	}
}

// WithGitProviders overrides the Git hosting provider adapters registered with gitprovider.Service.
func WithGitProviders(providers ...gitprovider.Provider) Option {
	return func(o *options) {
		o.gitProviders = append([]gitprovider.Provider(nil), providers...)
	}
}

// WithConfig applies an arbitrary modification to config.Config before router wiring.
func WithConfig(fn func(*config.Config)) Option {
	return func(o *options) {
		o.configMutators = append(o.configMutators, fn)
	}
}

// WithLogger sets the Zap logger used by services and HTTP middleware.
func WithLogger(logger *zap.SugaredLogger) Option {
	return func(o *options) {
		o.logger = logger
	}
}

// WithStartTime pins the initial FakeClock timestamp.
func WithStartTime(at time.Time) Option {
	return func(o *options) {
		o.startTime = at
	}
}

// New boots a fresh, isolated Mobius API server for a single test and registers
// deterministic teardown via t.Cleanup.
func New(t *testing.T, opts ...Option) *App {
	t.Helper()

	cfgOpts := options{
		logger:    zap.NewNop().Sugar(),
		startTime: time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfgOpts)
		}
	}

	dataDir, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatalf("create test data dir: %v", err)
	}

	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatalf("generate test secret: %v", err)
	}

	cfg := config.Config{
		Secret:         secret,
		Host:           "127.0.0.1",
		Port:           0,
		EventRetention: event.MaxRetention,
		DataDir:        dataDir,
		SandboxLimits:  sandbox.DefaultLimits(),
	}
	for _, mutate := range cfgOpts.configMutators {
		mutate(&cfg)
	}

	ctx, cancel := context.WithCancel(context.Background())

	dbPath := dataDir.DatabasePath()
	if err := database.PrepareSQLite(dbPath); err != nil {
		cancel()
		t.Fatalf("prepare SQLite: %v", err)
	}
	db, err := database.OpenSQLite(ctx, dbPath)
	if err != nil {
		cancel()
		t.Fatalf("open SQLite: %v", err)
	}
	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("configure migrations: %v", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("apply SQLite migrations: %v", err)
	}

	llmStore, err := filestore.New(dataDir.LLMStorePath(), cfg.Secret)
	if err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("configure LLM store: %v", err)
	}
	if err := llmStore.Check(ctx); err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("check LLM store: %v", err)
	}

	llmValidator := NewFakeLLMValidator()
	chatGPT := NewFakeChatGPTAuth()
	llmService := llm.NewService(llmStore, llmValidator, chatGPT)

	projects, err := project.New(ctx, db.DB, dataDir.ProjectsPath())
	if err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("initialize projects: %v", err)
	}
	workspace, err := project.NewWorkspace(dataDir.ProjectsPath())
	if err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("initialize workspace: %v", err)
	}

	gitProviders := cfgOpts.gitProviders
	if len(gitProviders) == 0 {
		gitProviders = []gitprovider.Provider{
			NewFakeGitProvider(),
			gitgitlab.New(offlineClient),
			gitgitea.New(offlineClient),
		}
	}
	gitService, err := gitprovider.New(db.DB, cfg.Secret, gitprovider.NewRegistry(gitProviders...))
	if err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("configure Git provider service: %v", err)
	}

	secretStore, err := secretstore.New(db.DB, cfg.Secret)
	if err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("configure secret store: %v", err)
	}
	secretRegistry := secretstore.NewRegistry(secretStore, gitService.SecretSource())

	identityStore := identitysqlite.New(db.DB)
	identityService := identity.New(identityStore, cfg.Secret, cfgOpts.logger)

	clock := NewFakeClock(cfgOpts.startTime)
	runnerFake := NewFakeRunner(cfgOpts.runnerScript)
	sandboxCatalog := NewFakeSandboxCatalog(cfgOpts.sandboxImages...)
	harnessSandbox := NewFakeHarnessSandbox()
	harnessSource := NewFakeHarnessSource()
	containers := NewFakeContainers()

	harnesses, err := harness.New(ctx, harness.Options{
		DB:           db.DB,
		Root:         dataDir.HarnessesPath(),
		Sandbox:      harnessSandbox,
		CheckRequest: session.CheckRequest,
		Source:       harnessSource,
		Logger:       cfgOpts.logger,
		Now:          clock.Now,
	})
	if err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("initialize harness service: %v", err)
	}

	collector := monitoring.New(monitoring.Options{
		DataDir:    dataDir.ProjectsPath(),
		Containers: containers,
		CPULimit:   cfg.SandboxLimits.CPUs,
		Store:      monitoring.NewStore(db.DB),
		Logger:     cfgOpts.logger,
		Clock:      clock.Now,
	})

	taskHost := cfgOpts.taskHost
	if taskHost == nil {
		taskHost = &session.TaskHost{
			Latest:       collector.Latest,
			Cores:        runtime.GOMAXPROCS(0),
			SandboxCPUs:  cfg.SandboxLimits.CPUs,
			SandboxBytes: cfg.SandboxLimits.MemoryBytes,
		}
	}
	sessions, err := session.New(ctx, db.DB, session.Options{
		TaskHost:    taskHost,
		Runtime:     runnerFake,
		Workspace:   workspace,
		Projects:    projects,
		Git:         gitService,
		GitIdentity: identityStore.GitIdentity,
		Secrets:     secretRegistry,
		Profiles:    llmService,
		Versions:    harnesses,
		Logger:      cfgOpts.logger,

		PRDraftGenerator: cfgOpts.prDrafter,
	})
	if err != nil {
		_ = db.Close()
		cancel()
		t.Fatalf("initialize session manager: %v", err)
	}
	llmService.ClearSessionModel = sessions.ClearSessionModel

	journal := event.New(cfg.EventRetention)
	status := system.New(journal, clock.Now)
	stream := restapi.NewSystemStream(journal)

	if !cfgOpts.skipStart {
		if err := status.Start(); err != nil {
			sessions.Close()
			_ = db.Close()
			cancel()
			t.Fatalf("start system service: %v", err)
		}
	}

	router := restapi.Router(ctx, restapi.Services{
		Config:        cfg,
		Logger:        cfgOpts.logger,
		System:        status,
		Journal:       journal,
		SystemStream:  stream,
		Identity:      identityService,
		LLM:           llmService,
		Git:           gitService,
		Projects:      projects,
		Sessions:      sessions,
		Conversations: sessions,
		SandboxImages: sandboxCatalog,
		Harnesses:     harnesses,
		Monitor:       collector,
	})
	server := httptest.NewServer(router)

	stop := func() {
		cancel()
		status.Stop()
		stream.Stop()
		server.Close()
		waitCtx, waitCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer waitCancel()
		_ = stream.Wait(waitCtx)
		sessions.Close()
		_ = db.Close()
	}
	// The testing package keeps the cleanups of parallel tests until the whole run
	// ends. Without dropping stop, every app would stay in memory until then.
	t.Cleanup(func() {
		stop()
		stop = nil
	})

	return &App{
		Server:         server,
		Config:         cfg,
		Secret:         base64.StdEncoding.EncodeToString(cfg.Secret),
		DataDir:        dataDir,
		DB:             db.DB,
		Journal:        journal,
		System:         status,
		SystemStream:   stream,
		Identity:       identityService,
		LLM:            llmService,
		Git:            gitService,
		Projects:       projects,
		Workspace:      workspace,
		Sessions:       sessions,
		Harnesses:      harnesses,
		Monitor:        collector,
		Clock:          clock,
		Runner:         runnerFake,
		SandboxImages:  sandboxCatalog,
		HarnessSandbox: harnessSandbox,
		HarnessSource:  harnessSource,
		LLMValidator:   llmValidator,
		ChatGPT:        chatGPT,
		Containers:     containers,
		cancel:         cancel,
	}
}

// Client returns an unauthenticated HTTP test client pointed at this App.
func (a *App) Client() *Client {
	return newClient(a.Server.Client(), a.Server.URL)
}

// StartSystem marks the system service ready and publishes system.started.
func (a *App) StartSystem(t *testing.T) {
	t.Helper()
	if err := a.System.Start(); err != nil {
		t.Fatalf("start system service: %v", err)
	}
}

// StopSystem marks the system service not ready and closes journal subscriptions.
func (a *App) StopSystem() {
	a.System.Stop()
}

// BeginShutdown cancels the server's context as a stop signal does, while the
// HTTP server still answers requests.
func (a *App) BeginShutdown() { a.cancel() }
