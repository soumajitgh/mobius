package web_test

import (
	"context"
	"database/sql"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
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

// projectServices pairs a real project registry with fake sandboxes and builds.
type projectServices struct {
	manager project.Manager
	mu      sync.Mutex
	boxes   map[string]*sandbox.Sandbox
	queued  []sandbox.ProvisionRequest
	states  map[string]sandbox.JobState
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
	return &projectServices{manager: manager, boxes: map[string]*sandbox.Sandbox{}, states: map[string]sandbox.JobState{}, sessions: sessions, chat: newFakeConversation()}
}

func (p *projectServices) admin() web.Projects {
	return web.Projects{Manager: p.manager, Sandboxes: fakeSandboxes{p}, Jobs: fakeQueue{p}, Sessions: p.sessions, Conversations: p.chat}
}

type fakeSandboxes struct{ *projectServices }

func (f fakeSandboxes) Get(_ context.Context, id string) (*sandbox.Sandbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if s, ok := f.boxes[id]; ok {
		copy := *s
		return &copy, nil
	}
	return nil, sandbox.ErrNotFound
}

func (f fakeSandboxes) List(context.Context) ([]sandbox.Sandbox, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []sandbox.Sandbox
	for _, s := range f.boxes {
		out = append(out, *s)
	}
	return out, nil
}

type fakeQueue struct{ *projectServices }

func (f fakeQueue) Enqueue(req sandbox.ProvisionRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.states[req.ProjectID].Queued {
		return sandbox.ErrBuildPending
	}
	f.queued = append(f.queued, req)
	f.states[req.ProjectID] = sandbox.JobState{Queued: true, Position: 1}
	return nil
}

func (f fakeQueue) Cancel(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.states[id]
	delete(f.states, id)
	return ok
}

func (f fakeQueue) State(id string) sandbox.JobState {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.states[id]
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
	f := newFixture(t, nil, withSandboxes)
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

func TestAdminCreateProjectQueuesBuild(t *testing.T) {
	f := newFixture(t, nil, withSandboxes)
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
	if len(f.builds.queued) != 1 || f.builds.queued[0].ProjectID != p.ID || f.builds.queued[0].Owner != f.first.owner {
		t.Fatalf("queued builds = %+v", f.builds.queued)
	}

	// A URL source names the project after the repository.
	w = f.request("POST", "/web/projects", f.first, url.Values{"source": {"url"}, "repository_url": {"https://gitlab.com/group/tool.git"}, "profile": {"builder"}}, true)
	if w.Code != 200 || w.Header().Get("HX-Redirect") != "/web/projects" {
		t.Fatalf("HTMX create returned %d %q", w.Code, w.Header().Get("HX-Redirect"))
	}

	// The sidebar lists both projects with the queued marker.
	page := f.request("GET", "/web/", f.first, nil, false)
	expect(t, page, 200, `>mobius</span>`)
	expect(t, page, 200, `>tool</span>`)
	expect(t, page, 200, `data-status="queued"`)
	list := f.request("GET", "/web/projects", f.first, nil, false)
	expect(t, list, 200, "https://github.com/octocat/mobius.git")
	if strings.Contains(list.Body.String(), `href="/web/projects/`+p.ID+`"`) {
		t.Fatal("the projects page links to the removed project page")
	}
	expect(t, f.request("GET", "/web/projects?notice=queue", f.first, nil, false), 200, "its sandbox build could not be queued")
}

func TestAdminProjectPageRemoved(t *testing.T) {
	f := newFixture(t, nil, withSandboxes)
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
	for _, gone := range []string{path + "/cancel"} {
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
	if strings.Contains(body, "Retry build") || strings.Contains(body, "admin-nav-retry") {
		t.Fatal("the sidebar offered a retry for a project whose build did not fail")
	}
	// Any project can rebuild its sandbox from the menu, unless a build waits or runs.
	expect(t, page, 200, `<form method="post" action="`+path+`/provision">`)
	expect(t, page, 200, "Rebuild sandbox")

	// A failed build swaps the status dot for a retry button and adds a retry
	// to the menu; both queue a build and come back to the page.
	f.builds.mu.Lock()
	f.builds.boxes[p.ID] = &sandbox.Sandbox{ProjectID: p.ID, Stage: "failed", Status: sandbox.Failed}
	f.builds.mu.Unlock()
	page = f.request("GET", "/web/settings", f.first, nil, false)
	expect(t, page, 200, `class="admin-nav-action admin-nav-retry" aria-label="Sandbox build failed. Retry build for demo"`)
	expect(t, page, 200, `role="menuitem">`)
	if strings.Count(page.Body.String(), `action="`+path+`/provision"`) != 2 || strings.Contains(page.Body.String(), "Rebuild sandbox") {
		t.Fatal("a failed build did not offer a retry button and a Retry build menu item")
	}
	expect(t, page, 200, `<input type="hidden" name="return" value="/web/settings">`)
	w := f.request("POST", path+"/provision", f.first, url.Values{"return": {"/web/settings"}}, false)
	if w.Code != 303 || w.Header().Get("Location") != "/web/settings" || len(f.builds.queued) != 1 || f.builds.queued[0].ProjectID != p.ID {
		t.Fatalf("retry returned %d %q with builds %+v", w.Code, w.Header().Get("Location"), f.builds.queued)
	}
	// A retry while a build waits is not an error.
	expect(t, f.request("POST", path+"/provision", f.first, nil, false), 303, "")
	if strings.Contains(f.request("GET", "/web/", f.first, nil, false).Body.String(), path+"/provision") {
		t.Fatal("the sidebar kept offering a rebuild once the build was queued")
	}
}

func TestAdminDeleteProject(t *testing.T) {
	f := newFixture(t, nil, withSandboxes)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "other"})
	if err != nil {
		t.Fatal(err)
	}
	f.builds.mu.Lock()
	f.builds.boxes[p.ID] = &sandbox.Sandbox{ProjectID: p.ID, Stage: "ready", ImageID: "sha256:" + strings.Repeat("a", 64)}
	f.builds.mu.Unlock()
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
