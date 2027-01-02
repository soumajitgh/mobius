package secretstore_test

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"gorm.io/gorm"
)

func openDB(t *testing.T) (*gorm.DB, uuid.UUID) {
	t.Helper()
	data, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := database.PrepareSQLite(data.DatabasePath()); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(t.Context(), data.DatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Pool.Close() })
	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	owner := insertUser(t, db.DB, "owner@example.org")
	return db.DB, owner
}

func insertUser(t *testing.T, db *gorm.DB, email string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if err := db.WithContext(t.Context()).Table("users").Create(map[string]any{
		"id":            id.String(),
		"name":          "User",
		"email":         email,
		"password_hash": "unused",
		"role":          "admin",
	}).Error; err != nil {
		t.Fatal(err)
	}
	return id
}

func testKey(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestNewValidation(t *testing.T) {
	db, _ := openDB(t)
	if _, err := secretstore.New(nil, testKey(1)); err == nil {
		t.Fatal("expected error for nil database")
	}
	if _, err := secretstore.New(db, []byte("short")); !errors.Is(err, secretstore.ErrInvalidKey) {
		t.Fatalf("expected ErrInvalidKey, got %v", err)
	}
}

func TestValidationAndHint(t *testing.T) {
	validNames := []string{"GITHUB_TOKEN", "NPM_TOKEN", "_PRIVATE", "A", "API_KEY_2"}
	for _, n := range validNames {
		if err := secretstore.ValidateName(n); err != nil {
			t.Errorf("ValidateName(%q) unexpected error: %v", n, err)
		}
	}

	invalidNames := []string{"", "lowercase", "1STARTS_DIGIT", "HAS-DASH", "HAS SPACE", strings.Repeat("A", secretstore.MaxNameLength+1)}
	for _, n := range invalidNames {
		if err := secretstore.ValidateName(n); !errors.Is(err, secretstore.ErrInvalidName) {
			t.Errorf("ValidateName(%q) = %v, want ErrInvalidName", n, err)
		}
	}

	reserved := []string{"PATH", "HOME", "LD_PRELOAD", "GIT_ASKPASS", "MOBIUS_MODEL_KEY", "OPENCODE_CONFIG", "CODEX_CONFIG", "CODEX_API_KEY", "CODEX_HOME", "ANTHROPIC_API_KEY", "CLAUDE_CONFIG_DIR", "CLAUDE_CODE_EXECUTABLE"}
	for _, n := range reserved {
		if err := secretstore.ValidateName(n); !errors.Is(err, secretstore.ErrReservedName) {
			t.Errorf("ValidateName(%q) = %v, want ErrReservedName", n, err)
		}
	}

	if err := secretstore.ValidateValue(""); !errors.Is(err, secretstore.ErrInvalidValue) {
		t.Fatalf("empty value: got %v", err)
	}
	if err := secretstore.ValidateValue("has\x00nul"); !errors.Is(err, secretstore.ErrInvalidValue) {
		t.Fatalf("nul value: got %v", err)
	}
	if err := secretstore.ValidateValue(strings.Repeat("x", secretstore.MaxValueBytes+1)); !errors.Is(err, secretstore.ErrInvalidValue) {
		t.Fatalf("oversized value: got %v", err)
	}
	if err := secretstore.ValidateValue("ghp_valid12345"); err != nil {
		t.Fatalf("valid value failed: %v", err)
	}

	if got := secretstore.Hint("short"); got != "••••" {
		t.Errorf("Hint(short) = %q, want ••••", got)
	}
	if got := secretstore.Hint("ghp_1234567890abcd"); got != "…abcd" {
		t.Errorf("Hint(long) = %q, want …abcd", got)
	}

	owner := uuid.New()
	if err := (secretstore.ScopeTarget{OwnerID: uuid.Nil, Scope: secretstore.ScopeUser}).Validate(); !errors.Is(err, secretstore.ErrInvalidOwner) {
		t.Errorf("nil owner: got %v", err)
	}
	if err := (secretstore.ScopeTarget{OwnerID: owner, Scope: secretstore.ScopeUser, ScopeID: "unexpected"}).Validate(); !errors.Is(err, secretstore.ErrInvalidScope) {
		t.Errorf("user scope with ID: got %v", err)
	}
	if err := (secretstore.ScopeTarget{OwnerID: owner, Scope: secretstore.ScopeProject}).Validate(); !errors.Is(err, secretstore.ErrInvalidScope) {
		t.Errorf("project scope without ID: got %v", err)
	}
}

func TestStoreCRUDAndEncryptionAtRest(t *testing.T) {
	db, owner := openDB(t)
	store, err := secretstore.New(db, testKey(1))
	if err != nil {
		t.Fatal(err)
	}

	plain := "npm_super_secret_token_9876"
	meta, err := store.Set(t.Context(), secretstore.SetInput{
		OwnerID:     owner,
		Scope:       secretstore.ScopeUser,
		Name:        "NPM_TOKEN",
		Value:       plain,
		Description: "  Private registry token  ",
	})
	if err != nil {
		t.Fatal(err)
	}
	if meta.Name != "NPM_TOKEN" || meta.Hint != "…9876" || meta.Description != "Private registry token" || meta.Managed {
		t.Fatalf("unexpected metadata: %+v", meta)
	}

	// Verify ciphertext in SQLite does not contain the plaintext.
	var sealedRow struct {
		SealedValue []byte `gorm:"column:sealed_value"`
	}
	if err := db.WithContext(t.Context()).Table("secrets").Select("sealed_value").Where("name = ?", "NPM_TOKEN").Take(&sealedRow).Error; err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealedRow.SealedValue, []byte(plain)) {
		t.Fatal("sealed_value contains plaintext secret")
	}

	// Get decrypts and masks String()/GoString().
	got, err := store.Get(t.Context(), secretstore.UserScope(owner), "NPM_TOKEN")
	if err != nil {
		t.Fatal(err)
	}
	if got.Value != plain {
		t.Fatalf("Get value = %q, want %q", got.Value, plain)
	}
	if strings.Contains(fmt.Sprint(got), plain) || strings.Contains(fmt.Sprintf("%#v", got), plain) {
		t.Fatalf("Secret formatting leaked plaintext: %s", got.String())
	}

	// Update preserves CreatedAt and updates value/hint.
	updated, err := store.Set(t.Context(), secretstore.SetInput{
		OwnerID: owner,
		Scope:   secretstore.ScopeUser,
		Name:    "NPM_TOKEN",
		Value:   "npm_rotated_token_4321",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.CreatedAt.Equal(meta.CreatedAt) {
		t.Fatalf("CreatedAt changed on update: %v -> %v", meta.CreatedAt, updated.CreatedAt)
	}
	if updated.Hint != "…4321" {
		t.Fatalf("Hint = %q, want …4321", updated.Hint)
	}

	// List returns metadata sorted by name without decrypting.
	if _, err := store.Set(t.Context(), secretstore.SetInput{
		OwnerID: owner, Scope: secretstore.ScopeUser, Name: "AWS_ACCESS_KEY", Value: "AKIA1234567890",
	}); err != nil {
		t.Fatal(err)
	}
	list, err := store.List(t.Context(), secretstore.UserScope(owner))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Name != "AWS_ACCESS_KEY" || list[1].Name != "NPM_TOKEN" {
		t.Fatalf("unexpected list: %+v", list)
	}

	// Wrong key fails to decrypt.
	otherStore, err := secretstore.New(db, testKey(2))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := otherStore.Get(t.Context(), secretstore.UserScope(owner), "NPM_TOKEN"); err == nil {
		t.Fatal("expected decryption failure with wrong key")
	}

	// Delete removes the secret and subsequent Get/Delete return ErrNotFound.
	if err := store.Delete(t.Context(), secretstore.UserScope(owner), "NPM_TOKEN"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(t.Context(), secretstore.UserScope(owner), "NPM_TOKEN"); !errors.Is(err, secretstore.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
	if err := store.Delete(t.Context(), secretstore.UserScope(owner), "NPM_TOKEN"); !errors.Is(err, secretstore.ErrNotFound) {
		t.Fatalf("expected ErrNotFound on second delete, got %v", err)
	}
}

func TestRowBoundAADPreventsTransplantation(t *testing.T) {
	db, owner := openDB(t)
	store, err := secretstore.New(db, testKey(3))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Set(t.Context(), secretstore.SetInput{
		OwnerID: owner, Scope: secretstore.ScopeUser, Name: "SECRET_A", Value: "value_alpha_1234",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Set(t.Context(), secretstore.SetInput{
		OwnerID: owner, Scope: secretstore.ScopeUser, Name: "SECRET_B", Value: "value_beta_5678",
	}); err != nil {
		t.Fatal(err)
	}

	// Copy SECRET_A's sealed_value into SECRET_B's row.
	var sealedRow struct {
		SealedValue []byte `gorm:"column:sealed_value"`
	}
	if err := db.WithContext(t.Context()).Table("secrets").Select("sealed_value").Where("name = ?", "SECRET_A").Take(&sealedRow).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.WithContext(t.Context()).Table("secrets").Where("name = ?", "SECRET_B").Update("sealed_value", sealedRow.SealedValue).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(t.Context(), secretstore.UserScope(owner), "SECRET_B"); err == nil {
		t.Fatal("expected AAD mismatch when ciphertext is transplanted across rows")
	}
}

func TestManagedSecretsAndSyncManaged(t *testing.T) {
	db, owner := openDB(t)
	store, err := secretstore.New(db, testKey(4))
	if err != nil {
		t.Fatal(err)
	}

	// Create a user-owned secret first.
	if _, err := store.Set(t.Context(), secretstore.SetInput{
		OwnerID: owner, Scope: secretstore.ScopeUser, Name: "USER_KEY", Value: "user_val_1234",
	}); err != nil {
		t.Fatal(err)
	}

	// Sync two managed secrets.
	err = store.SyncManaged(t.Context(), owner, map[string]string{
		"ENV_A": "env_a_value_1111",
		"ENV_B": "env_b_value_2222",
	}, "Synced from server env")
	if err != nil {
		t.Fatal(err)
	}

	// Non-managed Set and Delete must refuse managed secrets.
	if _, err := store.Set(t.Context(), secretstore.SetInput{
		OwnerID: owner, Scope: secretstore.ScopeUser, Name: "ENV_A", Value: "override_attempt",
	}); !errors.Is(err, secretstore.ErrManaged) {
		t.Fatalf("expected ErrManaged on overwrite, got %v", err)
	}
	if err := store.Delete(t.Context(), secretstore.UserScope(owner), "ENV_A"); !errors.Is(err, secretstore.ErrManaged) {
		t.Fatalf("expected ErrManaged on delete, got %v", err)
	}

	// Re-sync with ENV_B removed and ENV_A rotated; USER_KEY must remain untouched.
	err = store.SyncManaged(t.Context(), owner, map[string]string{
		"ENV_A": "env_a_rotated_9999",
	}, "Synced from server env")
	if err != nil {
		t.Fatal(err)
	}

	gotA, err := store.Get(t.Context(), secretstore.UserScope(owner), "ENV_A")
	if err != nil || gotA.Value != "env_a_rotated_9999" || !gotA.Managed {
		t.Fatalf("ENV_A = %+v, err=%v", gotA, err)
	}
	if _, err := store.Get(t.Context(), secretstore.UserScope(owner), "ENV_B"); !errors.Is(err, secretstore.ErrNotFound) {
		t.Fatalf("expected ENV_B removed, got %v", err)
	}
	gotUser, err := store.Get(t.Context(), secretstore.UserScope(owner), "USER_KEY")
	if err != nil || gotUser.Value != "user_val_1234" || gotUser.Managed {
		t.Fatalf("USER_KEY unexpectedly modified: %+v, err=%v", gotUser, err)
	}
}

func TestScopePrecedenceAndDeleteScope(t *testing.T) {
	db, owner := openDB(t)
	other := uuid.New()
	store, err := secretstore.New(db, testKey(5))
	if err != nil {
		t.Fatal(err)
	}

	sets := []secretstore.SetInput{
		{OwnerID: owner, Scope: secretstore.ScopeUser, Name: "SHARED", Value: "from_user_1111"},
		{OwnerID: owner, Scope: secretstore.ScopeUser, Name: "USER_ONLY", Value: "user_only_2222"},
		{OwnerID: owner, Scope: secretstore.ScopeProject, ScopeID: "proj-1", Name: "SHARED", Value: "from_proj_3333"},
		{OwnerID: owner, Scope: secretstore.ScopeProject, ScopeID: "proj-1", Name: "PROJ_ONLY", Value: "proj_only_4444"},
		{OwnerID: owner, Scope: secretstore.ScopeProject, ScopeID: "proj-2", Name: "OTHER_PROJ", Value: "other_proj_7777"},
		{OwnerID: owner, Scope: secretstore.ScopeSession, ScopeID: "sess-1", Name: "SHARED", Value: "from_sess_5555"},
		{OwnerID: owner, Scope: secretstore.ScopeSession, ScopeID: "sess-1", Name: "SESS_ONLY", Value: "sess_only_6666"},
	}
	for _, in := range sets {
		if _, err := store.Set(t.Context(), in); err != nil {
			t.Fatalf("Set(%s/%s): %v", in.Scope, in.Name, err)
		}
	}

	reg := secretstore.NewRegistry(store)
	// A different owner sees none of owner's secrets.
	otherBundle, err := reg.Resolve(t.Context(), secretstore.ResolveRequest{
		OwnerID:   other,
		ProjectID: "proj-1",
		SessionID: "sess-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if otherBundle.Len() != 0 {
		t.Fatalf("other owner resolved %d secrets, want 0", otherBundle.Len())
	}
	bundle, err := reg.Resolve(t.Context(), secretstore.ResolveRequest{
		OwnerID:   owner,
		ProjectID: "proj-1",
		SessionID: "sess-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	env := bundle.Env()
	want := map[string]string{
		"SHARED":    "from_sess_5555",
		"USER_ONLY": "user_only_2222",
		"PROJ_ONLY": "proj_only_4444",
		"SESS_ONLY": "sess_only_6666",
	}
	if len(env) != len(want) {
		t.Fatalf("env len = %d, want %d (%v)", len(env), len(want), env)
	}
	for k, v := range want {
		if env[k] != v {
			t.Errorf("env[%s] = %q, want %q", k, env[k], v)
		}
	}

	// DeleteScope must reject ScopeUser.
	if err := store.DeleteScope(t.Context(), secretstore.UserScope(owner)); !errors.Is(err, secretstore.ErrInvalidScope) {
		t.Fatalf("DeleteScope(user) = %v, want ErrInvalidScope", err)
	}

	// DeleteScope(session) removes session overrides while keeping project & user.
	if err := store.DeleteScope(t.Context(), secretstore.SessionScope(owner, "sess-1")); err != nil {
		t.Fatal(err)
	}
	bundle, err = reg.Resolve(t.Context(), secretstore.ResolveRequest{
		OwnerID:   owner,
		ProjectID: "proj-1",
		SessionID: "sess-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := bundle.Get("SHARED"); got.Value != "from_proj_3333" {
		t.Fatalf("SHARED after session delete = %q, want from_proj_3333", got.Value)
	}
	if _, ok := bundle.Get("SESS_ONLY"); ok {
		t.Fatal("SESS_ONLY still present after DeleteScope")
	}
}

func TestRekey(t *testing.T) {
	db, owner := openDB(t)
	store, err := secretstore.New(db, testKey(10))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Set(t.Context(), secretstore.SetInput{
		OwnerID: owner, Scope: secretstore.ScopeUser, Name: "TOKEN_A", Value: "secret_alpha_1111",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Set(t.Context(), secretstore.SetInput{
		OwnerID: owner, Scope: secretstore.ScopeProject, ScopeID: "proj-9", Name: "TOKEN_B", Value: "secret_beta_2222",
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.Rekey(t.Context(), []byte("short")); !errors.Is(err, secretstore.ErrInvalidKey) {
		t.Fatalf("Rekey(short) = %v, want ErrInvalidKey", err)
	}
	if err := store.Rekey(t.Context(), testKey(20)); err != nil {
		t.Fatal(err)
	}

	// Existing store instance and a fresh instance with the new key must both decrypt.
	for _, s := range []*secretstore.Store{store, func() *secretstore.Store {
		ns, err := secretstore.New(db, testKey(20))
		if err != nil {
			t.Fatal(err)
		}
		return ns
	}()} {
		a, err := s.Get(t.Context(), secretstore.UserScope(owner), "TOKEN_A")
		if err != nil || a.Value != "secret_alpha_1111" {
			t.Fatalf("TOKEN_A after rekey = %q, err=%v", a.Value, err)
		}
		b, err := s.Get(t.Context(), secretstore.ProjectScope(owner, "proj-9"), "TOKEN_B")
		if err != nil || b.Value != "secret_beta_2222" {
			t.Fatalf("TOKEN_B after rekey = %q, err=%v", b.Value, err)
		}
	}

	// Old key must no longer decrypt.
	oldStore, err := secretstore.New(db, testKey(10))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oldStore.Get(t.Context(), secretstore.UserScope(owner), "TOKEN_A"); err == nil {
		t.Fatal("old key still decrypted after Rekey")
	}

	// Standalone transactional Rekey helper must also reseal all rows.
	if err := db.Transaction(func(tx *gorm.DB) error {
		return secretstore.Rekey(t.Context(), tx, testKey(20), testKey(30))
	}); err != nil {
		t.Fatalf("secretstore.Rekey = %v", err)
	}
	reopened, err := secretstore.New(db, testKey(30))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.Get(t.Context(), secretstore.UserScope(owner), "TOKEN_A"); err != nil || got.Value != "secret_alpha_1111" {
		t.Fatalf("TOKEN_A after tx rekey = %q, err=%v", got.Value, err)
	}
}
