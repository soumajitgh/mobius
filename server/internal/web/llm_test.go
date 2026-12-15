package web_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/event"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/httpserver"
	"github.com/soumajitgh/mobius/server/internal/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/llm/filestore"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/system"
	"github.com/soumajitgh/mobius/server/internal/web"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

type validator struct{}

func (validator) ValidateAPIKey(_ context.Context, provider, key string) ([]string, error) {
	if key == "example-invalid-key" {
		return nil, llm.ErrProviderRejected
	}
	if provider == "anthropic" {
		return []string{"claude-sonnet-4-6"}, nil
	}
	return nil, nil
}

type chatGPT struct{ allow <-chan struct{} }

func (c chatGPT) SignIn(ctx context.Context, _ string, _ *llm.OAuthTokens, open llm.BrowserOpener) (llm.OAuthTokens, error) {
	if err := open(ctx, "https://auth.openai.com/api/accounts/authorize?state=example"); err != nil {
		return llm.OAuthTokens{}, err
	}
	select {
	case <-ctx.Done():
		return llm.OAuthTokens{}, ctx.Err()
	case <-c.allow:
		return llm.OAuthTokens{
			ClientID: "example-client", Subject: "example-subject", IDToken: "example-id-token",
			AccessToken: "example-access-token", RefreshToken: "example-refresh-token",
			Scope: "resource.invoke chatgpt.tokens.use.direct", ExpiresAt: time.Now().Add(time.Hour),
		}, nil
	}
}

func (chatGPT) Refresh(context.Context, llm.OAuthTokens) (llm.OAuthTokens, error) {
	return llm.OAuthTokens{}, llm.ErrProviderUnavailable
}

func (chatGPT) Revoke(context.Context, llm.OAuthTokens) error { return nil }

type adminSession struct {
	owner uuid.UUID
	token string
}

type fixture struct {
	router http.Handler
	store  *filestore.Store
	sdk    *llm.Service
	first  adminSession
	second adminSession
	ids    *identity.Service
	git    *gitprovider.Service
	builds *projectServices
}

func setup(t *testing.T, oauth llm.ChatGPTAuthenticator) fixture {
	t.Helper()
	return newFixture(t, oauth, noProjects)
}

// Project modes for newFixture.
const (
	noProjects = iota
	withProjects
)

// newFixture serves the admin dashboard. With projects, it uses a real
// project registry and a session manager with a scripted runtime.
func newFixture(t *testing.T, oauth llm.ChatGPTAuthenticator, projects int) fixture {
	t.Helper()
	return newMonitoredFixture(t, oauth, projects, nil)
}

// newMonitoredFixture is newFixture with a metrics collector.
func newMonitoredFixture(t *testing.T, oauth llm.ChatGPTAuthenticator, projects int, monitor web.Monitor) fixture {
	return newFixtureWithGit(t, oauth, projects, monitor, gitStub{})
}

func newFixtureWithGit(t *testing.T, oauth llm.ChatGPTAuthenticator, projects int, monitor web.Monitor, providers ...gitprovider.Provider) fixture {
	return newFixtureWithOptions(t, oauth, projects, monitor, scriptedRunner{}, providers...)
}

func newFixtureWithRuntime(t *testing.T, runtime session.Runtime) fixture {
	return newFixtureWithOptions(t, nil, withProjects, nil, runtime)
}

