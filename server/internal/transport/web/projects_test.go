package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/transport/web"
	"gorm.io/gorm"
)

// The Git stub lists a fixed set of repositories.
func (gitStub) Repositories(_ context.Context, _ string, query string, limit int) ([]gitprovider.RepositorySummary, error) {
	repos := []gitprovider.RepositorySummary{
		{Repository: gitprovider.Repository{Owner: "octocat", Name: "website"}, Description: "Company site", DefaultBranch: "main", PushedAt: time.Now().Add(-3 * time.Hour)},
		{Repository: gitprovider.Repository{Owner: "octocat", Name: "mobius"}, Description: "<script>alert(1)</script>", DefaultBranch: "trunk", Private: true},
	}
	return gitprovider.RankRepositories(repos, query, limit), nil
}

func (gitStub) CloneURL(repo gitprovider.Repository) string {
	return "https://github.com/" + repo.String() + ".git"
}

// projectServices pairs a real project registry with a session manager whose
// runtime is scripted.
type projectServices struct {
	manager project.Manager
	// sessions is a real session manager whose runtime is scripted.
	sessions *session.Manager
	chat     *fakeConversation
}

func newProjectServices(t *testing.T, db *gorm.DB, dir string) *projectServices {
	return newProjectServicesWithRuntime(t, db, dir, scriptedRunner{})
}

