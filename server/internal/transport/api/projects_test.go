package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	identitysqlite "github.com/soumajitgh/mobius/server/internal/modules/identity/sqlite"
	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	"github.com/soumajitgh/mobius/server/internal/platform/config"
	"github.com/soumajitgh/mobius/server/internal/platform/database"
	"github.com/soumajitgh/mobius/server/internal/platform/event"
	"github.com/soumajitgh/mobius/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/server/internal/transport/api"
	"github.com/soumajitgh/mobius/server/internal/transport/httpserver"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/server/internal/transport/web"
	"github.com/soumajitgh/mobius/server/migrations"
	"go.uber.org/zap"
)

const browserToken = "ghp_example1234567890"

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
	if token != browserToken {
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
	list    []session.Session
	deleted []string
	running map[string]bool
}

func (s *stubProjectSessions) Running(id string) bool { return s.running[id] }

func (s *stubProjectSessions) Create(_ context.Context, req session.CreateRequest) (*session.Session, error) {
	item := session.Session{ID: "sessionabcde", ProjectID: req.ProjectID, OwnerID: req.OwnerID, ProfileID: req.ProfileID, Status: session.Starting}
	s.list = append(s.list, item)
	return &item, nil
}
func (s *stubProjectSessions) Start(context.Context, string) error { return nil }
func (s *stubProjectSessions) Get(_ context.Context, id string) (*session.Session, error) {
	for i := range s.list {
		if s.list[i].ID == id && !slices.Contains(s.deleted, id) {
			return &s.list[i], nil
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
	for _, item := range s.list {
		if (projectID == "" || item.ProjectID == projectID) && !slices.Contains(s.deleted, item.ID) {
			out = append(out, item)
		}
	}
	return out, nil
}
func (s *stubProjectSessions) Delete(_ context.Context, id string) error {
	s.deleted = append(s.deleted, id)
	return nil
}

type projectFixture struct {
	t        *testing.T
	router   http.Handler
	users    *identity.Service
	token    string
	owner    uuid.UUID
	git      *gitprovider.Service
	projects project.Manager
	sessions *stubProjectSessions
}

func newProjectFixture(t *testing.T) *projectFixture {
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
	if err := users.Bootstrap(ctx, identity.BootstrapInput{Name: "Admin User", Email: email, Password: password, Confirmation: password}); err != nil {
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
	projects, err := project.New(ctx, db.Pool, filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	git, err := gitprovider.New(db.Pool, make([]byte, 32), gitprovider.NewRegistry(browserStub{}))
	if err != nil {
		t.Fatal(err)
	}
	sessions := &stubProjectSessions{}
	journal := event.New(16)
	svc := system.New(journal, time.Now)
	_ = svc.Start()
	router := httpserver.Router(ctx, svc, journal, httpserver.NewStream(journal, api.WriteProblem), users, nil, git,
		web.Projects{Manager: projects, Sessions: sessions, Images: stubImages{}}, nil, config.Config{}, log)
	return &projectFixture{t: t, router: router, users: users, token: pair.Access, owner: principal.User.ID, git: git, projects: projects, sessions: sessions}
}

func (f *projectFixture) do(method, path, token, body string) *httptest.ResponseRecorder {
	f.t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// expect checks the status and that the body contains want, and returns the body.
func (f *projectFixture) expect(rec *httptest.ResponseRecorder, status int, want string) string {
	f.t.Helper()
	body := rec.Body.String()
	if rec.Code != status || !strings.Contains(body, want) {
		f.t.Fatalf("got %d %s, want %d containing %q", rec.Code, body, status, want)
	}
	return body
}

func decodeBody[T any](t *testing.T, body string) T {
	t.Helper()
	var v T
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return v
}

func TestProjectsRequireBearer(t *testing.T) {
	f := newProjectFixture(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/projects"},
		{"POST", "/api/v1/projects"},
		{"GET", "/api/v1/projects/abcdefghijkl"},
		{"PATCH", "/api/v1/projects/abcdefghijkl"},
		{"DELETE", "/api/v1/projects/abcdefghijkl"},
		{"GET", "/api/v1/sessions"},
		{"POST", "/api/v1/projects/abcdefghijkl/sessions"},
		{"GET", "/api/v1/projects/abcdefghijkl/sessions"},
		{"PATCH", "/api/v1/projects/abcdefghijkl/sessions/abcdefghijkl"},
		{"DELETE", "/api/v1/projects/abcdefghijkl/sessions/abcdefghijkl"},
		{"GET", "/api/v1/git/sources"},
		{"GET", "/api/v1/git/sources/github/repositories"},
	} {
		rec := f.do(c.method, c.path, "", "")
		if rec.Code != http.StatusUnauthorized || !strings.HasPrefix(rec.Header().Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("%s %s without a token returned %d", c.method, c.path, rec.Code)
		}
	}
}

func TestProjectsLifecycle(t *testing.T) {
	f := newProjectFixture(t)
	const route = "/api/v1/projects"

	empty := decodeBody[api.ProjectList](t, f.expect(f.do("GET", route, f.token, ""), 200, `"projects":[]`))
	if len(empty.Projects) != 0 {
		t.Fatalf("new server lists projects: %+v", empty)
	}

	// The name defaults to the repository's.
	rec := f.do("POST", route, f.token, `{"repository_url":" https://github.com/octocat/website.git ","default_branch":"main","setup_instructions":"npm ci"}`)
	created := decodeBody[api.Project](t, f.expect(rec, 201, `"name":"website"`))
	if rec.Header().Get("Location") != route+"/"+created.Id {
		t.Fatalf("Location = %q", rec.Header().Get("Location"))
	}
	if created.RepositoryUrl != "https://github.com/octocat/website.git" || created.DefaultBranch != "main" ||
		created.SetupInstructions != "npm ci" || created.SessionCount != 0 || created.LastActivityAt != nil {
		t.Fatalf("created project = %+v", created)
	}
	if !strings.Contains(rec.Body.String(), `"last_activity_at":null`) {
		t.Fatalf("last_activity_at should be null, got %s", rec.Body.String())
	}

	// A project without a repository needs a name.
	f.expect(f.do("POST", route, f.token, `{"description":"scratch"}`), 400, `"name":"required"`)
	scratch := decodeBody[api.Project](t, f.expect(f.do("POST", route, f.token, `{"name":"Scratch"}`), 201, `"repository_url":""`))

	got := decodeBody[api.Project](t, f.expect(f.do("GET", route+"/"+created.Id, f.token, ""), 200, `"id":"`+created.Id+`"`))
	if got.Name != "website" {
		t.Fatalf("get returned %+v", got)
	}
	list := decodeBody[api.ProjectList](t, f.expect(f.do("GET", route, f.token, ""), 200, ""))
	if len(list.Projects) != 2 || list.NextCursor != nil {
		t.Fatalf("list = %+v", list)
	}

	// PATCH changes only the fields sent; an empty string clears one.
	updated := decodeBody[api.Project](t, f.expect(f.do("PATCH", route+"/"+created.Id, f.token, `{"name":"Website","default_branch":""}`), 200, `"name":"Website"`))
	if updated.DefaultBranch != "" || updated.SetupInstructions != "npm ci" || !updated.UpdatedAt.After(created.UpdatedAt) {
		t.Fatalf("update result = %+v", updated)
	}
	f.expect(f.do("PATCH", route+"/"+created.Id, f.token, `{"name":"  "}`), 400, `"name":"required"`)
	f.expect(f.do("PATCH", route+"/"+created.Id, f.token, `{"default_branch":"release/../main"}`), 400, `"default_branch":"invalid"`)
	f.expect(f.do("PATCH", route+"/"+created.Id, f.token, `{"owner":"me"}`), 400, `"body":"invalid"`)
	f.expect(f.do("PATCH", route+"/zzzzzzzzzzzz", f.token, `{"name":"x"}`), 404, "not_found")

	f.expect(f.do("DELETE", route+"/"+scratch.Id, f.token, ""), 204, "")
	f.expect(f.do("GET", route+"/"+scratch.Id, f.token, ""), 404, "not_found")
	f.expect(f.do("DELETE", route+"/"+scratch.Id, f.token, ""), 404, "not_found")
	f.expect(f.do("GET", route+"/not-an-id", f.token, ""), 404, "not_found")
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

func TestProjectSandboxImage(t *testing.T) {
	f := newProjectFixture(t)
	const route = "/api/v1/projects"

	list := decodeBody[api.SandboxImageList](t, f.expect(f.do("GET", "/api/v1/sandbox-images", f.token, ""), 200, ""))
	if len(list.Images) != 2 || list.Images[1] != (api.SandboxImage{Name: "ruby", Reference: "mobius-ruby:3.3", Available: true}) || list.Images[0].Available {
		t.Fatalf("sandbox images = %+v", list)
	}
	f.expect(f.do("GET", "/api/v1/sandbox-images", "", ""), 401, "")

	base := decodeBody[api.Project](t, f.expect(f.do("POST", route, f.token, `{"name":"Base"}`), 201, `"sandbox_image":""`))
	ruby := decodeBody[api.Project](t, f.expect(f.do("POST", route, f.token, `{"name":"Ruby","sandbox_image":" ruby "}`), 201, `"sandbox_image":"ruby"`))
	f.expect(f.do("POST", route, f.token, `{"name":"x","sandbox_image":"python"}`), 400, `"sandbox_image":"invalid"`)
	f.expect(f.do("POST", route, f.token, `{"name":"x","sandbox_image":"`+strings.Repeat("a", 64)+`"}`), 400, `"sandbox_image":"max"`)

	// The image applies to the project; an empty string returns to the base image.
	f.expect(f.do("PATCH", route+"/"+base.Id, f.token, `{"sandbox_image":"jdk"}`), 200, `"sandbox_image":"jdk"`)
	f.expect(f.do("PATCH", route+"/"+base.Id, f.token, `{"sandbox_image":"python"}`), 400, `"sandbox_image":"invalid"`)
	f.expect(f.do("PATCH", route+"/"+ruby.Id, f.token, `{"sandbox_image":""}`), 200, `"sandbox_image":""`)
	f.expect(f.do("PATCH", route+"/"+ruby.Id, f.token, `{"name":"Renamed"}`), 200, `"sandbox_image":""`)
	f.expect(f.do("GET", route+"/"+base.Id, f.token, ""), 200, `"sandbox_image":"jdk"`)
}

func TestProjectCreateValidation(t *testing.T) {
	f := newProjectFixture(t)
	const route = "/api/v1/projects"
	long := strings.Repeat("a", 201)
	for _, c := range []struct{ body, field string }{
		{`{"name":"x","repository_url":"git@github.com:octocat/website.git"}`, `"repository_url":"invalid"`},
		{`{"name":"x","repository_url":"http://github.com/octocat/website.git"}`, `"repository_url":"invalid"`},
		{`{"name":"x","repository_url":"https://user:pass@github.com/octocat/website.git"}`, `"repository_url":"invalid"`},
		{`{"name":"x","repository_url":"https://github.com/"}`, `"repository_url":"invalid"`},
		{`{"repository_url":"ssh://github.com/octocat/website.git"}`, `"repository_url":"invalid"`},
		{`{"name":"x","default_branch":"-bad"}`, `"default_branch":"invalid"`},
		{`{"name":"` + long + `"}`, `"name":"max"`},
		{`{"name":"bad\u0007name"}`, `"name":"invalid"`},
		{`{"name":"x","unknown":true}`, `"body":"invalid"`},
		{`not json`, `"body":"invalid"`},
	} {
		f.expect(f.do("POST", route, f.token, c.body), 400, c.field)
	}
	list := decodeBody[api.ProjectList](t, f.expect(f.do("GET", route, f.token, ""), 200, ""))
	if len(list.Projects) != 0 {
		t.Fatalf("invalid requests created projects: %+v", list.Projects)
	}
}

func TestProjectSessionStatsAndDelete(t *testing.T) {
	f := newProjectFixture(t)
	ctx := t.Context()
	busy, err := f.projects.Create(ctx, project.CreateRequest{Name: "Busy"})
	if err != nil {
		t.Fatal(err)
	}
	idle, err := f.projects.Create(ctx, project.CreateRequest{Name: "Idle"})
	if err != nil {
		t.Fatal(err)
	}
	early := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	late := early.Add(3 * time.Hour)
	f.sessions.list = []session.Session{
		{ID: "sess11111111", ProjectID: busy.ID, UpdatedAt: late},
		{ID: "sess22222222", ProjectID: busy.ID, UpdatedAt: early},
	}

	list := decodeBody[api.ProjectList](t, f.expect(f.do("GET", "/api/v1/projects", f.token, ""), 200, ""))
	if len(list.Projects) != 2 {
		t.Fatalf("list = %+v", list)
	}
	b, i := list.Projects[0], list.Projects[1]
	if b.Id != busy.ID {
		b, i = i, b
	}
	if b.SessionCount != 2 || b.LastActivityAt == nil || !b.LastActivityAt.Equal(late) {
		t.Fatalf("busy project stats = %d %v", b.SessionCount, b.LastActivityAt)
	}
	if i.SessionCount != 0 || i.LastActivityAt != nil {
		t.Fatalf("idle project stats = %d %v", i.SessionCount, i.LastActivityAt)
	}
	one := decodeBody[api.Project](t, f.expect(f.do("GET", "/api/v1/projects/"+busy.ID, f.token, ""), 200, ""))
	if one.SessionCount != 2 {
		t.Fatalf("get busy project = %+v", one)
	}

	// Deleting a project deletes its sessions first.
	f.expect(f.do("DELETE", "/api/v1/projects/"+busy.ID, f.token, ""), 204, "")
	slices.Sort(f.sessions.deleted)
	if !slices.Equal(f.sessions.deleted, []string{"sess11111111", "sess22222222"}) {
		t.Fatalf("deleted sessions = %v", f.sessions.deleted)
	}
	if _, err := f.projects.Get(ctx, busy.ID); err == nil {
		t.Fatal("project still listed after delete")
	}
	if _, err := f.projects.Get(ctx, idle.ID); err != nil {
		t.Fatal("deleting one project removed another", err)
	}
}

func TestGitRepositoryPicker(t *testing.T) {
	f := newProjectFixture(t)
	const sources, repos = "/api/v1/git/sources", "/api/v1/git/sources/github/repositories"

	before := decodeBody[api.GitSourceList](t, f.expect(f.do("GET", sources, f.token, ""), 200, ""))
	if len(before.Sources) != 1 || before.Sources[0].Provider != "github" || before.Sources[0].Connected || before.Sources[0].Login != nil {
		t.Fatalf("sources before connecting = %+v", before)
	}
	f.expect(f.do("GET", repos, f.token, ""), 409, "git_provider_not_connected")

	if _, err := f.git.Connect(t.Context(), f.owner, gitprovider.GitHub, browserToken); err != nil {
		t.Fatal(err)
	}
	after := decodeBody[api.GitSourceList](t, f.expect(f.do("GET", sources, f.token, ""), 200, ""))
	if !after.Sources[0].Connected || after.Sources[0].Login == nil || *after.Sources[0].Login != "octocat" || after.Sources[0].Default == nil || !*after.Sources[0].Default || after.Sources[0].Host == nil || *after.Sources[0].Host != "github.com" {
		t.Fatalf("sources after connecting = %+v", after)
	}
	f.expect(f.do("PUT", "/api/v1/git/default", f.token, `{"provider":"github"}`), 204, "")
	f.expect(f.do("PUT", "/api/v1/git/default", f.token, `{"provider":"gitlab"}`), 404, "not_found")
	f.expect(f.do("PUT", "/api/v1/git/default", f.token, `{"provider":"BAD!"}`), 400, `"provider":"invalid"`)
	if strings.Contains(f.do("GET", sources, f.token, "").Body.String(), browserToken) {
		t.Fatal("sources disclosed the token")
	}

	all := decodeBody[api.GitRepositoryList](t, f.expect(f.do("GET", repos, f.token, ""), 200, ""))
	if len(all.Repositories) != 2 {
		t.Fatalf("repositories = %+v", all)
	}
	site := all.Repositories[0]
	if site.FullName != "octocat/website" || site.CloneUrl != "https://github.com/octocat/website.git" ||
		site.PushedAt == nil || all.Repositories[1].PushedAt != nil || !all.Repositories[1].Private {
		t.Fatalf("repositories = %+v", all)
	}
	matched := decodeBody[api.GitRepositoryList](t, f.expect(f.do("GET", repos+"?query=mob&limit=5", f.token, ""), 200, ""))
	if len(matched.Repositories) != 1 || matched.Repositories[0].Name != "mobius" {
		t.Fatalf("query results = %+v", matched)
	}
	limited := decodeBody[api.GitRepositoryList](t, f.expect(f.do("GET", repos+"?limit=1", f.token, ""), 200, ""))
	if len(limited.Repositories) != 1 {
		t.Fatalf("limit=1 returned %d", len(limited.Repositories))
	}

	f.expect(f.do("GET", repos+"?limit=0", f.token, ""), 400, `"limit":"invalid"`)
	f.expect(f.do("GET", repos+"?limit=51", f.token, ""), 400, `"limit":"invalid"`)
	f.expect(f.do("GET", repos+"?limit=x", f.token, ""), 400, `"limit":"invalid"`)
	f.expect(f.do("GET", repos+"?query="+strings.Repeat("q", 201), f.token, ""), 400, `"query":"max"`)
	f.expect(f.do("GET", repos+"?query=down", f.token, ""), 502, "git_provider_unavailable")
	f.expect(f.do("GET", "/api/v1/git/sources/gitlab/repositories", f.token, ""), 404, "not_found")
	f.expect(f.do("GET", "/api/v1/git/sources/GitHub/repositories", f.token, ""), 404, "not_found")

	// A picked repository's clone URL creates a project.
	created := decodeBody[api.Project](t, f.expect(f.do("POST", "/api/v1/projects", f.token, `{"repository_url":"`+site.CloneUrl+`","default_branch":"`+site.DefaultBranch+`"}`), 201, ""))
	if created.Name != "website" || created.RepositoryUrl != site.CloneUrl {
		t.Fatalf("created from picker = %+v", created)
	}
}

// pages follows next_cursor from the first page and returns every page's IDs.
func pages[T any](f *projectFixture, path string, ids func(T) ([]string, *string)) [][]string {
	f.t.Helper()
	var out [][]string
	url := path
	for range 10 {
		page, next := ids(decodeBody[T](f.t, f.expect(f.do("GET", url, f.token, ""), 200, "")))
		out = append(out, page)
		if next == nil {
			return out
		}
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		url = path + sep + "cursor=" + *next
	}
	f.t.Fatal("pagination did not end")
	return nil
}

func TestProjectPagination(t *testing.T) {
	f := newProjectFixture(t)
	ctx := t.Context()
	base := time.Now().Add(time.Hour)
	var want []string
	for i := range 5 {
		p, err := f.projects.Create(ctx, project.CreateRequest{Name: fmt.Sprintf("p%d", i)})
		if err != nil {
			t.Fatal(err)
		}
		// Sessions make p0 the most recently active and p4 the least.
		f.sessions.list = append(f.sessions.list, session.Session{
			ID: fmt.Sprintf("sess%08d", i), ProjectID: p.ID, UpdatedAt: base.Add(-time.Duration(i) * time.Minute),
		})
		want = append(want, p.ID)
	}

	got := pages(f, "/api/v1/projects?limit=2", func(l api.ProjectList) ([]string, *string) {
		ids := make([]string, len(l.Projects))
		for i, p := range l.Projects {
			ids[i] = p.Id
		}
		return ids, l.NextCursor
	})
	if len(got) != 3 || len(got[0]) != 2 || len(got[2]) != 1 || !slices.Equal(slices.Concat(got...), want) {
		t.Fatalf("pages = %v, want %v in pages of 2", got, want)
	}

	for _, q := range []string{"limit=0", "limit=101", "limit=x", "limit=1&limit=2"} {
		f.expect(f.do("GET", "/api/v1/projects?"+q, f.token, ""), 400, `"limit":"invalid"`)
	}
	for _, q := range []string{"cursor=nope!", "cursor=bm9wZQ", "cursor=" + strings.Repeat("A", 300)} {
		f.expect(f.do("GET", "/api/v1/projects?"+q, f.token, ""), 400, "invalid_cursor")
	}
}

func TestCreateProjectSession(t *testing.T) {
	f := newProjectFixture(t)
	p, err := f.projects.Create(t.Context(), project.CreateRequest{Name: "Example"})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	api.ProjectRoutes(router, f.projects, f.sessions, nil, func(_ context.Context, owner uuid.UUID, harness string) (string, error) {
		if owner != f.owner {
			t.Fatalf("unexpected profile owner %s", owner)
		}
		if harness != session.HarnessOpenCode {
			t.Fatalf("profile harness = %q, want the default", harness)
		}
		return "profileabcde", nil
	}, middleware.Bearer(f.users), nil, nil, zap.NewNop().Sugar())
	f.router = router
	f.expect(f.do("POST", "/api/v1/projects/missingabcde/sessions", f.token, ""), 404, "not_found")
	created := decodeBody[api.ProjectSession](t, f.expect(f.do("POST", "/api/v1/projects/"+p.ID+"/sessions", f.token, ""), 201, ""))
	if created.ProjectId != p.ID || created.Id != "sessionabcde" || len(f.sessions.list) != 1 || f.sessions.list[0].OwnerID != f.owner || f.sessions.list[0].ProfileID != "profileabcde" {
		t.Fatalf("unexpected session %+v", created)
	}
}

func TestProjectSessions(t *testing.T) {
	f := newProjectFixture(t)
	ctx := t.Context()
	p, err := f.projects.Create(ctx, project.CreateRequest{Name: "Busy"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.projects.Create(ctx, project.CreateRequest{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	route := "/api/v1/projects/" + p.ID + "/sessions"

	empty := decodeBody[api.ProjectSessionList](t, f.expect(f.do("GET", route, f.token, ""), 200, `"sessions":[]`))
	if empty.NextCursor != nil {
		t.Fatalf("empty list = %+v", empty)
	}

	at := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	started := at.Add(-time.Hour)
	f.sessions.running = map[string]bool{"sessaaaaaaaa": true}
	f.sessions.list = []session.Session{
		{ID: "sessaaaaaaaa", ProjectID: p.ID, Title: "Fix login", Status: session.Ready, Harness: "OpenCode 2.4.5",
			StartedAt: started, StarredAt: at, UpdatedAt: at.Add(2 * time.Minute), CreatedAt: started,
			PR: &session.PullRequest{Number: 42, URL: "https://github.com/octocat/website/pull/42", State: "open", Title: "Fix login"}},
		{ID: "sessbbbbbbbb", ProjectID: p.ID, Status: session.Failed, LastError: "clone failed", UpdatedAt: at.Add(time.Minute), CreatedAt: at},
		// Two sessions that changed at the same time keep a stable order.
		{ID: "sesscccccccc", ProjectID: p.ID, Status: session.Starting, UpdatedAt: at, CreatedAt: at},
		{ID: "sessdddddddd", ProjectID: p.ID, Status: session.Starting, UpdatedAt: at, CreatedAt: at},
		{ID: "sessothereee", ProjectID: other.ID, UpdatedAt: at.Add(time.Hour), CreatedAt: at},
	}

	f.sessions.list[0].OwnerID = f.owner
	f.sessions.list[4].OwnerID = f.owner
	feed := decodeBody[api.ProjectSessionList](t, f.expect(f.do("GET", "/api/v1/sessions", f.token, ""), 200, ""))
	if len(feed.Sessions) != 2 || feed.Sessions[0].ProjectId != other.ID || feed.Sessions[0].ProjectName == nil || *feed.Sessions[0].ProjectName != "Other" {
		t.Fatalf("feed = %+v", feed)
	}
	f.expect(f.do("POST", route, f.token, ""), 409, "profile_required")

	all := decodeBody[api.ProjectSessionList](t, f.expect(f.do("GET", route, f.token, ""), 200, ""))
	if len(all.Sessions) != 4 || all.NextCursor != nil {
		t.Fatalf("sessions = %+v", all)
	}
	first := all.Sessions[0]
	if first.Id != "sessaaaaaaaa" || !first.Busy || !first.Starred || first.Status != api.SessionStatusReady ||
		first.Harness != "OpenCode 2.4.5" || first.StartedAt == nil || !first.StartedAt.Equal(started) ||
		first.PullRequest == nil || first.PullRequest.Number != 42 || first.PullRequest.State != "open" {
		t.Fatalf("first session = %+v", first)
	}
	failed := all.Sessions[1]
	if failed.Busy || failed.Starred || failed.Status != api.SessionStatusFailed || failed.LastError != "clone failed" ||
		failed.StartedAt != nil || failed.PullRequest != nil {
		t.Fatalf("failed session = %+v", failed)
	}
	if body := f.do("GET", route, f.token, "").Body.String(); !strings.Contains(body, `"pull_request":null`) || !strings.Contains(body, `"started_at":null`) {
		t.Fatalf("missing nulls in %s", body)
	}

	got := pages(f, route+"?limit=3", func(l api.ProjectSessionList) ([]string, *string) {
		ids := make([]string, len(l.Sessions))
		for i, s := range l.Sessions {
			ids[i] = s.Id
		}
		return ids, l.NextCursor
	})
	want := []string{"sessaaaaaaaa", "sessbbbbbbbb", "sessdddddddd", "sesscccccccc"}
	if len(got) != 2 || !slices.Equal(slices.Concat(got...), want) {
		t.Fatalf("pages = %v, want %v", got, want)
	}

	f.expect(f.do("GET", "/api/v1/projects/zzzzzzzzzzzz/sessions", f.token, ""), 404, "not_found")
	f.expect(f.do("GET", route+"?limit=101", f.token, ""), 400, `"limit":"invalid"`)
	f.expect(f.do("GET", route+"?cursor=%%%", f.token, ""), 400, "")
}

func TestProjectStar(t *testing.T) {
	f := newProjectFixture(t)
	ctx := t.Context()
	older, err := f.projects.Create(ctx, project.CreateRequest{Name: "Older"})
	if err != nil {
		t.Fatal(err)
	}
	newer, err := f.projects.Create(ctx, project.CreateRequest{Name: "Newer"})
	if err != nil {
		t.Fatal(err)
	}
	ids := func() []string {
		list := decodeBody[api.ProjectList](t, f.expect(f.do("GET", "/api/v1/projects", f.token, ""), 200, ""))
		out := make([]string, len(list.Projects))
		for i, p := range list.Projects {
			out[i] = p.Id
		}
		return out
	}
	if got := ids(); !slices.Equal(got, []string{newer.ID, older.ID}) {
		t.Fatalf("before starring = %v", got)
	}

	// Starring pins the project first without counting as an edit.
	starred := decodeBody[api.Project](t, f.expect(f.do("PATCH", "/api/v1/projects/"+older.ID, f.token, `{"starred":true}`), 200, `"starred":true`))
	if !starred.UpdatedAt.Equal(older.UpdatedAt) {
		t.Fatalf("starring changed updated_at from %v to %v", older.UpdatedAt, starred.UpdatedAt)
	}
	if got := ids(); !slices.Equal(got, []string{older.ID, newer.ID}) {
		t.Fatalf("after starring = %v", got)
	}
	// A starred project stays first across pages.
	first := decodeBody[api.ProjectList](t, f.expect(f.do("GET", "/api/v1/projects?limit=1", f.token, ""), 200, ""))
	if len(first.Projects) != 1 || first.Projects[0].Id != older.ID || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	second := decodeBody[api.ProjectList](t, f.expect(f.do("GET", "/api/v1/projects?limit=1&cursor="+*first.NextCursor, f.token, ""), 200, ""))
	if len(second.Projects) != 1 || second.Projects[0].Id != newer.ID || second.NextCursor != nil {
		t.Fatalf("second page = %+v", second)
	}

	f.expect(f.do("PATCH", "/api/v1/projects/"+older.ID, f.token, `{"starred":false}`), 200, `"starred":false`)
	if got := ids(); !slices.Equal(got, []string{newer.ID, older.ID}) {
		t.Fatalf("after unstarring = %v", got)
	}
	f.expect(f.do("PATCH", "/api/v1/projects/"+older.ID, f.token, `{"starred":"yes"}`), 400, `"body":"invalid"`)
	f.expect(f.do("PATCH", "/api/v1/projects/zzzzzzzzzzzz", f.token, `{"starred":true}`), 404, "not_found")
}

func TestProjectSessionSearchSortFilter(t *testing.T) {
	f := newProjectFixture(t)
	p, err := f.projects.Create(t.Context(), project.CreateRequest{Name: "Busy"})
	if err != nil {
		t.Fatal(err)
	}
	route := "/api/v1/projects/" + p.ID + "/sessions"
	at := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	f.sessions.running = map[string]bool{"sessworking1": true}
	f.sessions.list = []session.Session{
		// Created first, changed last.
		{ID: "sessworking1", ProjectID: p.ID, Title: "Fix Login flow", Status: session.Ready, CreatedAt: at, UpdatedAt: at.Add(time.Hour)},
		{ID: "sessstarting", ProjectID: p.ID, Title: "Add tests", Status: session.Starting, CreatedAt: at.Add(time.Minute), UpdatedAt: at.Add(time.Minute)},
		{ID: "sessprdraft1", ProjectID: p.ID, Title: "Login copy", Status: session.Ready, CreatedAt: at.Add(2 * time.Minute), UpdatedAt: at.Add(2 * time.Minute),
			PR: &session.PullRequest{Number: 7, State: "draft"}},
		{ID: "sessprmerged", ProjectID: p.ID, Title: "Old work", Status: session.Ready, CreatedAt: at.Add(3 * time.Minute), UpdatedAt: at.Add(3 * time.Minute),
			PR: &session.PullRequest{Number: 3, State: "merged"}},
		{ID: "sessfailed11", ProjectID: p.ID, Title: "Broken", Status: session.Failed, CreatedAt: at.Add(4 * time.Minute), UpdatedAt: at.Add(4 * time.Minute)},
	}
	ids := func(path string) []string {
		list := decodeBody[api.ProjectSessionList](t, f.expect(f.do("GET", path, f.token, ""), 200, ""))
		out := make([]string, len(list.Sessions))
		for i, s := range list.Sessions {
			out[i] = s.Id
		}
		return out
	}
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"", []string{"sessworking1", "sessfailed11", "sessprmerged", "sessprdraft1", "sessstarting"}},
		{"?sort=newest", []string{"sessfailed11", "sessprmerged", "sessprdraft1", "sessstarting", "sessworking1"}},
		{"?sort=oldest", []string{"sessworking1", "sessstarting", "sessprdraft1", "sessprmerged", "sessfailed11"}},
		{"?query=LOGIN", []string{"sessworking1", "sessprdraft1"}},
		{"?query=%20login%20&sort=oldest", []string{"sessworking1", "sessprdraft1"}},
		{"?query=nothing", []string{}},
		{"?filter=active", []string{"sessworking1", "sessstarting"}},
		{"?filter=pull_request", []string{"sessprdraft1"}},
		{"?filter=stopped&limit=3", []string{"sessfailed11", "sessprmerged", "sessprdraft1"}},
		{"?filter=active&query=tests", []string{"sessstarting"}},
	} {
		if got := ids(route + c.query); !slices.Equal(got, c.want) {
			t.Errorf("%s = %v, want %v", c.query, got, c.want)
		}
	}

	// Oldest-first pages follow the same order.
	got := pages(f, route+"?sort=oldest&limit=2", func(l api.ProjectSessionList) ([]string, *string) {
		out := make([]string, len(l.Sessions))
		for i, s := range l.Sessions {
			out[i] = s.Id
		}
		return out, l.NextCursor
	})
	if want := []string{"sessworking1", "sessstarting", "sessprdraft1", "sessprmerged", "sessfailed11"}; !slices.Equal(slices.Concat(got...), want) {
		t.Fatalf("oldest pages = %v", got)
	}

	// A cursor only reads under the sort that made it.
	first := decodeBody[api.ProjectSessionList](t, f.expect(f.do("GET", route+"?limit=1", f.token, ""), 200, ""))
	f.expect(f.do("GET", route+"?sort=oldest&cursor="+*first.NextCursor, f.token, ""), 400, "invalid_cursor")

	f.expect(f.do("GET", route+"?sort=title", f.token, ""), 400, `"sort":"invalid"`)
	f.expect(f.do("GET", route+"?filter=idle", f.token, ""), 400, `"filter":"invalid"`)
	f.expect(f.do("GET", route+"?filter=active&filter=stopped", f.token, ""), 400, `"filter":"invalid"`)
	f.expect(f.do("GET", route+"?query="+strings.Repeat("q", 201), f.token, ""), 400, `"query":"max"`)
}

func TestSessionActionsAndRunningSummary(t *testing.T) {
	f := newProjectFixture(t)
	a, err := f.projects.Create(t.Context(), project.CreateRequest{Name: "First"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.projects.Create(t.Context(), project.CreateRequest{Name: "Other"})
	if err != nil {
		t.Fatal(err)
	}
	f.sessions.list = []session.Session{
		{ID: "sess00000001", ProjectID: a.ID, Status: session.Ready},
		{ID: "sess00000002", ProjectID: b.ID, Status: session.Starting, UpdatedAt: time.Now()},
		{ID: "sess00000003", ProjectID: b.ID, Status: session.Ready},
	}
	f.sessions.running = map[string]bool{"sess00000001": true}
	list := decodeBody[api.ProjectList](t, f.expect(f.do("GET", "/api/v1/projects?limit=1", f.token, ""), 200, ""))
	if len(list.RunningSessions) != 2 || list.RunningSessions[0].ProjectName != "Other" || !list.RunningSessions[1].Busy {
		t.Fatal(list)
	}
	path := "/api/v1/projects/" + a.ID + "/sessions/"
	own, other := path+"sess00000001", path+"sess00000002"
	f.expect(f.do("DELETE", other, f.token, ""), 404, "not_found")
	f.expect(f.do("PATCH", other, f.token, `{"starred":true}`), 404, "not_found")
	f.expect(f.do("PATCH", own, f.token, `{}`), 400, "starred")
	for _, v := range []bool{true, false} {
		f.expect(f.do("PATCH", own, f.token, fmt.Sprintf(`{"starred":%t}`, v)), 204, "")
		if f.sessions.list[0].Starred() != v {
			t.Fatal("wrong star state")
		}
	}
	f.expect(f.do("DELETE", own, f.token, ""), 204, "")
	f.expect(f.do("DELETE", own, f.token, ""), 404, "not_found")
	if !slices.Equal(f.sessions.deleted, []string{"sess00000001"}) {
		t.Fatal(f.sessions.deleted)
	}
}