func newFixtureWithOptions(t *testing.T, oauth llm.ChatGPTAuthenticator, projects int, monitor web.Monitor, runtime session.Runtime, providers ...gitprovider.Provider) fixture {
	t.Helper()
	ctx := t.Context()
	dir := t.TempDir()
	secret := make([]byte, 32)
	log := zap.NewNop().Sugar()
	db, err := database.OpenSQLite(ctx, filepath.Join(dir, "mobius.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Pool.Close() })
	migration, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migration.Up(ctx); err != nil {
		t.Fatal(err)
	}
	ids := identity.New(identitysqlite.New(db.DB), secret, log)
	const first, password = "first@example.test", "example test password"
	if err := ids.Bootstrap(ctx, identity.BootstrapInput{Name: "First Admin", Email: first, Password: password, Confirmation: password}); err != nil {
		t.Fatal(err)
	}
	login := func(email string) adminSession {
		t.Helper()
		pair, err := ids.Login(ctx, identity.LoginInput{Email: email, Password: password}, "", "", true)
		if err != nil {
			t.Fatal(err)
		}
		p, err := ids.Authenticate(ctx, pair.Access)
		if err != nil {
			t.Fatal(err)
		}
		return adminSession{owner: p.User.ID, token: pair.Access}
	}
	store, err := filestore.New(filepath.Join(dir, "credentials", "providers.json"), secret)
	if err != nil {
		t.Fatal(err)
	}
	sdk := llm.NewService(store, validator{}, oauth)
	journal := event.New(50)
	git, err := gitprovider.New(db.Pool, secret, gitprovider.NewRegistry(providers...))
	if err != nil {
		t.Fatal(err)
	}
	var services web.Projects
	var builds *projectServices
	if projects != noProjects {
		builds = newProjectServicesWithRuntime(t, db.Pool, filepath.Join(dir, "projects"), runtime)
		services = builds.admin()
	}
	router := httpserver.Router(ctx, system.New(journal, time.Now), journal, httpserver.NewStream(journal, api.WriteProblem), ids, sdk, git, services, monitor, config.Config{}, log)
	return fixture{router: router, store: store, sdk: sdk, first: login(first), second: login(first), ids: ids, git: git, builds: builds}
}

func (f fixture) request(method, path string, user adminSession, values url.Values, htmx bool) *httptest.ResponseRecorder {
	return f.send(method, path, user, values, htmx, "127.0.0.1:54321", "http://127.0.0.1")
}

func (f fixture) send(method, path string, user adminSession, values url.Values, htmx bool, peer, origin string) *httptest.ResponseRecorder {
	path, _, _ = strings.Cut(path, "#")
	r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(values.Encode()))
	r.RemoteAddr = peer
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", origin)
	}
	if htmx {
		r.Header.Set("HX-Request", "true")
	}
	if user.token != "" {
		r.AddCookie(&http.Cookie{Name: "mobius_access", Value: user.token})
	}
	w := httptest.NewRecorder()
	f.router.ServeHTTP(w, r)
	return w
}

func expect(t *testing.T, w *httptest.ResponseRecorder, status int, text string) {
	t.Helper()
	if w.Code != status || !strings.Contains(w.Body.String(), text) {
		t.Fatalf("response %d, want %d containing %q", w.Code, status, text)
	}
}

