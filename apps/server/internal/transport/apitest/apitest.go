// Package apitest runs feature API tests against the complete HTTP router.
package apitest

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	identitysqlite "github.com/soumajitgh/mobius/apps/server/internal/identity/sqlite"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/project"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/system"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/httpserver"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"go.uber.org/zap"
)

// BrowserToken is the only Git token that the fixture's provider accepts.
const BrowserToken = "ghp_example1234567890"

// browserStub is a GitHub-like provider that lists a fixed set of repositories.
type browserStub struct{}

func (browserStub) Kind() gitprovider.Kind { return gitprovider.GitHub }
func (browserStub) Name() string           { return "GitHub" }
func (browserStub) Host() string           { return "github.com" }
func (browserStub) ParseRepository(u *url.URL) (gitprovider.Repository, error) {
	owner, name, _ := strings.Cut(strings.Trim(u.Path, "/"), "/")
	return gitprovider.Repository{Owner: owner, Name: name}, nil
}
func (browserStub) Verify(_ context.Context, token string) (gitprovider.Account, error) {
	if token != BrowserToken {
		return gitprovider.Account{}, gitprovider.ErrRejected
	}
	return gitprovider.Account{Login: "octocat", Scopes: []string{"repo", "workflow"}}, nil
}
func (browserStub) Repository(context.Context, string, gitprovider.Repository) (gitprovider.RepositoryInfo, error) {
	return gitprovider.RepositoryInfo{DefaultBranch: "main"}, nil
}
func (browserStub) AuthHeader(token string) string { return "Authorization: Bearer " + token }
func (browserStub) Repositories(_ context.Context, _ string, query string, limit int) ([]gitprovider.RepositorySummary, error) {
	if query == "down" {
		return nil, gitprovider.ErrUnavailable
	}
	repos := []gitprovider.RepositorySummary{
		{Repository: gitprovider.Repository{Owner: "octocat", Name: "website"}, Description: "Company site", CloneURL: "https://github.com/octocat/website.git", DefaultBranch: "main", PushedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)},
		{Repository: gitprovider.Repository{Owner: "octocat", Name: "mobius"}, CloneURL: "https://github.com/octocat/mobius.git", DefaultBranch: "trunk", Private: true},
	}
	return gitprovider.RankRepositories(repos, query, limit), nil
}
func (browserStub) CloneURL(repo gitprovider.Repository) string {
	return "https://github.com/" + repo.String() + ".git"
}

// stubProjectSessions records deletions from a fixed set of sessions.
type stubProjectSessions struct {
	Items      []session.Session
	Deleted    []string
	RunningIDs map[string]bool
}

func (s *stubProjectSessions) Running(id string) bool { return s.RunningIDs[id] }

func (s *stubProjectSessions) Create(_ context.Context, req session.CreateRequest) (*session.Session, error) {
	item := session.Session{ID: "sessionabcde", ProjectID: req.ProjectID, OwnerID: req.OwnerID, ProfileID: req.ProfileID, Status: session.Starting}
	s.Items = append(s.Items, item)
	return &item, nil
}
func (s *stubProjectSessions) Start(context.Context, string) error { return nil }
func (s *stubProjectSessions) Get(_ context.Context, id string) (*session.Session, error) {
	for i := range s.Items {
		if s.Items[i].ID == id && !slices.Contains(s.Deleted, id) {
			return &s.Items[i], nil
		}
	}
	return nil, session.ErrNotFound
}
func (s *stubProjectSessions) SetStarred(ctx context.Context, id string, starred bool) error {
	item, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	item.StarredAt = time.Time{}
	if starred {
		item.StarredAt = time.Now()
	}
	return nil
}
func (s *stubProjectSessions) List(_ context.Context, projectID string) ([]session.Session, error) {
	var out []session.Session
	for _, item := range s.Items {
		if (projectID == "" || item.ProjectID == projectID) && !slices.Contains(s.Deleted, item.ID) {
			out = append(out, item)
		}
	}
	return out, nil
}
func (s *stubProjectSessions) Delete(_ context.Context, id string) error {
	s.Deleted = append(s.Deleted, id)
	return nil
}

