package restapi_test

import (
	"errors"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/filestore"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/providers"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
	"github.com/soumajitgh/mobius/apps/server/migrations"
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
	const adminEmail, password = "admin@example.org", "example test password"
	if _, err := users.Bootstrap(ctx, identity.BootstrapInput{Name: "Admin User", Email: adminEmail, Password: password, Confirmation: password}); err != nil {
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
	router := restapi.Router(ctx, restapi.Services{
		System:       system.New(journal, time.Now),
		Journal:      journal,
		SystemStream: restapi.NewSystemStream(journal),
		Identity:     users,
		LLM:          llm.NewService(store, validator, nil),
		Logger:       log,
	})

	const route = "/api/v1/providers/openai/connections"
	check := func(method, path, input, token string, status int, body string) *httptest.ResponseRecorder {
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
		return w
	}
	check("GET", route, "", "", 401, "invalid_credentials")
	for _, path := range []string{"/api/v1/connections/llm", "/api/v1/connections/git", "/api/v1/agent-credentials"} {
		check("GET", path, "", admin.Access, 404, "not_found")
	}
	created := check("POST", route, `{"name":"Work","api_key":"example-valid-key"}`, admin.Access, 201, `"auth_method":"api_key"`)
	var first providerhttp.ProviderConnection
	if err := decodeData(created.Body.Bytes(), &first); err != nil || first.ID == "" {
		t.Fatalf("connection: %v, %v", first, err)
	}
	path := route + "/" + first.ID
	check("POST", route, `{"api_key":"example-valid-key"}`, admin.Access, 201, `"provider_id":"openai"`)
	check("GET", "/api/v1/providers/openai", "", admin.Access, 200, `"connection_count":2`)
	check("GET", route, "", admin.Access, 200, first.ID)
	check("GET", "/api/v1/providers/anthropic/connections/"+first.ID, "", admin.Access, 404, "not_found")
	check("PATCH", path, `{"api_key":"example-valid-key"}`, admin.Access, 200, `"name":"Work"`)
	check("PATCH", path, `{"api_key":"example-invalid-key"}`, admin.Access, 422, "provider_key_rejected")
	if got, err := store.GetConnection(ctx, principal.User.ID, first.ID); err != nil || got.APIKey != "example-valid-key" {
		t.Fatal("rejected replacement changed the previously accepted key", err)
	}
	check("DELETE", path, "", admin.Access, 204, "")
	if _, err := store.GetConnection(ctx, principal.User.ID, first.ID); !errors.Is(err, llm.ErrNotFound) {
		t.Fatal("delete did not remove key", err)
	}
	check("GET", "/api/v1/providers/openai", "", admin.Access, 200, `"connection_count":1`)

	managed := llm.Connection{Metadata: llm.ConnectionMetadata{ID: "env-ollama", Provider: llm.ProviderOllama, AuthType: llm.AuthAPIKey}, BaseURL: "http://localhost:11434", APIKey: "example-valid-key"}
	if err := store.SyncEnvironmentKeys(ctx, principal.User.ID, []llm.Connection{managed}); err != nil {
		t.Fatal(err)
	}
	check("GET", "/api/v1/providers/ollama", "", admin.Access, 200, `"auth_methods":[]`)
	check("GET", "/api/v1/providers/ollama/connections/env-ollama", "", admin.Access, 200, `"managed":true`)
	check("DELETE", "/api/v1/providers/ollama/connections/env-ollama", "", admin.Access, 409, "provider_connection_managed")
	check("GET", "/api/v1/providers/connections?category=git", "", admin.Access, 200, `"items":[]`)
	check("POST", route, `{"token":"example-invalid-key"}`, admin.Access, 400, "invalid_input")
	check("GET", "/api/v1/providers?connected=false&category=git", "", admin.Access, 200, `"category":"git"`)
}
