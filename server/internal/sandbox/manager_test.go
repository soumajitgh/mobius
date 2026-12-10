package sandbox_test

import (
	"database/sql"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
	"github.com/soumajitgh/mobius/server/migrations"
)

func openDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	check(t, database.PrepareSQLite(path))
	db, err := database.OpenSQLite(t.Context(), path)
	check(t, err)
	t.Cleanup(func() { _ = db.Pool.Close() })
	return db.Pool
}

func managers(t *testing.T, db *sql.DB, dir string, engine *docker.Backend) (project.Manager, *sandbox.Lifecycle, project.Workspace) {
	t.Helper()
	projects, err := project.New(t.Context(), db, dir)
	check(t, err)
	workspace, err := project.NewWorkspace(dir)
	check(t, err)
	sandboxes, err := sandbox.New(db, workspace, engine, sandbox.DefaultLimits())
	check(t, err)
	return projects, sandboxes, workspace
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func migrate(t *testing.T, db *sql.DB) {
	t.Helper()
	migrations, err := migrations.Provider(db, nil)
	check(t, err)
	_, err = migrations.Up(t.Context())
	check(t, err)
}

func TestLimitsValidate(t *testing.T) {
	if err := sandbox.DefaultLimits().Validate(); err != nil {
		t.Fatal(err)
	}
	for _, l := range []sandbox.Limits{{CPUs: 0, MemoryBytes: 1 << 30, PIDs: 1}, {CPUs: 1, MemoryBytes: 1 << 20, PIDs: 1}, {CPUs: 1, MemoryBytes: 1 << 30}} {
		if err := l.Validate(); err == nil {
			t.Errorf("Validate(%+v) accepted invalid limits", l)
		}
	}
}
