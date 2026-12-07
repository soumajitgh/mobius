package api_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/event"
	"github.com/soumajitgh/mobius/server/internal/httpserver"
	"github.com/soumajitgh/mobius/server/internal/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/llm/filestore"
	"github.com/soumajitgh/mobius/server/internal/llm/providers"
	"github.com/soumajitgh/mobius/server/internal/system"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

type providerTransport func(*http.Request) (*http.Response, error)

func (f providerTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestOpenAIProviderConnection(t *testing.T) {
	ctx := t.Context()
	log := zap.NewNop().Sugar()
	key := make([]byte, 32)
	root := t.TempDir()
	db, err := database.OpenSQLite(ctx, filepath.Join(root, "mobius.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Pool.Close()
	mig, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mig.Up(ctx); err != nil {
		t.Fatal(err)
	}
	users := identity.New(identitysqlite.New(db.DB), key, log)
	const adminEmail, memberEmail, password = "admin@example.org", "member@example.org", "example test password"
	if err := users.Bootstrap(ctx, identity.BootstrapInput{Email: adminEmail, Password: password, Confirmation: password}); err != nil {
		t.Fatal(err)
	}
	if err := users.Create(ctx, identity.CreateAccountInput{
		AccountInput: identity.AccountInput{Name: "Test member", Email: memberEmail, Password: password},
		Role:         "user",
	}); err != nil {
		t.Fatal(err)
	}
	signIn := func(email string) (identity.Pair, identity.Principal) {
		t.Helper()
		pair, err := users.Login(ctx, identity.LoginInput{Email: email, Password: password}, "", "", false)
		if err != nil {
			t.Fatal(err)
		}
		principal, err := users.Authenticate(ctx, pair.Access)
		if err != nil {
			t.Fatal(err)
		}
		return pair, principal
	}
	admin, principal := signIn(adminEmail)
	member, _ := signIn(memberEmail)
	store, err := filestore.New(filepath.Join(root, "credentials", "providers.json"), key)
	if err != nil {
		t.Fatal(err)
	}
	validator := providers.NewValidator(providerTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.String() != "https://api.openai.com/v1/models" {
			t.Errorf("unexpected validation request: %s %s", r.Method, r.URL)
		}
		status := http.StatusUnauthorized
		if r.Header.Get("Authorization") == "Bearer example-valid-key" {
			status = http.StatusOK
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader("example-upstream-detail"))}, nil
	}))
	journal := event.New(100)
	router := httpserver.Router(ctx, system.New(journal, time.Now), journal, httpserver.NewStream(journal, api.WriteProblem), users, llm.NewService(store, validator, nil), nil, config.Config{}, log)

	const route = "/api/v1/agent-credentials"
	check := func(method, path, input, token string, status int, body string) {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(input))
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		if w.Code != status || !strings.Contains(w.Body.String(), body) {
			t.Fatalf("%s %s returned %d, want %d with %q", method, path, w.Code, status, body)
		}
		for _, secret := range []string{"example-valid-key", "example-invalid-key", "example-upstream-detail"} {
			if strings.Contains(w.Body.String(), secret) {
				t.Error("response disclosed provider secret or upstream body")
			}
		}
	}
	check("GET", route, "", "", 401, "invalid_credentials")
	check("POST", route, `{"id":"personal","provider":"openai","api_key":"example-valid-key"}`, admin.Access, 200, `"auth_type":"api_key"`)
	check("POST", route, `{"id":"personal","provider":"openai","api_key":"example-invalid-key"}`, admin.Access, 422, "provider_key_rejected")
	check("GET", route, "", admin.Access, 200, `"id":"personal"`)
	check("GET", route, "", member.Access, 200, "[]")
	check("DELETE", route+"/personal", "", member.Access, 404, "not_found")
	if got, err := store.GetConnection(ctx, principal.User.ID, "personal"); err != nil || got.APIKey != "example-valid-key" {
		t.Fatal("rejected replacement changed the previously accepted key", err)
	}
	check("DELETE", route+"/personal", "", admin.Access, 204, "")
	if _, err := store.GetConnection(ctx, principal.User.ID, "personal"); !errors.Is(err, llm.ErrNotFound) {
		t.Fatal("delete did not remove the stored key", err)
	}
}
