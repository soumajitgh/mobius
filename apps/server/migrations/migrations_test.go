package migrations_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/migrations"
)

func TestInitialSchema(t *testing.T) {
	ctx := t.Context()
	db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "baseline.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	const initial = 20261216000001
	if _, err := provider.UpTo(ctx, initial); err != nil {
		t.Fatal(err)
	}
	checks := map[string]int{
		"SELECT count(*) FROM sqlite_schema WHERE type='table' AND name NOT LIKE 'sqlite_%' AND name!='goose_db_version'": 15,
		"SELECT count(*) FROM sqlite_schema WHERE type='index' AND name NOT LIKE 'sqlite_%'":                              13,
		"SELECT count(*) FROM sqlite_schema WHERE type='trigger' AND name='finish_agent_task'":                            1,
		"SELECT count(*) FROM instance_state WHERE id=1 AND initialized=0 AND owner_id IS NULL":                           1,
		"SELECT count(*) FROM pragma_foreign_key_check":                                                                   0,
	}
	for query, want := range checks {
		var got int
		if err := db.Pool.QueryRowContext(ctx, query).Scan(&got); err != nil || got != want {
			t.Errorf("%s got %d, want %d (%v)", query, got, want, err)
		}
	}
	if _, err := provider.Down(ctx); err == nil || !strings.Contains(err.Error(), "mobius_baseline_requires_restoring_a_backup") {
		t.Fatalf("baseline rollback: %v", err)
	}
	if got, err := provider.GetDBVersion(ctx); err != nil || got != initial {
		t.Fatalf("version after rollback %d, %v", got, err)
	}
}

func TestRejectPrelaunchHistory(t *testing.T) {
	ctx := t.Context()
	db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	if _, err = db.Pool.ExecContext(ctx, "CREATE TABLE goose_db_version(version_id INTEGER); INSERT INTO goose_db_version VALUES (20261205000000)"); err != nil {
		t.Fatal(err)
	}
	if _, err = migrations.Provider(db.Pool, nil); err == nil || !strings.Contains(err.Error(), "offline conversion") {
		t.Fatalf("legacy database: %v", err)
	}
}

func TestOnboardingCompletedBackfill(t *testing.T) {
	for _, initialized := range []bool{false, true} {
		ctx := t.Context()
		db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "onboarding.db"))
		if err != nil {
			t.Fatal(err)
		}
		defer db.Pool.Close()
		provider, err := migrations.Provider(db.Pool, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := provider.UpTo(ctx, 20261228153500); err != nil {
			t.Fatal(err)
		}
		if initialized {
			if _, err := db.Pool.ExecContext(ctx, "UPDATE instance_state SET initialized=1, initialized_at='2026-12-01 00:00:00'"); err != nil {
				t.Fatal(err)
			}
		}
		const version = 20261229120000
		if _, err := provider.UpTo(ctx, version); err != nil {
			t.Fatal(err)
		}
		var completed bool
		if err := db.Pool.QueryRowContext(ctx, "SELECT onboarding_completed FROM instance_state").Scan(&completed); err != nil || completed != initialized {
			t.Fatalf("completed %t, want %t (%v)", completed, initialized, err)
		}
		if _, err := provider.DownTo(ctx, 20261228153500); err != nil {
			t.Fatal(err)
		}
	}
}
