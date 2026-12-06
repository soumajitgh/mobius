package app

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/turn"
	"github.com/soumajitgh/mobius/server/internal/workspace"
	"github.com/soumajitgh/mobius/server/migrations"
	"github.com/soumajitgh/mobius/server/runner/agent/opencode"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestStep4PersistenceAcrossRestart(t *testing.T) {
	for _, scenario := range []struct {
		name    string
		upgrade bool
	}{
		{name: "fresh install"},
		{name: "upgrade from phase 4.3", upgrade: true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx := t.Context()
			root, err := filepath.EvalSymlinks(t.TempDir())
			require.NoError(t, err)
			cfg := config.Config{DataDir: root}
			logger := zap.NewNop().Sugar()
			env := map[string]string{
				deploymentEnv:                   "step4-test",
				hostDataDirEnv:                  "/srv/mobius-step4-test",
				"MOBIUS_SANDBOX_CPU_MILLICORES": "500",
				"MOBIUS_OPENCODE_SANDBOX_IMAGE": "mobius-opencode:step4-test",
				opencode.ModelBaseURLEnv:        "https://example.org",
				opencode.ModelIDEnv:             "model-fixture",
				opencode.ModelKeyEnv:            "test-only-key",
			}
			lookup := func(key string) (string, bool) { value, ok := env[key]; return value, ok }
			open := func() *Application {
				t.Helper()
				app, err := Open(ctx, cfg, lookup, logger)
				require.NoError(t, err)
				t.Cleanup(func() { require.NoError(t, app.Close()) })
				return app
			}

			var fixture step4Fixture
			if scenario.upgrade {
				path, err := database.PrepareDataDir(root)
				require.NoError(t, err)
				db, err := database.OpenSQLite(ctx, path)
				require.NoError(t, err)
				t.Cleanup(func() { _ = db.Pool.Close() })
				migrator, err := migrations.Provider(db.Pool, nil)
				require.NoError(t, err)
				_, err = migrator.UpTo(ctx, 20261205000200)
				require.NoError(t, err)
				var existingTurnTables int
				require.NoError(t, db.Pool.QueryRowContext(ctx,
					"SELECT count(*) FROM sqlite_schema WHERE type = 'table' AND name = 'agent_turns'").Scan(&existingTurnTables))
				require.Zero(t, existingTurnTables)
				fixture = createStep4Fixture(t, db, NewProjects(db.DB, root, lookup, logger))
				require.NoError(t, db.Pool.Close())
			}

			app := open()
			if !scenario.upgrade {
				fixture = createStep4Fixture(t, app.db, app.Projects)
			}
			require.FileExists(t, filepath.Join(root, "db", "mobius.db"))

			const prompt = "\tfix the tests\r\n  keep indentation\n\n"
			key := uuid.MustParse("87d1f13c-b289-46cb-af68-712bdb29a8f1")
			accepted, err := app.Projects.Turns.SubmitTurn(ctx, fixture.owner, fixture.first.ID, key, prompt)
			require.NoError(t, err)
			require.False(t, accepted.Replayed)
			require.NotEqual(t, uuid.Nil, accepted.Turn.ID)
			require.Equal(t, fixture.first.ID, accepted.Turn.SessionID)
			require.Equal(t, key, accepted.Turn.ClientRequestID)
			require.Equal(t, prompt, accepted.Turn.Prompt)
			require.Equal(t, turn.Queued, accepted.Turn.Status)
			require.Equal(t, accepted.Turn.CreatedAt, accepted.Turn.UpdatedAt)
			var storedAt string
			require.NoError(t, app.db.Pool.QueryRowContext(ctx,
				"SELECT CAST(created_at AS TEXT) FROM agent_turns WHERE id = ?", accepted.Turn.ID).Scan(&storedAt))
			require.Equal(t, accepted.Turn.CreatedAt.Format(database.SQLiteTimestamp), storedAt)
			require.NoError(t, app.Close())

			restarted := open()
			for _, id := range []uuid.UUID{fixture.owner, fixture.other} {
				user, err := restarted.identity.Get(ctx, id)
				require.NoError(t, err)
				require.Equal(t, id, user.ID)
				require.Equal(t, id.String()+"@example.org", user.Email)
			}

			projects := restarted.Projects
			reloadedWorkspace, err := projects.Workspaces.GetForUser(ctx, fixture.owner, fixture.workspace.ID)
			require.NoError(t, err)
			require.Equal(t, fixture.workspace, reloadedWorkspace)
			for _, original := range []session.Session{fixture.first, fixture.second} {
				reloadedSession, err := projects.Sessions.GetForUser(ctx, fixture.owner, original.ID)
				require.NoError(t, err)
				require.Equal(t, original, reloadedSession)
			}

			replayed, err := projects.Turns.SubmitTurn(ctx, fixture.owner, fixture.first.ID, key, prompt)
			require.NoError(t, err)
			require.True(t, replayed.Replayed)
			require.Equal(t, accepted.Turn, replayed.Turn)
			_, err = projects.Workspaces.GetForUser(ctx, fixture.other, fixture.workspace.ID)
			require.ErrorIs(t, err, workspace.ErrNotFound)
			denied, err := projects.Turns.SubmitTurn(ctx, fixture.other, fixture.first.ID, uuid.New(), prompt)
			require.ErrorIs(t, err, session.ErrNotFound)
			require.Zero(t, denied)

			verifyStep4Allocation(t, projects, fixture, root, env)
			requireTurnCount(t, restarted, 1)
			replayed, err = projects.Turns.SubmitTurn(ctx, fixture.owner, fixture.first.ID, key, prompt)
			require.NoError(t, err)
			require.True(t, replayed.Replayed)
			require.Equal(t, accepted.Turn, replayed.Turn)

			migrator, err := migrations.Provider(restarted.db.Pool, nil)
			require.NoError(t, err)
			pending, err := migrator.HasPending(ctx)
			require.NoError(t, err)
			require.False(t, pending)
			var invalidReferences int
			require.NoError(t, restarted.db.Pool.QueryRowContext(ctx, "SELECT count(*) FROM pragma_foreign_key_check").Scan(&invalidReferences))
			require.Zero(t, invalidReferences)
		})
	}
}