// Fixture is a router with one signed-in account, a real project store and stub
// sessions.
type Fixture struct {
	T        *testing.T
	Router   http.Handler
	Users    *identity.Service
	Token    string
	Owner    uuid.UUID
	Git      *gitprovider.Service
	Projects project.Manager
	Sessions *stubProjectSessions
}

// New returns a Fixture that is cleaned up with t.
func New(t *testing.T) *Fixture {
	t.Helper()
	ctx := t.Context()
	log := zap.NewNop().Sugar()
	db, err := database.OpenSQLite(ctx, filepath.Join(t.TempDir(), "mobius.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Pool.Close() })
	mig, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mig.Up(ctx); err != nil {
		t.Fatal(err)
	}
	users := identity.New(identitysqlite.New(db.DB), make([]byte, 32), log)
	const email, password = "admin@example.org", "correct horse battery staple"
	if _, err := users.Bootstrap(ctx, identity.BootstrapInput{Name: "Admin User", Email: email, Password: password, Confirmation: password}); err != nil {
		t.Fatal(err)
	}
	pair, err := users.Login(ctx, identity.LoginInput{Email: email, Password: password}, "mobius-mobile", "127.0.0.1", false)
	if err != nil {
		t.Fatal(err)
	}
	principal, err := users.Authenticate(ctx, pair.Access)
	if err != nil {
		t.Fatal(err)
	}
	projects, err := project.New(ctx, db.DB, filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	git, err := gitprovider.New(db.DB, make([]byte, 32), gitprovider.NewRegistry(browserStub{}))
	if err != nil {
		t.Fatal(err)
	}
	sessions := &stubProjectSessions{}
	journal := event.New(16)
	svc := system.New(journal, time.Now)
	_ = svc.Start()
	router := httpserver.Router(ctx, svc, journal, httpserver.NewStream(journal, rest.WriteProblem), users, nil, git,
		httpserver.Projects{Manager: projects, Sessions: sessions, Images: stubImages{}}, nil, config.Config{}, log)
	return &Fixture{T: t, Router: router, Users: users, Token: pair.Access, Owner: principal.User.ID, Git: git, Projects: projects, Sessions: sessions}
}

// Do sends a request to the router. An empty token sends no credentials.
func (f *Fixture) Do(method, path, token, body string) *httptest.ResponseRecorder {
	f.T.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	f.Router.ServeHTTP(rec, req)
	return rec
}

// Expect checks the status and that the body contains want, and returns the body.
func (f *Fixture) Expect(rec *httptest.ResponseRecorder, status int, want string) string {
	f.T.Helper()
	body := rec.Body.String()
	if rec.Code != status || !strings.Contains(body, want) {
		f.T.Fatalf("got %d %s, want %d containing %q", rec.Code, body, status, want)
	}
	return body
}

// Decode reads body as JSON.
func Decode[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

// stubImages offers two sandbox images; only ruby is on the Docker host.
type stubImages struct{}

func (stubImages) HasImage(name string) bool { return name == "ruby" || name == "jdk" }

func (stubImages) ImageStatuses(context.Context) ([]sandbox.ImageStatus, error) {
	return []sandbox.ImageStatus{
		{Name: "jdk", Reference: "registry.example.com/mobius-jdk:21"},
		{Name: "ruby", Reference: "mobius-ruby:3.3", Available: true},
	}, nil
}

// DoJSON sends body as JSON to handler from a loopback address.
func DoJSON(t *testing.T, handler http.Handler, method, path, token string, body any) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest(method, "http://localhost:8080"+path, &buf)
	req.RemoteAddr = "127.0.0.1:43210"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
