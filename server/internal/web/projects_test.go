package web_test

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/web"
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

func newProjectServices(t *testing.T, db *sql.DB, dir string) *projectServices {
	t.Helper()
	manager, err := project.New(t.Context(), db, dir)
	if err != nil {
		t.Fatal(err)
	}
	sessions, err := session.New(t.Context(), db, session.Options{Runtime: scriptedRunner{}, Profiles: fixedProfile{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(sessions.Close)
	return &projectServices{manager: manager, sessions: sessions, chat: newFakeConversation()}
}

func (p *projectServices) admin() web.Projects {
	return web.Projects{Manager: p.manager, Sessions: p.sessions, Conversations: p.chat}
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

func TestAdminNewProjectPicker(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	const page = "/web/projects/new"

	// Without a connected provider only the URL source is offered, without tabs.
	w := f.request("GET", page, f.first, nil, false)
	expect(t, w, 200, `name="repository_url"`)
	expect(t, w, 200, "connect a Git provider</a>")
	expect(t, w, 200, `aria-label="New project" title="New project" aria-current="page"`)
	expect(t, w, 200, "Create your first project")
	for _, hidden := range []string{"source-tabs", "GitLab", "Bitbucket", "Soon"} {
		if strings.Contains(w.Body.String(), hidden) {
			t.Fatalf("picker offered %q without a connected provider", hidden)
		}
	}
	expect(t, f.request("GET", page+"?source=github", f.first, nil, false), 200, `name="source" value="url"`)
	expect(t, f.request("GET", page+"/repositories?source=github", f.first, nil, true), 404, "")

	if _, err := f.git.Connect(t.Context(), f.first.owner, gitprovider.GitHub, gitToken); err != nil {
		t.Fatal(err)
	}
	saveProfile(t, f)
	w = f.request("GET", page, f.first, nil, false)
	expect(t, w, 200, `role="combobox"`)
	expect(t, w, 200, `name="switch" value="github"`)
	expect(t, w, 200, `name="switch" value="url"`)
	if strings.Count(w.Body.String(), `aria-pressed="true"`) != 1 || strings.Count(w.Body.String(), `aria-pressed="false"`) != 1 {
		t.Fatal("picker did not mark exactly the GitHub tab as selected")
	}
	expect(t, w, 200, "Recently updated")
	if strings.Contains(w.Body.String(), "GitLab") || strings.Contains(w.Body.String(), "repo-monogram") {
		t.Fatal("picker offered an unconnected provider or letter tiles")
	}
	expect(t, w, 200, `name="pick" value="octocat/website"`)
	expect(t, w, 200, `title="Updated 3h ago">3h ago</span>`)
	if strings.Contains(w.Body.String(), "<script>alert") {
		t.Fatal("repository description was not escaped")
	}

	// Live search returns only the options list.
	w = f.request("GET", page+"/repositories?source=github&query=mob", f.first, nil, true)
	expect(t, w, 200, `id="repository-options"`)
	expect(t, w, 200, "1 match")
	if strings.Contains(w.Body.String(), "website") || strings.Contains(w.Body.String(), "<html") {
		t.Fatal("search returned unrelated content")
	}
	expect(t, f.request("GET", page+"/repositories?source=github&query=zzz", f.first, nil, true), 200, "No repositories match")

	// Picking re-renders the form fragment with the repository selected and named.
	w = f.request("GET", page+"?source=github&pick=octocat/mobius&description=Keep+me", f.first, nil, true)
	expect(t, w, 200, `name="repository" value="octocat/mobius"`)
	expect(t, w, 200, `name="name" value="mobius"`)
	expect(t, w, 200, `placeholder="main (default)"`)
	expect(t, w, 200, "Keep me")
	if strings.Contains(w.Body.String(), "<html") {
		t.Fatal("HTMX refresh returned the whole page")
	}
	// Changing the repository clears the choice; switching source clears it too.
	expect(t, f.request("GET", page+"?source=github&repository=octocat/mobius&pick=", f.first, nil, true), 200, `role="combobox"`)
	expect(t, f.request("GET", page+"?source=github&repository=octocat/mobius&switch=url", f.first, nil, true), 200, `name="repository_url"`)
	expect(t, f.request("GET", page+"?source=github&pick=octocat/hidden", f.first, nil, true), 200, "The saved GitHub token cannot read this repository.")
	// Providers that are not connected fall back to the first connected one.
	expect(t, f.request("GET", page+"?source=gitlab", f.first, nil, false), 200, `name="source" value="github"`)
}

func TestAdminCreateProject(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	if _, err := f.git.Connect(t.Context(), f.first.owner, gitprovider.GitHub, gitToken); err != nil {
		t.Fatal(err)
	}
	saveProfile(t, f)

	invalid := []struct {
		values url.Values
		text   string
	}{
		{url.Values{"source": {"github"}}, "Choose a repository."},
		{url.Values{"source": {"url"}, "repository_url": {"http://example.com/a.git"}}, "Enter an HTTPS Git URL"},
		{url.Values{"source": {"url"}, "repository_url": {"https://user:pw@example.com/a.git"}}, "Remove credentials"},
		{url.Values{"source": {"github"}, "repository": {"octocat/mobius"}, "branch": {"bad..branch"}}, "Enter a valid branch name."},
	}
	for _, c := range invalid {
		expect(t, f.request("POST", "/web/projects", f.first, c.values, false), 422, c.text)
	}
	projects, _ := f.builds.manager.List(t.Context())
	if len(projects) != 0 {
		t.Fatalf("invalid forms created %d projects", len(projects))
	}

	w := f.request("POST", "/web/projects", f.first, url.Values{
		"source": {"github"}, "repository": {"octocat/mobius"}, "name": {""}, "branch": {"trunk"},
		"profile": {"builder"}, "setup": {"Needs Go"},
	}, false)
	projects, _ = f.builds.manager.List(t.Context())
	if w.Code != 303 || len(projects) != 1 || w.Header().Get("Location") != "/web/projects" {
		t.Fatalf("create returned %d %q with %d projects", w.Code, w.Header().Get("Location"), len(projects))
	}
	p := projects[0]
	if p.Name != "mobius" || p.RepositoryURL != "https://github.com/octocat/mobius.git" || p.DefaultBranch != "trunk" || p.SetupInstructions != "Needs Go" {
		t.Fatalf("project = %+v", p)
	}

	// A URL source names the project after the repository.
	w = f.request("POST", "/web/projects", f.first, url.Values{"source": {"url"}, "repository_url": {"https://gitlab.com/group/tool.git"}, "profile": {"builder"}}, true)
	if w.Code != 200 || w.Header().Get("HX-Redirect") != "/web/projects" {
		t.Fatalf("HTMX create returned %d %q", w.Code, w.Header().Get("HX-Redirect"))
	}

	// The sidebar lists both projects, ready for sessions.
	page := f.request("GET", "/web/", f.first, nil, false)
	expect(t, page, 200, `>mobius</span>`)
	expect(t, page, 200, `>tool</span>`)
	expect(t, page, 200, `<form method="post" action="/web/projects/`+p.ID+`/sessions">`)
	list := f.request("GET", "/web/projects", f.first, nil, false)
	expect(t, list, 200, "https://github.com/octocat/mobius.git")
	if strings.Contains(list.Body.String(), `href="/web/projects/`+p.ID+`"`) {
		t.Fatal("the projects page links to the removed project page")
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

	// The sidebar shows the project as a heading with an actions menu, not a link.
	page := f.request("GET", "/web/", f.first, nil, false)
	body := page.Body.String()
	if strings.Contains(body, `href="`+path+`"`) {
		t.Fatal("the sidebar links to the removed project page")
	}
	expect(t, page, 200, `popovertarget="project-menu-`+p.ID+`"`)
	expect(t, page, 200, `<form method="post" action="`+path+`/delete" data-confirm=`)
	expect(t, page, 200, `<input type="hidden" name="return" value="/web/">`)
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
	w := f.request("POST", path+"/sessions", f.first, nil, false)
	location := w.Header().Get("Location")
	if w.Code != 303 || !strings.HasPrefix(location, path+"/sessions/") {
		t.Fatalf("create session returned %d %q", w.Code, location)
	}
	f.waitFor(t, location+"/status", "Session ready")

	expect(t, f.request("POST", "/web/projects/000000000000/delete", f.first, nil, false), 404, "")

	// Deleting from one of the project's own pages lands on the dashboard.
	w = f.request("POST", path+"/delete", f.first, url.Values{"return": {location}}, false)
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

func TestAdminNewSessionNeedsProfile(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	w := f.request("POST", "/web/projects/"+p.ID+"/sessions", f.first, nil, false)
	if w.Code != 303 || w.Header().Get("Location") != "/web/projects?notice=profile" {
		t.Fatalf("create session without a profile returned %d %q", w.Code, w.Header().Get("Location"))
	}
	page := f.request("GET", "/web/projects?notice=profile", f.first, nil, false)
	expect(t, page, 200, "Add an LLM profile to start a session")
	expect(t, page, 200, `href="/web/settings/llm-profiles/new"`)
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

func TestAdminMultiGitProviderDefaultAndProjectSelector(t *testing.T) {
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

	// New project page defaults to GitLab (the default provider) and lists GitLab projects.
	const page = "/web/projects/new"
	w := f.request("GET", page, f.first, nil, false)
	expect(t, w, 200, `name="source" value="gitlab"`)
	expect(t, w, 200, `name="switch" value="gitlab"`)
	expect(t, w, 200, `name="switch" value="github"`)
	expect(t, w, 200, `name="switch" value="url"`)
	expect(t, w, 200, `name="pick" value="acme/team/backend"`)
	expect(t, w, 200, "Default")
	expect(t, w, 200, "Manage providers")
	expect(t, w, 200, `(@gluser on gitlab.com)`)

	// Switching to GitHub dynamically updates the repository selector to GitHub repositories.
	switched := f.request("GET", page+"?source=gitlab&switch=github", f.first, nil, true)
	expect(t, switched, 200, `name="source" value="github"`)
	expect(t, switched, 200, `name="pick" value="octocat/website"`)
	if strings.Contains(switched.Body.String(), "acme/team/backend") {
		t.Fatal("switching to GitHub kept GitLab repositories")
	}

	// Switching to Public URL swaps to the HTTPS URL field.
	urlMode := f.request("GET", page+"?source=github&switch=url", f.first, nil, true)
	expect(t, urlMode, 200, `name="source" value="url"`)
	expect(t, urlMode, 200, `name="repository_url"`)
}