func newProjectServicesWithRuntime(t *testing.T, db *gorm.DB, dir string, runtime session.Runtime) *projectServices {
	t.Helper()
	manager, err := project.New(t.Context(), db, dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := session.New(t.Context(), db, session.Options{Runtime: runtime, Profiles: fixedProfile{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sessions.Close)
	return &projectServices{manager: manager, sessions: sessions, chat: newFakeConversation()}
}

func (p *projectServices) admin() web.Projects {
	return web.Projects{Manager: p.manager, Sessions: p.sessions, Conversations: p.chat}
}

// newSession starts a session in the project, as the mobile app does, and
// waits until it is ready. It returns the session's page.
func newSession(t *testing.T, f fixture, projectID string) string {
	t.Helper()
	s, err := f.builds.sessions.Create(t.Context(), session.CreateRequest{ProjectID: projectID, OwnerID: f.first.owner, ProfileID: "builder"})
	if err != nil {
		t.Fatal(err)
	}
	location := "/web/projects/" + projectID + "/sessions/" + s.ID
	f.waitFor(t, location+"/status", "Session ready")
	return location
}

func TestAdminCannotCreate(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	// Projects and sessions are created in the mobile app, not on the web.
	for _, c := range []struct{ method, path string }{
		{"GET", "/web/projects/new"},
		{"GET", "/web/projects/new/repositories"},
		{"POST", "/web/projects"},
		{"POST", "/web/projects/" + p.ID + "/sessions"},
	} {
		if w := f.request(c.method, c.path, f.first, url.Values{"name": {"x"}}, false); w.Code != 404 && w.Code != 405 {
			t.Errorf("%s %s returned %d", c.method, c.path, w.Code)
		}
	}
	if projects, _ := f.builds.manager.List(t.Context()); len(projects) != 1 {
		t.Fatalf("the web created a project: %d projects", len(projects))
	}
	for _, path := range []string{"/web/", "/web/projects"} {
		body := f.request("GET", path, f.first, nil, false).Body.String()
		for _, gone := range []string{"New session", "New project", `href="/web/projects/new"`, `action="/web/projects/` + p.ID + `/sessions"`} {
			if strings.Contains(body, gone) {
				t.Errorf("%s still offers %q", path, gone)
			}
		}
	}
}

func saveProfile(t *testing.T, f fixture) {
	t.Helper()
	if _, err := f.sdk.SaveAPIKey(t.Context(), f.first.owner, llm.APIKeyInput{ID: "openai-main", Name: "OpenAI", Provider: "openai", Key: "example-valid-key"}); err != nil {
		t.Fatal(err)
	}
	if err := f.sdk.SaveProfile(t.Context(), f.first.owner, llm.Profile{ID: "builder", Name: "Builder", ConnectionID: "openai-main", Model: "gpt-5"}); err != nil {
		t.Fatal(err)
	}
}

func TestAdminProjectPageRemoved(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo", RepositoryURL: "https://github.com/octocat/demo.git"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/web/projects/" + p.ID
	for _, gone := range []string{path, path + "/progress"} {
		if w := f.request("GET", gone, f.first, nil, false); w.Code != 404 && w.Code != 405 {
			t.Fatalf("GET %s returned %d", gone, w.Code)
		}
	}
	for _, gone := range []string{path + "/cancel", path + "/provision"} {
		if w := f.request("POST", gone, f.first, nil, false); w.Code != 404 && w.Code != 405 {
			t.Fatalf("POST %s returned %d", gone, w.Code)
		}
	}

	// The projects page offers to delete the project; nothing links to the
	// removed project page.
	page := f.request("GET", "/web/projects", f.first, nil, false)
	body := page.Body.String()
	if strings.Contains(body, `href="`+path+`"`) || strings.Contains(f.request("GET", "/web/", f.first, nil, false).Body.String(), `href="`+path+`"`) {
		t.Fatal("the dashboard links to the removed project page")
	}
	expect(t, page, 200, `<form method="post" action="`+path+`/delete" data-confirm=`)
	expect(t, page, 200, `<input type="hidden" name="return" value="/web/projects">`)
	for _, gone := range []string{"Retry build", "Rebuild sandbox", "admin-nav-status", path + "/provision"} {
		if strings.Contains(body, gone) {
			t.Fatalf("the sidebar still offers %q", gone)
		}
	}
}

func TestAdminDeleteProject(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/web/projects/" + p.ID
	location := newSession(t, f, p.ID)

	expect(t, f.request("POST", "/web/projects/000000000000/delete", f.first, nil, false), 404, "")

	// Deleting from one of the project's own pages lands on the dashboard.
	w := f.request("POST", path+"/delete", f.first, url.Values{"return": {location}}, false)
	if w.Code != 303 || w.Header().Get("Location") != "/web/" {
		t.Fatalf("delete returned %d %q", w.Code, w.Header().Get("Location"))
	}
	if _, err := f.builds.manager.Get(t.Context(), p.ID); err == nil {
		t.Fatal("the project was not deleted")
	}
	if sessions, _ := f.builds.sessions.List(t.Context(), p.ID); len(sessions) != 0 {
		t.Fatalf("the project's sessions were kept: %+v", sessions)
	}
	expect(t, f.request("GET", location, f.first, nil, false), 404, "")
	if strings.Contains(f.request("GET", "/web/", f.first, nil, false).Body.String(), ">demo</span>") {
		t.Fatal("the sidebar still lists the deleted project")
	}

	// Elsewhere it returns to the page it was sent from, but only within the admin.
	otherPath := "/web/projects/" + other.ID + "/delete"
	for _, c := range []struct{ from, want string }{{"//example.com/web/", "/web/"}, {"https://example.com/web/", "/web/"}} {
		w := f.request("POST", otherPath, f.first, url.Values{"return": {c.from}}, false)
		if w.Code != 303 || w.Header().Get("Location") != c.want {
			t.Fatalf("delete returning to %q went to %d %q", c.from, w.Code, w.Header().Get("Location"))
		}
		if other, err = f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "other"}); err != nil {
			t.Fatal(err)
		}
		otherPath = "/web/projects/" + other.ID + "/delete"
	}
	if w := f.request("POST", otherPath, f.first, url.Values{"return": {"/web/settings?tab=git"}}, false); w.Header().Get("Location") != "/web/settings?tab=git" {
		t.Fatalf("delete returned to %q", w.Header().Get("Location"))
	}
}

type gitlabStub struct{}

func (gitlabStub) Kind() gitprovider.Kind { return "gitlab" }
func (gitlabStub) Name() string           { return "GitLab" }
func (gitlabStub) Host() string           { return "gitlab.com" }
func (gitlabStub) ParseRepository(u *url.URL) (gitprovider.Repository, error) {
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
	}
	return gitprovider.Repository{Owner: strings.Join(parts[:len(parts)-1], "/"), Name: parts[len(parts)-1]}, nil
}
func (gitlabStub) Verify(_ context.Context, tok string) (gitprovider.Account, error) {
	if tok != "glpat_example1234567890" {
		return gitprovider.Account{}, gitprovider.ErrRejected
	}
	return gitprovider.Account{Login: "gluser", Scopes: []string{"api"}}, nil
}
func (gitlabStub) Repository(context.Context, string, gitprovider.Repository) (gitprovider.RepositoryInfo, error) {
	return gitprovider.RepositoryInfo{DefaultBranch: "main"}, nil
}
func (gitlabStub) AuthHeader(tok string) string { return "Authorization: Bearer " + tok }
func (gitlabStub) Repositories(_ context.Context, _ string, query string, limit int) ([]gitprovider.RepositorySummary, error) {
	repos := []gitprovider.RepositorySummary{
		{Repository: gitprovider.Repository{Owner: "acme/team", Name: "backend"}, Description: "GitLab service", DefaultBranch: "main"},
	}
	return gitprovider.RankRepositories(repos, query, limit), nil
}
func (gitlabStub) CloneURL(repo gitprovider.Repository) string {
	return "https://gitlab.com/" + repo.String() + ".git"
}

