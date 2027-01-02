package sqlite_test

import (
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/migrations"
)

func TestOwnerAndByEmailParseLastLoginAt(t *testing.T) {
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
	ownerID := uuid.New()
	creds := identity.Credentials{
		Account:      identity.Account{ID: ownerID, Name: "Owner", Email: "owner@example.com", Role: "admin", IsActive: true},
		PasswordHash: "hash",
	}
	if err := store.Bootstrap(ctx, creds); err != nil {
		t.Fatal(err)
	}
	if err := store.Open(ctx, creds, uuid.New(), "tok-1", "agent", "127.0.0.1", identity.DeviceKindWeb, ""); err != nil {
		t.Fatal(err)
	}

	owner, err := store.Owner(ctx)
	if err != nil {
		t.Fatalf("Owner after Open: %v", err)
	}
	if owner.ID != ownerID || owner.LastLoginAt == nil || owner.LastLoginAt.IsZero() {
		t.Fatalf("unexpected Owner after Open: %+v", owner)
	}

	got, err := store.ByEmail(ctx, "owner@example.com")
	if err != nil {
		t.Fatalf("ByEmail after Open: %v", err)
	}
	if got.ID != ownerID || got.PasswordHash != "hash" || got.LastLoginAt == nil || got.LastLoginAt.IsZero() {
		t.Fatalf("unexpected ByEmail after Open: %+v", got)
	}
}