type step4Fixture struct {
	owner, other  uuid.UUID
	workspace     workspace.Workspace
	first, second session.Session
	allocation    sandbox.Allocation
}

func createStep4Fixture(t *testing.T, db *database.SQLite, projects *Projects) step4Fixture {
	t.Helper()
	ctx := t.Context()
	owner, other := insertProjectUser(t, db), insertProjectUser(t, db)
	project, err := projects.Workspaces.Create(ctx, owner, workspace.CreateInput{Name: "Step 4 project"})
	require.NoError(t, err)
	first, err := projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: project.ID})
	require.NoError(t, err)
	second, err := projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: project.ID})
	require.NoError(t, err)
	reserved, err := projects.Allocations.Reserve(ctx, owner, first.ID)
	require.NoError(t, err)
	return step4Fixture{owner: owner, other: other, workspace: project, first: first, second: second, allocation: reserved}
}

func verifyStep4Allocation(t *testing.T, projects *Projects, fixture step4Fixture, root string, env map[string]string) {
	t.Helper()
	ctx := t.Context()
	owner := fixture.owner
	allocations := projects.Allocations
	reserved, err := allocations.GetForUser(ctx, owner, fixture.allocation.ID)
	require.NoError(t, err)
	require.Equal(t, fixture.allocation, reserved)
	require.Equal(t, sandbox.Reserved, reserved.Status)

	first, err := allocations.Prepare(ctx, owner, fixture.first.ID)
	require.NoError(t, err)
	second, err := allocations.Prepare(ctx, owner, fixture.second.ID)
	require.NoError(t, err)
	require.Equal(t, session.OpenCode, first.Session.Provider)
	require.Equal(t, session.DefaultProfile, first.Profile.ID)
	require.Equal(t, env["MOBIUS_OPENCODE_SANDBOX_IMAGE"], first.Profile.Image)
	require.EqualValues(t, 500, first.Profile.Resources.CPUMillicores)
	require.Equal(t, sandbox.NetworkPrivate, first.Profile.Network)
	require.Equal(t, first.Profile, second.Profile)
	require.Equal(t, filepath.Join(root, "workspaces", fixture.workspace.ID.String()), first.WorkspaceDir)
	require.Equal(t, first.WorkspaceDir, second.WorkspaceDir)
	require.Equal(t, filepath.Join(root, "sessions", fixture.first.ID.String()), first.SessionDir)
	require.Equal(t, filepath.Join(root, "sessions", fixture.second.ID.String()), second.SessionDir)
	_, err = allocations.Reserve(ctx, owner, fixture.second.ID)
	require.ErrorIs(t, err, sandbox.ErrConflict)

	fake := &allocationProvider{}
	t.Cleanup(func() {
		if fake.server != nil {
			fake.server.Close()
		}
	})
	allocations.open = func(_ context.Context, cfg config.DockerSandbox) (managedProvider, error) {
		require.Equal(t, env[hostDataDirEnv], cfg.ManagedStorageRoot)
		return fake, nil
	}
	running, err := allocations.Provision(ctx, owner, reserved.ID)
	require.NoError(t, err)
	require.Equal(t, sandbox.StateRunning, running.State)
	require.Equal(t, first.Profile.Image, fake.spec.Image)
	require.Equal(t, first.Profile.Resources, fake.spec.Resources)
	require.Equal(t, first.Profile.Network, fake.spec.Network)
	require.Equal(t, sandbox.StorageConfig{
		Mode: sandbox.ManagedDirectories, WorkspaceRef: fixture.workspace.ID.String(), SessionStateRef: fixture.first.ID.String(),
	}, fake.spec.Storage)
	require.DirExists(t, first.WorkspaceDir)
	require.DirExists(t, first.SessionDir)
	require.NoDirExists(t, second.SessionDir)
	_, err = allocations.Reserve(ctx, owner, fixture.second.ID)
	require.ErrorIs(t, err, sandbox.ErrConflict)
	require.NoError(t, allocations.Release(ctx, owner, reserved.ID))
	released, err := allocations.GetForUser(ctx, owner, reserved.ID)
	require.NoError(t, err)
	require.Equal(t, sandbox.Released, released.Status)
	require.NotNil(t, released.ReleasedAt)
	next, err := allocations.Reserve(ctx, owner, fixture.second.ID)
	require.NoError(t, err)
	require.Equal(t, fixture.second.ID, next.SessionID)
	require.Equal(t, reserved.WorkspaceID, next.WorkspaceID)
}
