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
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm/filestore"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	"github.com/soumajitgh/mobius/server/internal/platform/config"
	"github.com/soumajitgh/mobius/server/internal/platform/database"
	"github.com/soumajitgh/mobius/server/internal/platform/event"
	"github.com/soumajitgh/mobius/server/internal/transport/api"
	"github.com/soumajitgh/mobius/server/internal/transport/httpserver"
	"github.com/soumajitgh/mobius/server/internal/transport/web"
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

type chatGPT struct {
	allow     <-chan struct{}
	returnURL chan string // receives the return address when set
}

func (c chatGPT) SignIn(ctx context.Context, _ string, _ *llm.OAuthTokens, open llm.BrowserOpener, returnURL string) (llm.OAuthTokens, error) {
	if c.returnURL != nil {
		c.returnURL <- returnURL
	}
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
	if _, err := ids.Bootstrap(ctx, identity.BootstrapInput{Name: "First Admin", Email: first, Password: password, Confirmation: password}); err != nil {
		t.Fatal(err)
	}
	if err := ids.CompleteOnboarding(ctx); err != nil {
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
	git, err := gitprovider.New(db.DB, secret, gitprovider.NewRegistry(providers...))
	if err != nil {
		t.Fatal(err)
	}
	var services web.Projects
	var builds *projectServices
	if projects != noProjects {
		builds = newProjectServicesWithRuntime(t, db.DB, filepath.Join(dir, "projects"), runtime)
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

func TestAdminProviderForms(t *testing.T) {
	f := setup(t, nil)
	const settings = "/web/settings/llm"
	const providers, connect, profiles = "/web/settings/providers", "/web/settings/providers/connect", "/web/settings/llm-profiles"
	page := f.request("GET", settings, f.first, nil, false)
	expect(t, page, 200, "<title>Mobius · LLM configuration</title>")
	expect(t, page, 200, `href="/web/settings" class="admin-nav-link admin-nav-settings-link" title="Settings" aria-current="page"`)
	expect(t, page, 200, `<h2 id="providers-title" class="text-base font-semibold tracking-tight">Providers</h2>`)
	expect(t, page, 200, `href="/web/settings/providers/connect?provider=anthropic"`)
	expect(t, page, 200, `<img src="/web/assets/logos/openai.svg" alt="" class="llm-logo-mono"`)
	expect(t, f.request("GET", "/web/assets/logos/claude-color.svg", f.first, nil, false), 200, "<svg")
	if w := f.request("GET", settings, adminSession{}, nil, false); w.Code != 303 || w.Header().Get("Location") != "/web/signin" {
		t.Fatal("settings did not require sign-in")
	}
	for _, oldPath := range []string{"/web/providers", "/web/providers/connect", "/web/llm-profiles", profiles + "/new"} {
		expect(t, f.request("GET", oldPath, f.first, nil, false), 404, "")
	}
	chooser := f.request("GET", connect, f.first, nil, false)
	for _, provider := range []string{"ChatGPT subscription", "Claude subscription", "Antigravity subscription", "OpenAI API", "Anthropic API", "Google Gemini API", "OpenRouter API"} {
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
	if strings.Contains(list.Body.String(), "example-valid-key") {
		t.Fatal("provider list exposed the key")
	}
	if strings.Contains(list.Body.String(), `id="profiles"`) || strings.Contains(list.Body.String(), "Add profile") {
		t.Fatal("LLM settings page still rendered LLM profiles")
	}
	_, actions, _ := strings.Cut(list.Body.String(), `class="admin-header-actions"`)
	header, _, _ := strings.Cut(actions, "</header>")
	if !strings.Contains(header, "Connect provider") || strings.Contains(header, "Add profile") {
		t.Fatal("LLM setup should prompt only for a provider")
	}
	starters, err := f.sdk.ListProfiles(t.Context(), f.first.owner)
	if err != nil || len(starters) != 1 || starters[0].ConnectionID != c || starters[0].Name != "claude-sonnet-4-6" {
		t.Fatal(starters, err)
	}
	expect(t, f.request("POST", providers+"/"+c+"/remove", f.first, nil, false), 409, "used by an LLM profile")
	expect(t, f.request("POST", providers+"/"+c+"/replace", f.first, url.Values{"api_key": {"example-replacement"}}, false), 303, "")
	got, err := f.store.GetConnection(t.Context(), f.first.owner, c)
	if err != nil || got.Metadata.Name != "Team account" || got.APIKey != "example-replacement" {
		t.Fatal("replacing the key changed the connection identity", err)
	}
	if err := f.sdk.DeleteProfile(t.Context(), f.first.owner, starters[0].ID); err != nil {
		t.Fatal(err)
	}
	expect(t, f.request("POST", providers+"/"+c+"/remove", f.first, nil, false), 303, "")
}

func TestChatGPTReturnsToMobius(t *testing.T) {
	returnURL := make(chan string, 1)
	f := setup(t, chatGPT{returnURL: returnURL})
	input := url.Values{"provider": {"chatgpt"}, "name": {"Personal"}}
	path := f.request("POST", "/web/settings/providers/connect", f.first, input, true).Header().Get("HX-Redirect")
	address, err := url.Parse(<-returnURL)
	if err != nil || address.Scheme != "http" || address.Host != "127.0.0.1" {
		t.Fatal("unexpected return address", address, err)
	}
	// The browser arrives from another site, so without its session cookies.
	expect(t, f.request("GET", address.Path, adminSession{}, nil, false), 200, `href="`+path+`"`)
	expect(t, f.request("GET", address.Path+"x", adminSession{}, nil, false), 404, "")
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
		if w := f.request("GET", location+"/open", f.first, nil, false); w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), "https://auth.openai.com/") {
			t.Fatal("did not open the ChatGPT sign-in page", w.Code, w.Header().Get("Location"))
		}
		if page := f.waitFor(t, location, "Finish in the new tab").Body.String(); strings.Contains(page, "Continue with ChatGPT") {
			t.Fatal("the waiting step still offers the first step")
		}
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
	if err != nil || redirect.Path != settings || redirect.Query().Get("saved") == "" {
		t.Fatal("OAuth redirect did not report saved connection", saved.Header().Get("HX-Redirect"), err)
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

// openSignIn follows the first step of a sign-in, which leads to link, and
// waits for the second one, which takes the code.
func (f fixture) openSignIn(t *testing.T, path, link string) {
	t.Helper()
	first := f.waitFor(t, path, path+"/open").Body.String()
	if !strings.Contains(first, "Continue with") || strings.Contains(first, "Sign-in code") {
		t.Fatal("the first step does not only open the sign-in page")
	}
	w := f.request("GET", path+"/open", f.first, nil, false)
	if w.Code != 303 || w.Header().Get("Location") != link {
		t.Fatal("did not open the sign-in page", w.Code, w.Header().Get("Location"))
	}
	if second := f.waitFor(t, path, "Sign-in code").Body.String(); strings.Contains(second, "Continue with") {
		t.Fatal("the code step still offers the first step")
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
