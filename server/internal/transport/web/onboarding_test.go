package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm/filestore"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	"github.com/soumajitgh/mobius/server/internal/platform/database"
	"github.com/soumajitgh/mobius/server/internal/platform/event"
	"github.com/soumajitgh/mobius/server/internal/transport/web"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

func TestOnboardingSteps(t *testing.T) {
	const account, gitStep, llmStep, complete = "/web/onboarding", "/web/onboarding/git", "/web/onboarding/llm", "/web/onboarding/complete"
	// start creates the account and returns a client signed in by that step.
	start := func(t *testing.T) (func(method, path string, form url.Values, htmx bool) *httptest.ResponseRecorder, *identity.Service, *gitprovider.Service) {
		ctx := t.Context()
		db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "onboarding.db"))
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
		log := zap.NewNop().Sugar()
		secret := make([]byte, 32)
		ids := identity.New(identitysqlite.New(db.DB), secret, log)
		git, err := gitprovider.New(db.DB, secret, gitprovider.NewRegistry(gitStub{}))
		if err != nil {
			t.Fatal(err)
		}
		store, err := filestore.New(filepath.Join(t.TempDir(), "credentials", "providers.json"), secret)
		if err != nil {
			t.Fatal(err)
		}
		allow := make(chan struct{})
		close(allow)
		models := llm.NewService(store, validator{}, chatGPT{allow: allow})
		routes := chi.NewRouter()
		routes.Mount("/web", web.Routes(ctx, system.New(event.New(16), time.Now), ids, models, git, web.Projects{}, nil, func(next http.Handler) http.Handler { return next }, log))
		var session []*http.Cookie
		request := func(method, path string, form url.Values, htmx bool) *httptest.ResponseRecorder {
			r := httptest.NewRequest(method, "http://127.0.0.1"+path, strings.NewReader(form.Encode()))
			r.RemoteAddr = "127.0.0.1:54321"
			r.Header.Set("Origin", "http://127.0.0.1")
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			if htmx {
				r.Header.Set("HX-Request", "true")
			}
			for _, c := range session {
				r.AddCookie(c)
			}
			w := httptest.NewRecorder()
			routes.ServeHTTP(w, r)
			return w
		}
		redirects(t, request("GET", gitStep, nil, false), account)
		expect(t, request("GET", account, nil, false), 200, `aria-current="step"`)
		password := "a sufficiently long passphrase"
		created := request("POST", account, url.Values{"name": {"Ada Lovelace"}, "email": {"ada@example.com"}, "password": {password}, "password_confirmation": {password}}, false)
		redirects(t, created, gitStep)
		// Without the new session, the remaining steps require sign-in.
		redirects(t, request("GET", gitStep, nil, false), "/web/signin")
		redirects(t, request("POST", complete, nil, false), "/web/signin")
		session = created.Result().Cookies()
		redirects(t, request("GET", "/web/", nil, false), gitStep)
		redirects(t, request("GET", account, nil, false), gitStep)
		return request, ids, git
	}
	finished := func(t *testing.T, request func(string, string, url.Values, bool) *httptest.ResponseRecorder) {
		t.Helper()
		expect(t, request("GET", "/web/", nil, false), 200, "")
		redirects(t, request("GET", gitStep, nil, false), "/web/")
		expect(t, request("GET", account, nil, false), 404, "")
	}

	t.Run("connect", func(t *testing.T) {
		request, ids, git := start(t)
		page := request("GET", gitStep, nil, false)
		expect(t, page, 200, `href="/web/onboarding/git?provider=github"`)
		expect(t, page, 200, "Skip for now")
		if strings.Contains(page.Body.String(), "?provider=gitlab") {
			t.Fatal("linked to a provider the server does not support")
		}
		form := request("GET", gitStep+"?provider=github", nil, false)
		expect(t, form, 200, "Connect GitHub")
		expect(t, form, 200, "Classic personal access token")
		expect(t, form, 200, `href="https://mobius.soumajit.dev/docs/guides/connect-git-provider#github"`)

		rejected := request("POST", gitStep, url.Values{"provider": {"github"}, "token": {"wrong-token"}}, false)
		expect(t, rejected, 422, "GitHub rejected this token.")
		if strings.Contains(rejected.Body.String(), "wrong-token") {
			t.Fatal("rejected token was echoed back")
		}
		expect(t, request("POST", gitStep, url.Values{"provider": {"gitlab"}, "token": {gitToken}}, false), 400, "")

		redirects(t, request("POST", gitStep, url.Values{"provider": {"github"}, "token": {gitToken}}, false), gitStep)
		page = request("GET", gitStep, nil, false)
		expect(t, page, 200, "@octocat")
		expect(t, page, 200, `href="/web/onboarding/llm">Continue</a>`)
		redirects(t, request("GET", "/web/", nil, false), gitStep)

		page = request("GET", llmStep, nil, false)
		expect(t, page, 200, `href="/web/onboarding/llm?provider=chatgpt"`)
		expect(t, page, 200, "Skip for now")
		expect(t, request("GET", llmStep+"?provider=anthropic", nil, false), 200, "Connect Anthropic")
		rejected = request("POST", llmStep, url.Values{"provider": {"anthropic"}, "api_key": {"example-invalid-key"}}, false)
		expect(t, rejected, 422, "The provider rejected this key.")
		if strings.Contains(rejected.Body.String(), "example-invalid-key") {
			t.Fatal("rejected key was echoed back")
		}
		expect(t, request("POST", llmStep, url.Values{"provider": {"unknown"}}, false), 400, "")
		redirects(t, request("POST", llmStep, url.Values{"provider": {"anthropic"}, "api_key": {"example-key"}}, false), llmStep)
		page = request("GET", llmStep, nil, false)
		expect(t, page, 200, "Finish setup")
		if strings.Contains(page.Body.String(), "?provider=anthropic") {
			t.Fatal("offered a provider that is already connected")
		}
		redirects(t, request("POST", complete, nil, false), "/web/")
		finished(t, request)
		owner, err := ids.Owner(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if connections, err := git.Connections(t.Context(), owner.ID); err != nil || len(connections) != 1 {
			t.Fatal(connections, err)
		}
	})
	t.Run("ChatGPT", func(t *testing.T) {
		request, _, _ := start(t)
		started := request("POST", llmStep, url.Values{"provider": {"chatgpt"}}, false)
		status := started.Header().Get("Location")
		if started.Code != 303 || !strings.HasPrefix(status, llmStep+"/oauth/") {
			t.Fatal(started.Code, status)
		}
		// The status page stays inside setup until the sign-in finishes.
		for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			w := request("GET", status, nil, false)
			if w.Code == 303 {
				redirects(t, w, llmStep)
				break
			}
			expect(t, w, 200, status+"/cancel")
			if time.Now().After(deadline) {
				t.Fatal("sign-in did not finish")
			}
		}
		expect(t, request("GET", llmStep, nil, false), 200, "Connected")
	})
	t.Run("skip", func(t *testing.T) {
		request, _, _ := start(t)
		redirects(t, request("POST", complete, nil, false), "/web/")
		finished(t, request)
	})
}

func redirects(t *testing.T, w *httptest.ResponseRecorder, location string) {
	t.Helper()
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != location {
		t.Fatalf("response %d to %q, want a redirect to %q", w.Code, w.Header().Get("Location"), location)
	}
}