func TestAdminMultiGitProviderDefault(t *testing.T) {
	f := newFixtureWithGit(t, nil, withProjects, nil, gitStub{}, gitlabStub{})
	if _, err := f.git.Connect(t.Context(), f.first.owner, gitprovider.GitHub, gitToken); err != nil {
		t.Fatal(err)
	}
	if _, err := f.git.Connect(t.Context(), f.first.owner, "gitlab", "glpat_example1234567890"); err != nil {
		t.Fatal(err)
	}

	// Settings page shows Default badge on GitHub and Set as default action on GitLab.
	settingsPage := f.request("GET", "/web/settings/git", f.first, nil, false)
	expect(t, settingsPage, 200, "Default")
	expect(t, settingsPage, 200, `action="/web/settings/git/gitlab/default"`)

	// Set GitLab as the default Git provider.
	setDef := f.request("POST", "/web/settings/git/gitlab/default", f.first, nil, false)
	if setDef.Code != 303 || setDef.Header().Get("Location") != "/web/settings/git?default=gitlab" {
		t.Fatalf("set default provider = %d %q", setDef.Code, setDef.Header().Get("Location"))
	}
	expect(t, f.request("GET", "/web/settings/git?default=gitlab", f.first, nil, false), 200, "Set as default Git provider.")
}