func TestAdminProviderAndLLMProfileForms(t *testing.T) {
	f := setup(t, nil)
	const settings = "/web/settings/llm"
	const providers, connect, profiles = "/web/settings/providers", "/web/settings/providers/connect", "/web/settings/llm-profiles"
	page := f.request("GET", settings, f.first, nil, false)
	expect(t, page, 200, "<title>Mobius · LLM configuration</title>")
	expect(t, page, 200, `href="/web/settings/llm" class="admin-nav-link" title="LLM configuration" aria-current="page"`)
	expect(t, page, 200, `<h2 id="providers-title" class="text-base font-semibold tracking-tight">Providers</h2>`)
	expect(t, page, 200, `href="/web/settings/providers/connect?provider=anthropic"`)
	expect(t, page, 200, `<img src="/web/assets/logos/openai.svg" alt="" class="llm-logo-mono"`)
	expect(t, f.request("GET", "/web/assets/logos/claude-color.svg", f.first, nil, false), 200, "<svg")
	if w := f.request("GET", settings, adminSession{}, nil, false); w.Code != 303 || w.Header().Get("Location") != "/web/signin" {
		t.Fatal("settings did not require sign-in")
	}
	for _, oldPath := range []string{"/web/providers", "/web/providers/connect", "/web/llm-profiles"} {
		expect(t, f.request("GET", oldPath, f.first, nil, false), 404, "")
	}
	chooser := f.request("GET", connect, f.first, nil, false)
	for _, provider := range []string{"ChatGPT", "OpenAI Platform", "Anthropic", "Google Gemini", "OpenRouter"} {
		expect(t, chooser, 200, provider)
	}
	key := url.Values{"provider": {"anthropic"}, "name": {"Team account"}, "api_key": {"example-invalid-key"}}
	expect(t, f.send("POST", connect, f.first, key, true, "127.0.0.1:54321", "http://elsewhere.test"), 403, "")
	result := f.request("POST", connect, f.first, key, true)
	expect(t, result, 200, "The provider rejected this key.")
	if strings.Contains(result.Body.String(), "example-invalid-key") || strings.Contains(result.Body.String(), "<html") {
		t.Fatal("HTMX error exposed the key or returned a full page")
	}
	key.Set("api_key", "example-valid-key")
	result = f.request("POST", connect, f.first, key, true)
	if result.Code != 200 || !strings.HasPrefix(result.Header().Get("HX-Redirect"), settings+"?saved=") {
		t.Fatal("successful save did not redirect", result.Code)
	}
	connections, err := f.sdk.ListConnections(t.Context(), f.first.owner)
	if err != nil || len(connections) != 1 || connections[0].Name != "Team account" {
		t.Fatal("connection name was not persisted", err)
	}
	c := connections[0].ID
	list := f.request("GET", result.Header().Get("HX-Redirect"), f.first, nil, false)
	expect(t, list, 200, "Team account")
	expect(t, list, 200, "Connection saved.")
	expect(t, list, 200, "Connection saved.")
	starters, err := f.sdk.ListProfiles(t.Context(), f.first.owner)
	if err != nil || len(starters) != 1 || starters[0].ConnectionID != c || starters[0].Name != "claude-sonnet-4-6" {
		t.Fatal(starters, err)
	}
	expect(t, f.request("POST", profiles+"/"+starters[0].ID+"/remove", f.first, nil, false), 303, "")
	if strings.Contains(list.Body.String(), "example-valid-key") {
		t.Fatal("provider list exposed the key")
	}
	expect(t, f.request("GET", profiles+"/new", f.first, nil, false), 200, "Team account · Anthropic")
	profile := url.Values{"connection": {c}, "model": {"claude-sonnet-4-6"}, "thinking": {"xhigh"}}
	expect(t, f.request("POST", profiles+"/new", f.first, profile, true), 200, "Choose a supported thinking level.")
	profile.Set("thinking", "high")
	result = f.request("POST", profiles+"/new", f.first, profile, false)
	expect(t, result, 303, "")
	profileSettings := f.request("GET", result.Header().Get("Location"), f.first, nil, false)
	expect(t, profileSettings, 200, "claude-sonnet-4-6")
	expect(t, profileSettings, 200, "Profile saved.")
	expect(t, profileSettings, 200, "Team account")
	// The profile is listed under its connection with Claude's logo, and its
	// thinking dropdown shows the saved level.
	expect(t, profileSettings, 200, `src="/web/assets/logos/anthropic.svg"`)
	expect(t, profileSettings, 200, `aria-label="Team account profiles"`)
	expect(t, profileSettings, 200, `data-connection="`+c+`" data-lab="Anthropic" data-thinking="supported"`)
	expect(t, profileSettings, 200, `src="/web/assets/logos/claude-color.svg"`)
	expect(t, profileSettings, 200, `<option value="3" selected>High</option>`)
	expect(t, profileSettings, 200, `data-profile-search`)
	_, actions, _ := strings.Cut(profileSettings.Body.String(), `class="admin-header-actions"`)
	header, _, _ := strings.Cut(actions, "</header>")
	if !strings.Contains(header, "Connect provider") || strings.Contains(header, "Add profile") {
		t.Fatal("LLM setup should prompt only for a provider")
	}
	expect(t, f.request("GET", profiles+"/new?connection="+c, f.first, nil, true), 200, `<option value="`+c+`" selected>`)
	expect(t, f.request("POST", providers+"/"+c+"/remove", f.first, nil, false), 409, "used by an LLM profile")
	expect(t, f.request("POST", providers+"/"+c+"/replace", f.first, url.Values{"api_key": {"example-replacement"}}, false), 303, "")
	got, err := f.store.GetConnection(t.Context(), f.first.owner, c)
	if err != nil || got.Metadata.Name != "Team account" || got.APIKey != "example-replacement" {
		t.Fatal("replacing the key changed the connection identity", err)
	}
	location, err := url.Parse(result.Header().Get("Location"))
	if err != nil || location.Path != settings || !strings.HasPrefix(location.Fragment, "profile-") {
		t.Fatal("profile save did not redirect to its settings section", result.Header().Get("Location"))
	}
	profileID := location.Query().Get("saved")
	catalog := f.request("GET", providers+"/"+c+"/models", f.first, nil, false)
	expect(t, catalog, 200, `"claude-sonnet-4-6":["low","medium","high"]`)
	expect(t, f.request("GET", providers+"/missing/models", f.first, nil, false), 404, "")
	level := url.Values{"model": {"claude-sonnet-4-6"}, "level": {"4"}}
	expect(t, f.request("POST", profiles+"/"+profileID+"/thinking", f.first, level, false), 422, "")
	level.Set("level", "1")
	expect(t, f.request("POST", profiles+"/"+profileID+"/thinking", f.first, level, false), 303, "")

	expect(t, f.request("GET", profiles+"/"+profileID+"/edit", f.first, nil, false), 200, `<option value="low" selected>Low</option>`)
	expect(t, f.request("POST", profiles+"/"+profileID+"/remove", f.first, nil, false), 303, "")
	expect(t, f.request("POST", providers+"/"+c+"/remove", f.first, nil, false), 303, "")
}

