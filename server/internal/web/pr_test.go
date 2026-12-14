package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/project"
)

func TestSessionPRUIAndWorkflow(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "demo"})
	if err != nil {
		t.Fatal(err)
	}
	newSession := "/web/projects/" + p.ID + "/sessions"
	w := f.request(http.MethodPost, newSession, f.first, nil, false)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("create session returned %d", w.Code)
	}
	location := w.Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")

	// Chat tab renders the flush right-side collapsible Git & PR panel with
	// icon-only rail and HTMX auto-load for the PR draft.
	page := f.request(http.MethodGet, location, f.first, nil, false)
	expect(t, page, http.StatusOK, `class="chat-workspace"`)
	expect(t, page, http.StatusOK, `id="session-git-panel"`)
	expect(t, page, http.StatusOK, `class="git-panel-rail"`)
	expect(t, page, http.StatusOK, `data-git-panel-toggle`)
	expect(t, page, http.StatusOK, `hx-get="`+location+`/pr"`)

	// Changes tab toolbar also surfaces Create PR.
	diff := f.request(http.MethodGet, location+"/changes/diff", f.first, nil, true)
	expect(t, diff, http.StatusOK, "Create PR")
	expect(t, diff, http.StatusOK, `hx-get="`+location+`/pr"`)

	// Opening the PR dialog via HTMX loads the draft form with branch & diff summary.
	dialog := f.request(http.MethodGet, location+"/pr", f.first, nil, true)
	expect(t, dialog, http.StatusOK, `name="title"`)
	expect(t, dialog, http.StatusOK, `name="body"`)
	expect(t, dialog, http.StatusOK, `name="draft"`)
	expect(t, dialog, http.StatusOK, "Push branch")
	expect(t, dialog, http.StatusOK, "Create pull request")
	expect(t, dialog, http.StatusOK, "Connect a Git provider token in")

	// Submitting an empty PR title returns 422 with inline validation error.
	bad := f.request(http.MethodPost, location+"/pr", f.first, url.Values{"title": {"   "}}, true)
	expect(t, bad, http.StatusUnprocessableEntity, "Enter a title for the pull request.")

	// Regenerating the draft via HTMX succeeds.
	regen := f.request(http.MethodPost, location+"/pr/draft", f.first, nil, true)
	expect(t, regen, http.StatusOK, `name="title"`)
	expect(t, regen, http.StatusOK, `name="body"`)

	// Submitting Push branch dispatches a turn and redirects to the session page.
	pushed := f.request(http.MethodPost, location+"/push", f.first, url.Values{"commit_message": {"chore: save work"}}, false)
	if pushed.Code != http.StatusSeeOther || !strings.HasPrefix(pushed.Header().Get("Location"), location) {
		t.Fatalf("POST /push returned %d %q", pushed.Code, pushed.Header().Get("Location"))
	}

	// Refreshing PR status via HTMX succeeds and sets HX-Refresh.
	refreshed := f.request(http.MethodPost, location+"/pr/refresh", f.first, nil, true)
	if refreshed.Code != http.StatusOK || refreshed.Header().Get("HX-Refresh") != "true" {
		t.Fatalf("POST /pr/refresh returned %d hx-refresh=%q", refreshed.Code, refreshed.Header().Get("HX-Refresh"))
	}
}

func TestSessionPRNoticeMatchesProjectProvider(t *testing.T) {
	f := newFixtureWithGit(t, nil, withProjects, nil, gitStub{}, gitlabStub{})
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{
		Name:          "gl-app",
		RepositoryURL: "https://gitlab.com/acme/team/backend.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	w := f.request(http.MethodPost, "/web/projects/"+p.ID+"/sessions", f.first, nil, false)
	if w.Code != http.StatusSeeOther {
		t.Fatalf("create session returned %d", w.Code)
	}
	location := w.Header().Get("Location")
	f.waitFor(t, location+"/status", "Session ready")

	dialog := f.request(http.MethodGet, location+"/pr", f.first, nil, true)
	expect(t, dialog, http.StatusOK, "Connect a GitLab token in")
	expect(t, dialog, http.StatusOK, "merge requests")
}