func TestAdminProjectsSessionTable(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	create := func(name string) *project.Project {
		p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: name})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	start := func(p *project.Project, title string) string {
		location := newSession(t, f, p.ID)
		if w := f.request("POST", location+"/rename", f.first, url.Values{"title": {title}}, false); w.Code != 303 {
			t.Fatalf("rename returned %d", w.Code)
		}
		return location
	}
	demo, other := create("demo"), create("other")
	alpha := start(demo, "Alpha fix")
	beta := start(other, "Beta tests")
	gamma := start(demo, "Gamma docs")

	// Ignore the sidebar, which also links to these sessions.
	results := func(path string) string {
		t.Helper()
		page := f.request("GET", path, f.first, nil, false)
		expect(t, page, 200, `id="project-results"`)
		_, body, _ := strings.Cut(page.Body.String(), `id="project-results"`)
		return body
	}
	body := results("/web/projects")
	for _, want := range []string{"3 sessions in 2 projects", "data-check-all", "data-check-session", `data-bulk="start"`, `data-bulk="delete"`, gamma + "/start", gamma + "/star", gamma + "/rename", gamma + "/delete", `popovertarget="list-menu-`} {
		if !strings.Contains(body, want) {
			t.Errorf("session table missing %q", want)
		}
	}
	for _, path := range []string{gamma, beta, alpha} {
		var found bool
		_, body, found = strings.Cut(body, `href="`+path+`"`)
		if !found {
			t.Fatalf("missing or out of order: %s", path)
		}
	}
	body = results("/web/projects?q=GAMMA")
	if !strings.Contains(body, gamma) || strings.Contains(body, alpha) || strings.Contains(body, beta) || !strings.Contains(body, "1 of 3 sessions in 1 project") {
		t.Fatal("title search failed")
	}
	body = results("/web/projects?q=other")
	if !strings.Contains(body, beta) || strings.Contains(body, alpha) {
		t.Fatal("project search failed")
	}
	path := "/web/projects?project=" + demo.ID + "&sort=title"
	body = results(path)
	if strings.Contains(body, beta) || strings.Index(body, alpha) < 0 || strings.Index(body, alpha) >= strings.Index(body, gamma) {
		t.Fatal("filter or title sort failed")
	}
	page := f.request("GET", path, f.first, nil, false)
	expect(t, page, 200, `<option value="title" selected>Title (A–Z)</option>`)
	expect(t, page, 200, `<option value="`+demo.ID+`" selected>demo</option>`)
	body = results("/web/projects?sort=created-asc&project=unknown")
	if !strings.Contains(body, beta) || strings.Index(body, alpha) < 0 || strings.Index(body, alpha) >= strings.Index(body, gamma) {
		t.Fatal("unknown project filter or oldest first failed")
	}
	if !strings.Contains(results("/web/projects?q=nothing"), "Nothing matches") {
		t.Fatal("missing empty state")
	}
	// A continuation includes only rows and preserves the global order.
	next := f.request("GET", "/web/projects?page=1&sort=title", f.first, nil, true)
	expect(t, next, 200, `href="`+beta+`"`)
	if b := next.Body.String(); strings.Count(b, `class="session-list-row"`) != 2 || strings.Contains(b, alpha) || strings.Contains(b, `id="project-results"`) {
		t.Fatal("unexpected continuation")
	}
	empty := create("empty")
	body = results("/web/projects?view=projects")
	for _, p := range []*project.Project{demo, other, empty} {
		if !strings.Contains(body, "/web/projects/"+p.ID+"/delete") {
			t.Fatalf("directory missing %s", p.Name)
		}
	}
	if strings.Contains(body, `class="session-list-row"`) {
		t.Fatal("directory includes session rows")
	}

	// HTMX asks for the results alone as the filters change.
	fragment := f.request("GET", "/web/projects?q=beta", f.first, nil, true)
	expect(t, fragment, 200, `<div id="project-results" class="project-results">`)
	if strings.Contains(fragment.Body.String(), "<html") {
		t.Fatal("the HTMX response rendered the whole page")
	}
}

func TestSessionListActions(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "app"})
	if err != nil {
		t.Fatal(err)
	}
	path := newSession(t, f, p.ID)
	post := func(action string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "http://127.0.0.1"+path+action, nil)
		req.Header.Set("Origin", "http://127.0.0.1")
		req.Header.Set("Mobius-Nav", "1")
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.AddCookie(&http.Cookie{Name: "mobius_access", Value: f.first.token})
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		return rec
	}
	id := path[strings.LastIndex(path, "/")+1:]
	if f.builds.sessions.Live(id) {
		expect(t, post("/start"), 409, "")
	} else {
		expect(t, post("/start"), 204, "")
		f.waitFor(t, path+"/status", "Session ready")
	}
	expect(t, post("/delete"), 204, "")
	expect(t, post("/start"), 404, "")
}
