package sandbox_test

import (
	"math"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox/docker"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"gorm.io/gorm"
)

func openDB(t *testing.T, path string) *gorm.DB {
	t.Helper()
	check(t, database.PrepareSQLite(path))
	db, err := database.OpenSQLite(t.Context(), path)
	check(t, err)
	t.Cleanup(func() { _ = db.Pool.Close() })
	return db.DB
}

func managers(t *testing.T, db *gorm.DB, dir string, engine *docker.Backend) (project.Manager, *sandbox.Lifecycle, project.Workspace) {
	t.Helper()
	projects, err := project.New(t.Context(), db, dir)
	check(t, err)
	workspace, err := project.NewWorkspace(dir)
	check(t, err)
	sandboxes, err := sandbox.New(db, workspace, engine, sandbox.DefaultLimits(), nil)
	check(t, err)
	return projects, sandboxes, workspace
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func migrate(t *testing.T, db *gorm.DB) {
	t.Helper()
	pool, err := db.DB()
	check(t, err)
	migrations, err := migrations.Provider(pool, nil)
	check(t, err)
	_, err = migrations.Up(t.Context())
	check(t, err)
}

func TestLimitsValidate(t *testing.T) {
	for _, l := range []sandbox.Limits{sandbox.DefaultLimits(), {PIDs: 1}, {CPUs: 0.5, PIDs: 1}, {MemoryBytes: 6 << 20, PIDs: 1}} {
		if err := l.Validate(); err != nil {
			t.Errorf("Validate(%+v) = %v", l, err)
		}
	}
	for _, l := range []sandbox.Limits{
		{CPUs: -1, PIDs: 1}, {CPUs: math.NaN(), PIDs: 1}, {CPUs: math.Inf(1), PIDs: 1}, {CPUs: 1e-12, PIDs: 1},
		{MemoryBytes: -1, PIDs: 1}, {MemoryBytes: 1 << 20, PIDs: 1}, {CPUs: 1, MemoryBytes: 1 << 30},
	} {
		if err := l.Validate(); err == nil {
			t.Errorf("Validate(%+v) accepted invalid limits", l)
		}
	}
}
