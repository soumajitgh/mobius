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
	events  map[string][]sandbox.ProgressEvent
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
	return &projectServices{manager: manager, boxes: map[string]*sandbox.Sandbox{}, events: map[string][]sandbox.ProgressEvent{}, states: map[string]sandbox.JobState{}, sessions: sessions, chat: newFakeConversation()}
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

func (f fakeSandboxes) Progress(id string) ([]sandbox.ProgressEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.events[id], nil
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

// event builds a progress event offset by its position in the log.
func progressEvent(i int, step, state, message string) sandbox.ProgressEvent {
	return sandbox.ProgressEvent{Time: time.Date(2026, 12, 8, 10, 0, i*10, 0, time.UTC), Step: step, State: state, Message: message, Offset: int64(100 * (i + 1))}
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
	expect(t, w, 200, "Save an LLM profile that uses an API key first.")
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
	expect(t, w, 200, `<option value="builder" selected>Builder · gpt-5</option>`)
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
		{url.Values{"source": {"github"}, "profile": {"builder"}}, "Choose a repository."},
		{url.Values{"source": {"github"}, "repository": {"octocat/mobius"}, "profile": {"other"}}, "Choose an LLM profile that uses an API key."},
		{url.Values{"source": {"url"}, "repository_url": {"http://example.com/a.git"}, "profile": {"builder"}}, "Enter an HTTPS Git URL"},
		{url.Values{"source": {"url"}, "repository_url": {"https://user:pw@example.com/a.git"}, "profile": {"builder"}}, "Remove credentials"},
		{url.Values{"source": {"github"}, "repository": {"octocat/mobius"}, "branch": {"bad..branch"}, "profile": {"builder"}}, "Enter a valid branch name."},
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
	if w.Code != 303 || len(projects) != 1 || w.Header().Get("Location") != "/web/projects/"+projects[0].ID {
		t.Fatalf("create returned %d %q with %d projects", w.Code, w.Header().Get("Location"), len(projects))
	}
	p := projects[0]
	if p.Name != "mobius" || p.RepositoryURL != "https://github.com/octocat/mobius.git" || p.DefaultBranch != "trunk" || p.SetupInstructions != "Needs Go" {
		t.Fatalf("project = %+v", p)
	}
	if len(f.builds.queued) != 1 || f.builds.queued[0].ProjectID != p.ID || f.builds.queued[0].ProfileID != "builder" || f.builds.queued[0].Owner != f.first.owner {
		t.Fatalf("queued builds = %+v", f.builds.queued)
	}

	// A URL source names the project after the repository.
	w = f.request("POST", "/web/projects", f.first, url.Values{"source": {"url"}, "repository_url": {"https://gitlab.com/group/tool.git"}, "profile": {"builder"}}, true)
	if w.Code != 200 || !strings.HasPrefix(w.Header().Get("HX-Redirect"), "/web/projects/") {
		t.Fatalf("HTMX create returned %d %q", w.Code, w.Header().Get("HX-Redirect"))
	}

	// The sidebar lists both projects with the queued marker.
	page := f.request("GET", "/web/", f.first, nil, false)
	expect(t, page, 200, `>mobius</span>`)
	expect(t, page, 200, `>tool</span>`)
	expect(t, page, 200, `data-status="queued"`)
	expect(t, f.request("GET", "/web/projects", f.first, nil, false), 200, "https://github.com/octocat/mobius.git")
}

func TestAdminProjectBuildProgress(t *testing.T) {
	f := newFixture(t, nil, withSandboxes)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo", RepositoryURL: "https://github.com/octocat/demo.git"})
	if err != nil {
		t.Fatal(err)
	}
	path := "/web/projects/" + p.ID
	expect(t, f.request("GET", "/web/projects/"+strings.Repeat("0", 36), f.first, nil, false), 404, "")
	expect(t, f.request("GET", "/web/projects/not-a-uuid", f.first, nil, false), 404, "")

	// A project without a build offers one.
	w := f.request("GET", path, f.first, nil, false)
	expect(t, w, 200, "This project has no sandbox yet")
	expect(t, w, 200, "Build sandbox")
	expect(t, w, 200, `aria-current="page"`)
	if w := f.request("POST", path+"/provision", f.first, url.Values{"profile": {"builder"}}, false); w.Code != 303 || len(f.builds.queued) != 1 {
		t.Fatalf("provision returned %d with %d builds", w.Code, len(f.builds.queued))
	}
	expect(t, f.request("POST", path+"/provision", f.first, url.Values{"profile": {"missing"}}, false), 422, "")
	w = f.request("GET", path, f.first, nil, false)
	expect(t, w, 200, "Waiting for the build slot")
	expect(t, w, 200, `hx-trigger="every 1s"`)
	expect(t, w, 200, "Cancel build")
	if w := f.request("POST", path+"/cancel", f.first, nil, false); w.Code != 303 || f.builds.states[p.ID].Queued {
		t.Fatal("cancel did not drop the queued build")
	}

	// A running build shows its steps and streams log lines after an offset.
	f.builds.mu.Lock()
	f.builds.states[p.ID] = sandbox.JobState{Running: true}
	f.builds.boxes[p.ID] = &sandbox.Sandbox{ID: "box", ProjectID: p.ID, Stage: "building", Status: sandbox.Provisioning, Health: sandbox.Unknown, ProfileID: "builder"}
	f.builds.events[p.ID] = []sandbox.ProgressEvent{
		progressEvent(0, sandbox.StepPrepare, sandbox.StateStarted, "Preparing the project workspace"),
		progressEvent(1, sandbox.StepPrepare, sandbox.StateDone, "Workspace ready"),
		progressEvent(2, sandbox.StepClone, sandbox.StateStarted, "Preparing https://github.com/octocat/demo.git"),
		progressEvent(3, sandbox.StepClone, sandbox.StateDone, "Checked out 0123456789ab"),
		progressEvent(4, sandbox.StepAgent, sandbox.StateStarted, "OpenCode is installing the project's toolchain"),
	}
	f.builds.mu.Unlock()
	w = f.request("GET", path, f.first, nil, false)
	expect(t, w, 200, "Building your sandbox")
	expect(t, w, 200, `class="stepper-item" data-state="done"`)
	expect(t, w, 200, `class="stepper-item" data-state="active"`)
	expect(t, w, 200, "Checked out 0123456789ab")
	expect(t, w, 200, `hx-get="/web/projects/`+p.ID+`/progress?after=500"`)
	expect(t, w, 200, `data-status="building"`)

	w = f.request("GET", path+"/progress?after=300", f.first, nil, true)
	expect(t, w, 200, `id="provision-log" hx-swap-oob="beforeend"`)
	body := w.Body.String()
	if strings.Contains(body, "Workspace ready</span>") || !strings.Contains(body, "OpenCode is installing") {
		t.Fatal("progress did not return only the new log lines")
	}
	// An offset past the log means a new build started, so the log is replaced.
	expect(t, f.request("GET", path+"/progress?after=9999", f.first, nil, true), 200, `hx-swap-oob="innerHTML"`)

	// A failed build explains itself, lists failed checks and offers a retry.
	f.builds.mu.Lock()
	f.builds.states[p.ID] = sandbox.JobState{}
	box := f.builds.boxes[p.ID]
	box.Stage, box.Status, box.LastError = "unhealthy", sandbox.Failed, "candidate exhausted its validation budget: repository/go test=1"
	f.builds.events[p.ID] = append(f.builds.events[p.ID],
		progressEvent(5, sandbox.StepValidate, sandbox.StateStarted, "Snapshotting the candidate image"),
		sandbox.ProgressEvent{Time: time.Date(2026, 12, 8, 10, 1, 0, 0, time.UTC), Step: sandbox.StepValidate, State: sandbox.StateInfo, Check: &sandbox.CheckResult{Name: "go test ./...", Exit: 1, Output: "FAIL demo"}, Offset: 700},
		sandbox.ProgressEvent{Time: time.Date(2026, 12, 8, 10, 1, 1, 0, time.UTC), Step: sandbox.StepValidate, State: sandbox.StateFailed, Message: box.LastError, Offset: 800},
	)
	f.builds.mu.Unlock()
	w = f.request("GET", path+"/progress?after=500", f.first, nil, true)
	expect(t, w, 200, "The environment kept failing the same checks.")
	expect(t, w, 200, "✗ go test ./... (exit 1)")
	expect(t, w, 200, "Retry build")
	if strings.Contains(w.Body.String(), `hx-trigger="every 1s"`) {
		t.Fatal("a finished build kept polling")
	}
	expect(t, f.request("GET", "/web/", f.first, nil, false), 200, `data-status="failed"`)
}
