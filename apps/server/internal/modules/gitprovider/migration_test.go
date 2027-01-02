package gitprovider

import (
	"context"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/migrations"
)

func TestMigrateLegacyGitConnection(t *testing.T) {
	ctx := t.Context()
	db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "legacy.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	m, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = m.UpTo(ctx, 20261229180000); err != nil {
		t.Fatal(err)
	}
	key := make([]byte, 32)
	aead, err := tokenCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	owner := uuid.New()
	sealed := aead.Seal(nil, nil, []byte("original"), tokenAAD(owner.String(), "github"))
	run := func(query string, args ...any) {
		t.Helper()
		if err := db.DB.Exec(query, args...).Error; err != nil {
			t.Fatal(err)
		}
	}
	const now = "2026-12-31T01:02:03Z"
	const remote = "https://github.com/org/repo.git"
	run("INSERT INTO users(id,name,email,password_hash,role) VALUES (?,'Owner','owner@example.org','unused','admin')", owner)
	run("UPDATE instance_state SET owner_id=?", owner)
	run("INSERT INTO user_settings(owner_id,default_git_provider,updated_at) VALUES (?,'github',?)", owner, now)
	run("INSERT INTO git_provider_tokens(owner_id,provider,account_login,sealed_token,created_at,updated_at) VALUES (?,'github','octocat',?,?,?)", owner, sealed, now, now)
	run("INSERT INTO projects(id,name,repository_url,created_at,updated_at) VALUES ('p','Repo',?,?,?)", remote, now, now)
	run("INSERT INTO project_sessions(id,project_id,owner_id,profile_id,title,status,created_at,updated_at) VALUES ('s','p',?,'profile','Session','ready',?,?)", owner, now, now)
	if _, err = m.Up(ctx); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		svc, err := New(db.DB, key, NewRegistry(migrationStubProvider{}))
		if err != nil {
			t.Fatal(err)
		}
		var id string
		if err := db.Pool.QueryRowContext(ctx, "SELECT g.id FROM git_connections g JOIN projects p ON p.git_connection_id=g.id JOIN project_sessions s ON s.git_connection_id=g.id JOIN user_settings u ON u.default_git_connection_id=g.id WHERE s.repository_url=? AND g.legacy_seal=0", remote).Scan(&id); err != nil {
			t.Fatal(err)
		}
		_, token, _, err := svc.token(WithConnection(ctx, id), owner, "github.com")
		if err != nil || token != "original" {
			t.Fatalf("legacy credential unavailable: %v", err)
		}
	}
}

type migrationStubProvider struct{}

func (migrationStubProvider) Kind() Kind                                      { return GitHub }
func (migrationStubProvider) Name() string                                    { return "GitHub" }
func (migrationStubProvider) Host() string                                    { return "github.com" }
func (migrationStubProvider) ParseRepository(*url.URL) (Repository, error)    { return Repository{}, nil }
func (migrationStubProvider) Verify(context.Context, string) (Account, error) { return Account{}, nil }
func (migrationStubProvider) Repository(context.Context, string, Repository) (RepositoryInfo, error) {
	return RepositoryInfo{}, nil
}
func (migrationStubProvider) AuthHeader(string) string { return "" }