func TestAdminChatGPTOAuth(t *testing.T) {
	allow := make(chan struct{}, 1)
	f := setup(t, chatGPT{allow: allow})
	const settings = "/web/settings/llm"
	const providers = "/web/settings/providers"
	const connect = providers + "/connect"
	input := url.Values{"provider": {"chatgpt"}, "name": {"Personal ChatGPT"}}
	expect(t, f.send("GET", connect+"?provider=chatgpt", f.first, nil, false, "192.0.2.1:1000", ""), 200, "requires a native Mobius server")
	expect(t, f.send("POST", connect, f.first, input, true, "192.0.2.1:1000", "http://127.0.0.1"), 403, "")
	start := func() string {
		t.Helper()
		w := f.request("POST", connect, f.first, input, true)
		location := w.Header().Get("HX-Redirect")
		if w.Code != 200 || !strings.HasPrefix(location, providers+"/oauth/") {
			t.Fatal("OAuth did not return a waiting page", w.Code)
		}
		f.waitFor(t, location, "Continue with ChatGPT")
		return location
	}
	path := start()
	expect(t, f.request("GET", path, f.second, nil, true), 404, "")
	expect(t, f.request("POST", path+"/cancel", f.first, nil, false), 303, "")
	expect(t, f.request("GET", path, f.first, nil, true), 404, "")
	path = start()
	allow <- struct{}{}
	saved := f.waitFor(t, path, settings+"?saved=")
	redirect, err := url.Parse(saved.Header().Get("HX-Redirect"))
	if err != nil || redirect.Query().Get("created") != "2" {
		t.Fatal("OAuth redirect did not report created starter profiles", saved.Header().Get("HX-Redirect"), err)
	}
	c := redirect.Query().Get("saved")
	list := f.request("GET", saved.Header().Get("HX-Redirect"), f.first, nil, false)
	expect(t, list, 200, "Personal ChatGPT")
	expect(t, list, 200, "Connection saved.")
	starters, err := f.sdk.ListProfiles(t.Context(), f.first.owner)
	if err != nil || len(starters) != 2 {
		t.Fatal("ChatGPT OAuth did not create starter profiles", starters, err)
	}
	if strings.Contains(list.Body.String(), "example-access-token") {
		t.Fatal("provider list exposed an OAuth token")
	}
	expect(t, f.request("POST", providers+"/"+c+"/signout", f.first, nil, false), 303, "")
	expect(t, f.request("GET", settings, f.first, nil, false), 200, "Reconnect required")
	path = start()
	p, err := f.ids.Authenticate(t.Context(), f.first.token)
	if err != nil || f.ids.Logout(t.Context(), p) != nil {
		t.Fatal("could not revoke test session", err)
	}
	allow <- struct{}{}
	if w := f.request("GET", path, f.first, nil, true); w.Header().Get("HX-Redirect") != "/web/signin" {
		t.Fatal("expired OAuth poll did not redirect to sign in", w.Code)
	}
	connections, err := f.sdk.ListConnections(t.Context(), f.first.owner)
	if err != nil || len(connections) != 1 {
		t.Fatal("revoked session saved a connection", err)
	}
	if _, err := f.sdk.ChatGPTConnection(t.Context(), f.first.owner, c); !errors.Is(err, llm.ErrChatGPTSignInRequired) {
		t.Fatal("sign-out did not clear the active session", err)
	}
}

func (f fixture) waitFor(t *testing.T, path, value string) *httptest.ResponseRecorder {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		w := f.request("GET", path, f.first, nil, true)
		if strings.Contains(w.Body.String(), value) || strings.HasPrefix(w.Header().Get("HX-Redirect"), value) {
			return w
		}
		select {
		case <-timer.C:
			t.Fatalf("OAuth waiting page never reached %q", value)
		case <-ticker.C:
		}
	}
}
