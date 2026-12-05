package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/workspace"
	"github.com/soumajitgh/mobius/server/migrations"
	"github.com/soumajitgh/mobius/server/runner/agent/opencode"
	"github.com/soumajitgh/mobius/server/runner/protocol"
	runnerhttp "github.com/soumajitgh/mobius/server/runner/server"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestProjectsUpgradeAndRestart(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	path, err := database.PrepareDataDir(root)
	require.NoError(t, err)
	db, err := database.OpenSQLite(ctx, path)
	require.NoError(t, err)
	logger := zap.NewNop().Sugar()
	migrator, err := migrations.Provider(db.Pool, nil)
	require.NoError(t, err)
	_, err = migrator.UpTo(ctx, 20261205000000)
	require.NoError(t, err)

	identityStore := identitysqlite.New(db.DB)
	identityService := identity.New(identityStore, make([]byte, 32), logger)
	const email = "admin@example.org"
	const password = "test-only password"
	require.NoError(t, identityService.Bootstrap(ctx, identity.BootstrapInput{
		Email: email, Password: password, Confirmation: password,
	}))
	user, err := identityStore.ByEmail(ctx, email)
	require.NoError(t, err)
	_, err = migrator.Up(ctx)
	require.NoError(t, err)
	other := insertProjectUser(t, db)
	owner := user.ID

	env := map[string]string{deploymentEnv: "test", opencode.ModelBaseURLEnv: "https://example.org",
		opencode.ModelIDEnv: "model", opencode.ModelKeyEnv: "model-key-fixture"}
	lookup := func(key string) (string, bool) { value, ok := env[key]; return value, ok }
	projects := NewProjects(db.DB, root, lookup, logger)

	for _, raw := range []string{"/tmp/repo", "https://user:secret@example.org/repo", "https://example.org/repo?",
		"https://example.org/repo#", "https://127.0.0.1/repo", "https://git.localhost/repo"} {
		_, err := projects.Workspaces.Create(ctx, owner, workspace.CreateInput{Name: "example", RepositoryURL: &raw})
		require.ErrorIs(t, err, workspace.ErrInvalidInput)
	}
	branch := "feature/one"
	_, err = projects.Workspaces.Create(ctx, owner, workspace.CreateInput{Name: "example", Branch: &branch})
	require.ErrorIs(t, err, workspace.ErrInvalidInput)
	repo := "https://example.org/repo"
	for _, bad := range []string{"-option", "main..other", "foo/.private", "refs/a.lock"} {
		_, err := projects.Workspaces.Create(ctx, owner, workspace.CreateInput{Name: "example", RepositoryURL: &repo, Branch: &bad})
		require.ErrorIs(t, err, workspace.ErrInvalidInput)
	}
	project, err := projects.Workspaces.Create(ctx, owner, workspace.CreateInput{Name: " example ", RepositoryURL: &repo, Branch: &branch})
	require.NoError(t, err)
	require.Equal(t, "example", project.Name)
	require.Equal(t, workspace.Pending, project.Status)
	list, err := projects.Sessions.ListForWorkspace(ctx, owner, project.ID, 0, 0)
	require.NoError(t, err)
	require.NotNil(t, list)
	require.Empty(t, list)
	_, err = projects.Workspaces.GetForUser(ctx, other, project.ID)
	require.ErrorIs(t, err, workspace.ErrNotFound)
	_, err = projects.Sessions.Create(ctx, other, session.CreateInput{WorkspaceID: project.ID})
	require.ErrorIs(t, err, workspace.ErrNotFound)
	_, err = projects.Sessions.ListForWorkspace(ctx, other, project.ID, 0, 0)
	require.ErrorIs(t, err, workspace.ErrNotFound)
	_, err = projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: project.ID, Provider: "other"})
	require.ErrorIs(t, err, sandbox.ErrUnsupported)
	_, err = projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: project.ID, SandboxProfileID: "other"})
	require.ErrorIs(t, err, sandbox.ErrInvalidSpec)
	env[profileEnabledEnv] = "false"
	_, err = projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: project.ID})
	require.ErrorIs(t, err, sandbox.ErrUnsupported)
	delete(env, profileEnabledEnv)

	first, err := projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: project.ID})
	require.NoError(t, err)
	second, err := projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: project.ID})
	require.NoError(t, err)
	require.Equal(t, session.OpenCode, first.Provider)
	require.Equal(t, session.DefaultProfile, first.SandboxProfileID)
	require.Equal(t, session.Created, first.Status)
	require.Nil(t, first.ProviderSessionID)
	_, err = projects.Sessions.GetForUser(ctx, other, first.ID)
	require.ErrorIs(t, err, session.ErrNotFound)
	_, err = db.Pool.ExecContext(ctx, `INSERT INTO agent_sessions
		(id,user_id,workspace_id,provider,sandbox_profile_id,created_at,updated_at)
		VALUES (?,?,?,'opencode','default',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, uuid.New(), other, project.ID)
	require.ErrorContains(t, err, "FOREIGN KEY")
	require.NoError(t, db.Pool.Close())

	application, err := Open(ctx, config.Config{DataDir: root, Secret: make([]byte, 32)}, lookup, logger)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, application.Close()) })
	db = application.db
	projects = application.Projects
	_, err = application.identity.Login(ctx,
		identity.LoginInput{Email: email, Password: password}, "test", "127.0.0.1", false)
	require.NoError(t, err)
	list, err = projects.Sessions.ListForWorkspace(ctx, owner, project.ID, 0, 0)
	require.NoError(t, err)
	require.Len(t, list, 2)
	prepared, err := projects.Allocations.Prepare(ctx, owner, first.ID)
	require.NoError(t, err)
	another, err := projects.Allocations.Prepare(ctx, owner, second.ID)
	require.NoError(t, err)
	require.Equal(t, prepared.WorkspaceDir, another.WorkspaceDir)
	require.NotEqual(t, prepared.SessionDir, another.SessionDir)
	require.Equal(t, first.ID, prepared.Session.ID)
	require.Equal(t, workspace.Pending, prepared.Workspace.Status)
	require.Equal(t, sandbox.NetworkPrivate, prepared.Profile.Network)
	require.NoDirExists(t, prepared.SessionDir)
	delete(env, opencode.ModelKeyEnv)
	_, err = projects.Allocations.Reserve(ctx, owner, first.ID)
	require.ErrorContains(t, err, opencode.ModelKeyEnv)
	var rows int
	require.NoError(t, db.Pool.QueryRowContext(ctx, "SELECT count(*) FROM sandboxes").Scan(&rows))
	require.Zero(t, rows)
}

func TestWorkspaceReservationAndRecovery(t *testing.T) {
	ctx := t.Context()
	root, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	path, err := database.PrepareDataDir(root)
	require.NoError(t, err)
	db, err := database.OpenSQLite(ctx, path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Pool.Close()) })
	migrator, err := migrations.Provider(db.Pool, nil)
	require.NoError(t, err)
	_, err = migrator.Up(ctx)
	require.NoError(t, err)
	owner := insertProjectUser(t, db)
	env := map[string]string{deploymentEnv: "test", opencode.ModelBaseURLEnv: "https://example.org",
		opencode.ModelIDEnv: "model", opencode.ModelKeyEnv: "model-key-fixture", "MOBIUS_SANDBOX_CPU_MILLICORES": "500"}
	lookup := func(key string) (string, bool) { value, ok := env[key]; return value, ok }
	projects := NewProjects(db.DB, root, lookup, zap.NewNop().Sugar())
	project, err := projects.Workspaces.Create(ctx, owner, workspace.CreateInput{Name: "test"})
	require.NoError(t, err)
	first, err := projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: project.ID})
	require.NoError(t, err)
	second, err := projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: project.ID})
	require.NoError(t, err)

	type reservation struct {
		record sandbox.Allocation
		err    error
	}
	start := make(chan struct{})
	results := make(chan reservation, 2)
	for _, id := range []uuid.UUID{first.ID, second.ID} {
		go func() {
			<-start
			record, err := projects.Allocations.Reserve(ctx, owner, id)
			results <- reservation{record, err}
		}()
	}
	close(start)
	var record sandbox.Allocation
	var conflicts int
	for range 2 {
		result := <-results
		switch {
		case result.err == nil:
			record = result.record
		case errors.Is(result.err, sandbox.ErrConflict):
			conflicts++
		default:
			t.Fatal(result.err)
		}
	}
	require.Equal(t, 1, conflicts)
	require.EqualValues(t, 1, record.Generation)
	require.EqualValues(t, 500, record.ProfileSnapshot.Resources.CPUMillicores)
	newWorkspace, err := projects.Workspaces.Create(ctx, owner, workspace.CreateInput{Name: "other"})
	require.NoError(t, err)
	_, err = db.Pool.ExecContext(ctx, `INSERT INTO sandboxes
		(id, session_id, workspace_id, generation, sandbox_provider, profile_snapshot, status, created_at, updated_at)
		VALUES (?,?,?,2,'docker','{}','reserved',CURRENT_TIMESTAMP,CURRENT_TIMESTAMP)`, uuid.New(), first.ID, newWorkspace.ID)
	require.ErrorContains(t, err, "FOREIGN KEY")

	other := insertProjectUser(t, db)
	_, err = projects.Allocations.GetForUser(ctx, other, record.ID)
	require.ErrorIs(t, err, sandbox.ErrNotFound)

	env["MOBIUS_SANDBOX_CPU_MILLICORES"] = "700"
	_, err = projects.Allocations.Provision(ctx, owner, record.ID)
	require.ErrorIs(t, err, sandbox.ErrConflict)
	env["MOBIUS_SANDBOX_CPU_MILLICORES"] = "500"

	fake := &allocationProvider{}
	t.Cleanup(func() {
		if fake.server != nil {
			fake.server.Close()
		}
	})
	open := func(_ context.Context, cfg config.DockerSandbox) (managedProvider, error) {
		if cfg.RunnerEnvironment != nil {
			require.Contains(t, cfg.RunnerEnvironment[record.ProfileSnapshot.Image], opencode.ModelKeyEnv+"=model-key-fixture")
		}
		return fake, nil
	}
	require.NoError(t, db.Pool.Close())
	db, err = database.OpenSQLite(ctx, path)
	require.NoError(t, err)
	projects = NewProjects(db.DB, root, lookup, zap.NewNop().Sugar())
	projects.Allocations.open = open
	prepared, err := projects.Allocations.Prepare(ctx, owner, record.SessionID)
	require.NoError(t, err)
	require.NoError(t, os.Symlink(t.TempDir(), prepared.WorkspaceDir))
	_, err = projects.Allocations.Provision(ctx, owner, record.ID)
	require.ErrorContains(t, err, "expected a directory")
	require.NoError(t, os.Remove(prepared.WorkspaceDir))

	runtime, err := projects.Allocations.Provision(ctx, owner, record.ID)
	require.NoError(t, err)
	require.Equal(t, sandbox.StateRunning, runtime.State)
	require.Equal(t, record.Spec(), fake.spec)
	require.DirExists(t, prepared.WorkspaceDir)
	require.DirExists(t, prepared.SessionDir)
	stored, err := projects.Allocations.GetForUser(ctx, owner, record.ID)
	require.NoError(t, err)
	require.Equal(t, sandbox.Active, stored.Status)
	require.Equal(t, runtime.ExternalID, *stored.ExternalID)
	var snapshot string
	require.NoError(t, db.Pool.QueryRowContext(ctx, "SELECT profile_snapshot FROM sandboxes WHERE id=?", record.ID).Scan(&snapshot))
	require.NotContains(t, snapshot, env[opencode.ModelKeyEnv])

	projects = NewProjects(db.DB, root, lookup, zap.NewNop().Sugar())
	projects.Allocations.open = open
	fake.runtime.State = sandbox.StateStopped
	_, err = projects.Allocations.Reserve(ctx, owner, second.ID)
	require.ErrorIs(t, err, sandbox.ErrConflict)
	fake.destroyErr = sandbox.ErrUnavailable
	require.ErrorIs(t, projects.Allocations.Release(ctx, owner, record.ID), sandbox.ErrUnavailable)
	_, err = projects.Allocations.Reserve(ctx, owner, second.ID)
	require.ErrorIs(t, err, sandbox.ErrConflict)
	fake.destroyErr = nil
	require.NoError(t, projects.Allocations.Release(ctx, owner, record.ID))
	require.NoError(t, projects.Allocations.Release(ctx, owner, record.ID))
	require.DirExists(t, prepared.WorkspaceDir)
	require.DirExists(t, prepared.SessionDir)

	env["MOBIUS_SANDBOX_CPU_MILLICORES"] = "700"
	next, err := projects.Allocations.Reserve(ctx, owner, record.SessionID)
	require.NoError(t, err)
	require.EqualValues(t, 2, next.Generation)
	require.EqualValues(t, 700, next.ProfileSnapshot.Resources.CPUMillicores)
	stored, err = projects.Allocations.GetForUser(ctx, owner, record.ID)
	require.NoError(t, err)
	require.EqualValues(t, 500, stored.ProfileSnapshot.Resources.CPUMillicores)
	require.NotNil(t, stored.ReleasedAt)
	require.NoError(t, projects.Allocations.Release(ctx, owner, record.ID))
	_, err = projects.Allocations.Reserve(ctx, owner, second.ID)
	require.ErrorIs(t, err, sandbox.ErrConflict)
	stillReserved, err := projects.Allocations.GetForUser(ctx, owner, next.ID)
	require.NoError(t, err)
	require.Equal(t, sandbox.Reserved, stillReserved.Status)
	require.NoError(t, projects.Allocations.Release(ctx, owner, next.ID))

	uncertain, err := projects.Allocations.Reserve(ctx, owner, second.ID)
	require.NoError(t, err)
	fake.createErr = sandbox.ErrCreateRejected
	_, err = projects.Allocations.Provision(ctx, owner, uncertain.ID)
	require.ErrorIs(t, err, sandbox.ErrCreateRejected)
	retryable, err := projects.Allocations.GetForUser(ctx, owner, uncertain.ID)
	require.NoError(t, err)
	require.Equal(t, sandbox.Reserved, retryable.Status)

	fake.createErr = sandbox.ErrUnavailable
	_, err = projects.Allocations.Provision(ctx, owner, uncertain.ID)
	require.ErrorIs(t, err, sandbox.ErrUnavailable)
	require.ErrorIs(t, projects.Allocations.Release(ctx, owner, uncertain.ID), sandbox.ErrUnavailable)
	_, err = projects.Allocations.Reserve(ctx, owner, second.ID)
	require.ErrorIs(t, err, sandbox.ErrConflict)
	fake.createErr = nil
	_, _, err = fake.CreateRunner(ctx, uncertain.Spec())
	require.NoError(t, err)
	require.NoError(t, projects.Allocations.Release(ctx, owner, uncertain.ID))
	recovered, err := projects.Allocations.Reserve(ctx, owner, second.ID)
	require.NoError(t, err)
	require.Equal(t, uncertain.Generation+1, recovered.Generation)
}

func insertProjectUser(t *testing.T, db *database.SQLite) uuid.UUID {
	t.Helper()
	id := uuid.New()
	_, err := db.Pool.ExecContext(t.Context(), "INSERT INTO users (id,name,email,password_hash) VALUES (?,?,?,?)",
		id, "Test user", id.String()+"@example.org", "fixture")
	require.NoError(t, err)
	return id
}

type allocationProvider struct {
	spec       sandbox.SandboxSpec
	runtime    *sandbox.Runtime
	server     *httptest.Server
	destroyErr error
	createErr  error
}

func (p *allocationProvider) Name() string { return "docker" }
func (p *allocationProvider) Close() error { return nil }

func (p *allocationProvider) Create(ctx context.Context, spec sandbox.SandboxSpec) (*sandbox.Runtime, error) {
	runtime, _, err := p.CreateRunner(ctx, spec)
	return runtime, err
}

func (p *allocationProvider) CreateRunner(_ context.Context, spec sandbox.SandboxSpec) (*sandbox.Runtime, bool, error) {
	if p.createErr != nil {
		return nil, false, p.createErr
	}
	if p.runtime != nil {
		return p.runtime, false, nil
	}
	p.spec = spec
	p.runtime = &sandbox.Runtime{ID: spec.ID, ExternalID: "test-runtime", Provider: p.Name(), State: sandbox.StateCreated}
	return p.runtime, true, nil
}

func (p *allocationProvider) CreateRunnerRecorded(ctx context.Context, spec sandbox.SandboxSpec, beforeDispatch func(context.Context) error) (*sandbox.Runtime, bool, error) {
	if err := beforeDispatch(ctx); err != nil {
		return nil, false, err
	}
	return p.CreateRunner(ctx, spec)
}

func (p *allocationProvider) Start(context.Context, string) error {
	p.server = httptest.NewUnstartedServer(runnerhttp.New(protocol.Info{
		SandboxID: p.spec.ID, Generation: p.spec.Generation, RunnerVersion: protocol.RunnerVersion,
		APIVersion: protocol.APIVersion, ManagedStorage: protocol.StorageVerified,
	}, "fixture-token", func() bool { return true }, slog.New(slog.DiscardHandler)))
	p.server.Start()
	p.runtime.State = sandbox.StateRunning
	return nil
}

func (p *allocationProvider) RunnerConnection(context.Context, sandbox.SandboxSpec, *sandbox.Runtime) (netip.AddrPort, string, error) {
	return p.server.Listener.Addr().(*net.TCPAddr).AddrPort(), "fixture-token", nil
}

func (p *allocationProvider) InspectAllocation(ctx context.Context, spec sandbox.SandboxSpec) (*sandbox.Runtime, error) {
	runtime, err := p.Inspect(ctx, spec.ID)
	if err == nil && p.spec != spec {
		return nil, sandbox.ErrConflict
	}
	return runtime, err
}

func (p *allocationProvider) Inspect(_ context.Context, id string) (*sandbox.Runtime, error) {
	if p.runtime == nil || p.runtime.ID != id {
		return nil, sandbox.ErrNotFound
	}
	copy := *p.runtime
	return &copy, nil
}

func (p *allocationProvider) DestroyRunner(ctx context.Context, spec sandbox.SandboxSpec, runtime *sandbox.Runtime) error {
	if p.runtime != nil && runtime.ExternalID != p.runtime.ExternalID {
		return sandbox.ErrConflict
	}
	return p.Destroy(ctx, spec.ID)
}

func (p *allocationProvider) Destroy(context.Context, string) error {
	if p.destroyErr != nil {
		return p.destroyErr
	}
	p.runtime = nil
	return nil
}

func (p *allocationProvider) List(context.Context) ([]sandbox.Runtime, error) { return nil, nil }
func (p *allocationProvider) Stop(context.Context, string) error              { return nil }
