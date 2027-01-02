package gitprovider_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/github"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"gorm.io/gorm"
)

const (
	token       = "ghp_example1234567890"
	readOnly    = "ghp_readonly1234567890"                   // classic, without the repo scope
	noScopes    = "0123456789abcdef0123456789abcdef01234567" // answers like a fine-grained token
	fineGrained = "github_pat_example1234567890"
)

// requests counts API calls so tests can show a token was refused locally.
var requests atomic.Int32

// fakeGitHub serves the two REST endpoints Mobius uses.
func fakeGitHub(t *testing.T) *github.Provider {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		switch r.Header.Get("Authorization") {
		case "Bearer " + token:
		case "Bearer " + readOnly:
			w.Header().Set("X-OAuth-Scopes", "read:org, public_repo")
			_, _ = w.Write([]byte(`{"login":"octocat"}`))
			return
		case "Bearer " + noScopes:
			_, _ = w.Write([]byte(`{"login":"octocat"}`))
			return
		default:
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user":
			w.Header().Set("X-OAuth-Scopes", "repo, read:org")
			w.Header().Set("GitHub-Authentication-Token-Expiration", "2027-01-31 00:00:00 UTC")
			_, _ = w.Write([]byte(`{"login":"octocat"}`))
		case "/repos/octocat/private":
			_, _ = w.Write([]byte(`{"default_branch":"main","private":true,"permissions":{"pull":true,"push":false}}`))
		case "/repos/octocat/hidden":
			_, _ = w.Write([]byte(`{"default_branch":"main","private":true,"permissions":{"pull":false}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	gh := github.New(server.Client())
	gh.APIBase = server.URL
	return gh
}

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
	owner := uuid.New()
	if err := db.DB.WithContext(t.Context()).Table("users").Create(map[string]any{
		"id":            owner.String(),
		"name":          "Owner",
		"email":         "owner@example.org",
		"password_hash": "unused",
		"role":          "admin",
	}).Error; err != nil {
		t.Fatal(err)
	}
	return db.DB, owner
}

func secret(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestValidToken(t *testing.T) {
	if gitprovider.ValidToken("") || gitprovider.ValidToken("has space") || gitprovider.ValidToken("tab\t") || !gitprovider.ValidToken(token) {
		t.Fatal("ValidToken classification changed")
	}
}

func TestGitHubParseRepository(t *testing.T) {
	gh := github.New(nil)
	for raw, want := range map[string]string{
		"https://github.com/octocat/hello.git": "octocat/hello",
		"https://github.com/octo-cat/hello.js": "octo-cat/hello.js",
		"https://github.com/octocat/hello/":    "octocat/hello",
	} {
		u, _ := url.Parse(raw)
		repo, err := gh.ParseRepository(u)
		if err != nil || repo.String() != want {
			t.Errorf("ParseRepository(%q) = %q, %v", raw, repo, err)
		}
	}
	for _, raw := range []string{"https://github.com/octocat", "https://github.com/a/b/c", "https://github.com/../x", "https://github.com/a%20b/c"} {
		u, _ := url.Parse(raw)
		if _, err := gh.ParseRepository(u); !errors.Is(err, gitprovider.ErrInvalidRemote) {
			t.Errorf("ParseRepository(%q) accepted an invalid path", raw)
		}
	}
}

func TestGitHubVerify(t *testing.T) {
	gh := fakeGitHub(t)
	account, err := gh.Verify(t.Context(), token)
	if err != nil {
		t.Fatal(err)
	}
	if account.Login != "octocat" || strings.Join(account.Scopes, ",") != "repo,read:org" || account.ExpiresAt == nil || account.ExpiresAt.Year() != 2027 {
		t.Fatalf("account = %+v", account)
	}
	if _, err := gh.Verify(t.Context(), "wrong"); !errors.Is(err, gitprovider.ErrRejected) {
		t.Fatalf("Verify(wrong) error = %v", err)
	}
	var missing *gitprovider.MissingScopesError
	if _, err := gh.Verify(t.Context(), readOnly); !errors.Is(err, gitprovider.ErrMissingScopes) || !errors.As(err, &missing) || strings.Join(missing.Scopes, ",") != "repo" {
		t.Fatalf("Verify(read-only classic) error = %v", err)
	}
	if _, err := gh.Verify(t.Context(), noScopes); !errors.Is(err, gitprovider.ErrTokenType) {
		t.Fatalf("Verify(no scope header) error = %v", err)
	}
	before := requests.Load()
	for _, other := range []string{fineGrained, "gho_oauth1234567890", "ghs_app1234567890"} {
		if _, err := gh.Verify(t.Context(), other); !errors.Is(err, gitprovider.ErrTokenType) {
			t.Fatalf("Verify(%q) error = %v", other, err)
		}
	}
	if requests.Load() != before {
		t.Fatal("a non-classic token was sent to GitHub")
	}
	header := gh.AuthHeader(token)
	if header != "Authorization: Basic "+base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token)) {
		t.Fatalf("AuthHeader = %q", header)
	}
}

func TestServiceStoresSealedTokenAndResolvesByHost(t *testing.T) {
	db, owner := openDB(t)
	gh := fakeGitHub(t)
	svc, err := gitprovider.New(db, secret(1), gitprovider.NewRegistry(gh))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Connect(t.Context(), owner, "gitlab", token); !errors.Is(err, gitprovider.ErrUnsupported) {
		t.Fatalf("unsupported provider error = %v", err)
	}
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, "wrong"); !errors.Is(err, gitprovider.ErrRejected) {
		t.Fatalf("rejected token error = %v", err)
	}
	c, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, token)
	if err != nil {
		t.Fatal(err)
	}
	if c.Login != "octocat" || c.Host != "github.com" || c.TokenHint != "7890" {
		t.Fatalf("connection = %+v", c)
	}
	var sealedRow struct {
		SealedToken []byte `gorm:"column:sealed_token"`
	}
	if err := db.WithContext(t.Context()).Table("git_connections").Select("sealed_token").Take(&sealedRow).Error; err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealedRow.SealedToken, []byte(token)) {
		t.Fatal("token stored in plaintext")
	}
	list, err := svc.Connections(t.Context(), owner)
	if err != nil || len(list) != 1 || list[0].ProviderName != "GitHub" || list[0].ExpiresAt == nil {
		t.Fatalf("Connections = %+v, %v", list, err)
	}

	auth, err := svc.RepositoryAuth(t.Context(), owner, "https://github.com/octocat/private.git")
	if err != nil || auth == nil || auth.URL != "https://github.com/octocat/private.git" || auth.Header != gh.AuthHeader(token) {
		t.Fatalf("RepositoryAuth = %+v, %v", auth, err)
	}
	for _, remote := range []string{"https://gitlab.com/octocat/private.git", "git@github.com:octocat/private.git", "https://github.com.evil.example/octocat/private.git", "https://ghe.example.com/octocat/private.git"} {
		if auth, err := svc.RepositoryAuth(t.Context(), owner, remote); auth != nil || err != nil {
			t.Errorf("RepositoryAuth(%q) = %+v, %v; want anonymous", remote, auth, err)
		}
	}
	if _, err := svc.RepositoryAuth(t.Context(), owner, "https://github.com/octocat/hidden.git"); !errors.Is(err, gitprovider.ErrRepositoryAccess) {
		t.Fatalf("hidden repository error = %v", err)
	}
	if _, err := svc.RepositoryAuth(t.Context(), owner, "https://github.com/octocat/missing"); !errors.Is(err, gitprovider.ErrRepositoryAccess) {
		t.Fatalf("missing repository error = %v", err)
	}

	// A token sealed for one owner cannot be read back under another.
	other := uuid.New()
	if auth, err := svc.RepositoryAuth(t.Context(), other, "https://github.com/octocat/private.git"); auth != nil || err != nil {
		t.Fatalf("other owner resolved a token: %+v, %v", auth, err)
	}

	if err := db.WithContext(t.Context()).Transaction(func(tx *gorm.DB) error {
		return gitprovider.Rekey(t.Context(), tx, secret(1), secret(2))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RepositoryAuth(t.Context(), owner, "https://github.com/octocat/private.git"); err == nil {
		t.Fatal("old key still opened a rekeyed token")
	}
	rekeyed, err := gitprovider.New(db, secret(2), gitprovider.NewRegistry(gh))
	if err != nil {
		t.Fatal(err)
	}
	if auth, err := rekeyed.RepositoryAuth(t.Context(), owner, "https://github.com/octocat/private.git"); err != nil || auth == nil {
		t.Fatalf("rekeyed RepositoryAuth = %+v, %v", auth, err)
	}

	if err := rekeyed.Disconnect(t.Context(), owner, gitprovider.GitHub, c.ID); err != nil {
		t.Fatal(err)
	}
	if err := rekeyed.Disconnect(t.Context(), owner, gitprovider.GitHub, c.ID); !errors.Is(err, gitprovider.ErrNotConnected) {
		t.Fatalf("second Disconnect error = %v", err)
	}
	if list, _ := rekeyed.Connections(t.Context(), owner); len(list) != 0 {
		t.Fatalf("Connections after disconnect = %+v", list)
	}
}

func TestLoadEnvironmentTokens(t *testing.T) {
	env := map[string]string{"MOBIUS_SERVER_GITHUB_TOKEN": "  " + token + " "}
	lookup := func(name string) (string, bool) { v, ok := env[name]; return v, ok }
	tokens, err := gitprovider.LoadEnvironmentTokens(lookup)
	if err != nil || tokens[gitprovider.GitHub] != token {
		t.Fatalf("LoadEnvironmentTokens = %v, %v", tokens[gitprovider.GitHub], err)
	}
	if s := fmt.Sprintf("%v %#v %+v", tokens, tokens, struct{ T gitprovider.EnvironmentTokens }{tokens}); strings.Contains(s, token) {
		t.Fatalf("formatted tokens leaked: %s", s)
	}
	env["MOBIUS_SERVER_GITHUB_TOKEN"] = "has space"
	if _, err := gitprovider.LoadEnvironmentTokens(lookup); err == nil || strings.Contains(err.Error(), "has space") {
		t.Fatalf("invalid token error = %v", err)
	}
	env["MOBIUS_SERVER_GITHUB_TOKEN"] = ""
	if tokens, err := gitprovider.LoadEnvironmentTokens(lookup); err != nil || len(tokens) != 0 {
		t.Fatalf("blank variable = %v, %v", tokens, err)
	}
}

func TestSyncEnvironment(t *testing.T) {
	db, owner := openDB(t)
	svc, err := gitprovider.New(db, secret(1), gitprovider.NewRegistry(fakeGitHub(t)))
	if err != nil {
		t.Fatal(err)
	}
	const remote = "https://github.com/octocat/private.git"

	// Without an account, nothing is stored.
	if synced, err := svc.SyncEnvironment(t.Context(), uuid.Nil, gitprovider.EnvironmentTokens{gitprovider.GitHub: token}); err != nil || len(synced) != 0 {
		t.Fatalf("sync without owner = %+v, %v", synced, err)
	}

	// Managed credentials cannot overwrite an existing personal account.
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, readOnly); !errors.Is(err, gitprovider.ErrMissingScopes) {
		t.Fatal(err)
	}
	personal, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, token)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SyncEnvironment(t.Context(), owner, gitprovider.EnvironmentTokens{gitprovider.GitHub: token}); !errors.Is(err, gitprovider.ErrConflict) {
		t.Fatalf("duplicate environment identity: %v", err)
	}
	if err := svc.Disconnect(t.Context(), owner, gitprovider.GitHub, personal.ID); err != nil {
		t.Fatal(err)
	}
	synced, err := svc.SyncEnvironment(t.Context(), owner, gitprovider.EnvironmentTokens{gitprovider.GitHub: token})
	if err != nil || len(synced) != 1 || !synced[0].Managed || synced[0].Status != gitprovider.StatusVerified || synced[0].Login != "octocat" {
		t.Fatalf("sync = %+v, %v", synced, err)
	}
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, token); !errors.Is(err, gitprovider.ErrManaged) {
		t.Fatalf("Connect over a managed token = %v", err)
	}
	if err := svc.Disconnect(t.Context(), owner, gitprovider.GitHub, synced[0].ID); !errors.Is(err, gitprovider.ErrManaged) {
		t.Fatalf("Disconnect of a managed token = %v", err)
	}
	if auth, err := svc.RepositoryAuth(t.Context(), owner, remote); err != nil || auth == nil {
		t.Fatalf("RepositoryAuth with managed token = %+v, %v", auth, err)
	}

	// A refused token is kept for Settings, but clones fall back to anonymous.
	for _, tc := range []struct {
		value string
		want  error
	}{
		{"ghp_demo_replace_me", gitprovider.ErrRejected},
		{fineGrained, gitprovider.ErrTokenType},
		{readOnly, gitprovider.ErrMissingScopes},
	} {
		synced, err := svc.SyncEnvironment(t.Context(), owner, gitprovider.EnvironmentTokens{gitprovider.GitHub: tc.value})
		if err != nil || len(synced) != 1 || synced[0].Status != gitprovider.StatusInvalid || !errors.Is(synced[0].Problem, tc.want) {
			t.Fatalf("sync %q = %+v, %v", tc.value, synced, err)
		}
		list, err := svc.Connections(t.Context(), owner)
		if err != nil || len(list) != 1 || list[0].Status != gitprovider.StatusInvalid || !errors.Is(list[0].Problem, tc.want) || !list[0].Managed {
			t.Fatalf("Connections after %q = %+v, %v", tc.value, list, err)
		}
		if auth, err := svc.RepositoryAuth(t.Context(), owner, remote); auth != nil || err != nil {
			t.Fatalf("invalid token was used: %+v, %v", auth, err)
		}
	}
	var missing *gitprovider.MissingScopesError
	list, _ := svc.Connections(t.Context(), owner)
	if !errors.As(list[0].Problem, &missing) || strings.Join(missing.Scopes, ",") != "repo" {
		t.Fatalf("stored scope problem = %v", list[0].Problem)
	}

	// Clearing the variable removes the managed token and unlocks Settings.
	if _, err := svc.SyncEnvironment(t.Context(), owner, nil); err != nil {
		t.Fatal(err)
	}
	if list, _ := svc.Connections(t.Context(), owner); len(list) != 0 {
		t.Fatalf("Connections after clearing = %+v", list)
	}
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, token); err != nil {
		t.Fatalf("Connect after clearing = %v", err)
	}
}
