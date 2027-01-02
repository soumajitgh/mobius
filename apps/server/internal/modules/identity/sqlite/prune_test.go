package sqlite_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/migrations"
)

func TestPruneSessions(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "mobius.db")
	if err := database.PrepareSQLite(path); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Pool.Close() })
	prov, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.Up(ctx); err != nil {
		t.Fatal(err)
	}

	store := identitysqlite.New(db.DB)
	owner := uuid.New()
	creds := identity.Credentials{
		Account:      identity.Account{ID: owner, Name: "Owner", Email: "owner@example.com", Role: "admin", IsActive: true},
		PasswordHash: "hash",
	}
	if err := store.Bootstrap(ctx, creds); err != nil {
		t.Fatal(err)
	}

	activeID := uuid.New()
	expiredID := uuid.New()
	oldRevokedID := uuid.New()
	recentRevokedID := uuid.New()
	for i, id := range []uuid.UUID{activeID, expiredID, oldRevokedID, recentRevokedID} {
		if err := store.Open(ctx, creds, id, "tok-"+string(rune('a'+i)), "agent", "", identity.DeviceKindWeb, ""); err != nil {
			t.Fatal(err)
		}
	}
	// Rotate expired session once so it has a refresh_history row to cascade.
	if _, err := store.Rotate(ctx, "tok-b", "tok-b-2"); err != nil {
		t.Fatal(err)
	}

	now := time.Now().UTC()
	if err := db.DB.Exec("UPDATE sessions SET expires_at = ? WHERE id = ?", database.FormatTimestamp(now.Add(-time.Hour)), expiredID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Exec("UPDATE sessions SET revoked_at = ? WHERE id = ?", database.FormatTimestamp(now.Add(-10*24*time.Hour)), oldRevokedID.String()).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Exec("UPDATE sessions SET revoked_at = ? WHERE id = ?", database.FormatTimestamp(now.Add(-time.Hour)), recentRevokedID.String()).Error; err != nil {
		t.Fatal(err)
	}

	pruned, err := store.PruneSessions(ctx, now, now.Add(-7*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if pruned != 2 {
		t.Fatalf("pruned = %d, want 2", pruned)
	}

	var remaining int64
	if err := db.DB.Table("sessions").Count(&remaining).Error; err != nil {
		t.Fatal(err)
	}
	if remaining != 2 {
		t.Fatalf("remaining sessions = %d, want 2 (active + recent revoked)", remaining)
	}
	var history int64
	if err := db.DB.Table("refresh_history").Count(&history).Error; err != nil {
		t.Fatal(err)
	}
	if history != 0 {
		t.Fatalf("refresh_history rows after cascade = %d, want 0", history)
	}
}
