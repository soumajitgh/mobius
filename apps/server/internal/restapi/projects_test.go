package restapi_test

import (
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	systemhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/system/httpapi"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

func TestProjectsRequireBearer(t *testing.T) {
	f := newProjectFixture(t)
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/projects"},
		{"POST", "/api/v1/projects"},
		{"GET", "/api/v1/projects/abcdefghijkl"},
		{"PATCH", "/api/v1/projects/abcdefghijkl"},
		{"DELETE", "/api/v1/projects/abcdefghijkl"},
		{"GET", "/api/v1/sessions"},
		{"POST", "/api/v1/sessions"},
		{"GET", "/api/v1/sessions/abcdefghijkl"},
		{"PATCH", "/api/v1/sessions/abcdefghijkl"},
		{"DELETE", "/api/v1/sessions/abcdefghijkl"},
		{"GET", "/api/v1/account"},
		{"GET", "/api/v1/account/preferences"},
		{"GET", "/api/v1/providers/connections"},
		{"GET", "/api/v1/providers/github/connections/test/repositories"},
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

	empty := decodeBody[projecthttp.ProjectList](t, f.expect(f.do("GET", route, f.token, ""), 200, `"items":[]`))
	if len(empty.Projects) != 0 {
		t.Fatalf("new server lists projects: %+v", empty)
	}

	// The name defaults to the repository's.
	rec := f.do("POST", route, f.token, `{"repository_url":" https://github.com/octocat/website.git ","default_branch":"main","setup_instructions":"npm ci"}`)
	created := decodeBody[projecthttp.Project](t, f.expect(rec, 201, `"name":"website"`))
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
	scratch := decodeBody[projecthttp.Project](t, f.expect(f.do("POST", route, f.token, `{"name":"Scratch"}`), 201, `"repository_url":""`))

	got := decodeBody[projecthttp.Project](t, f.expect(f.do("GET", route+"/"+created.Id, f.token, ""), 200, `"id":"`+created.Id+`"`))
	if got.Name != "website" {
		t.Fatalf("get returned %+v", got)
	}
	list := decodeBody[projecthttp.ProjectList](t, f.expect(f.do("GET", route, f.token, ""), 200, ""))
	if len(list.Projects) != 2 || list.NextCursor != nil {
		t.Fatalf("list = %+v", list)
	}

	// PATCH changes only the fields sent; an empty string clears one.
	updated := decodeBody[projecthttp.Project](t, f.expect(f.do("PATCH", route+"/"+created.Id, f.token, `{"name":"Website","default_branch":""}`), 200, `"name":"Website"`))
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

func TestProjectSandboxImage(t *testing.T) {
	f := newProjectFixture(t)
	const route = "/api/v1/projects"

	list := decodeBody[systemhttp.SandboxImageList](t, f.expect(f.do("GET", "/api/v1/sandboxes/images", f.token, ""), 200, ""))
	if len(list.Images) != 2 || list.Images[1] != (systemhttp.SandboxImage{Name: "ruby", Reference: "mobius-ruby:3.3", Available: true}) || list.Images[0].Available {
		t.Fatalf("sandbox images = %+v", list)
	}
	f.expect(f.do("GET", "/api/v1/sandboxes/images", "", ""), 401, "")

	base := decodeBody[projecthttp.Project](t, f.expect(f.do("POST", route, f.token, `{"name":"Base"}`), 201, `"sandbox_image":""`))
	ruby := decodeBody[projecthttp.Project](t, f.expect(f.do("POST", route, f.token, `{"name":"Ruby","sandbox_image":" ruby "}`), 201, `"sandbox_image":"ruby"`))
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
	list := decodeBody[projecthttp.ProjectList](t, f.expect(f.do("GET", route, f.token, ""), 200, ""))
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
		{ID: "sess11111111", ProjectID: busy.ID, OwnerID: f.owner, UpdatedAt: late},
		{ID: "sess22222222", ProjectID: busy.ID, OwnerID: f.owner, UpdatedAt: early},
	}

	list := decodeBody[projecthttp.ProjectList](t, f.expect(f.do("GET", "/api/v1/projects", f.token, ""), 200, ""))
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
	one := decodeBody[projecthttp.Project](t, f.expect(f.do("GET", "/api/v1/projects/"+busy.ID, f.token, ""), 200, ""))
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
			ID: fmt.Sprintf("sess%08d", i), ProjectID: p.ID, OwnerID: f.owner, UpdatedAt: base.Add(-time.Duration(i) * time.Minute),
		})
		want = append(want, p.ID)
	}

	got := pages(f, "/api/v1/projects?limit=2", func(l projecthttp.ProjectList) ([]string, *string) {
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

func TestProjectSessionsQuery(t *testing.T) {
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
	route := "/api/v1/sessions?project_id=" + p.ID

	empty := decodeBody[sessionhttp.SessionList](t, f.expect(f.do("GET", route, f.token, ""), 200, `"items":[]`))
	if empty.NextCursor != nil {
		t.Fatalf("empty list = %+v", empty)
	}

	at := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	started := at.Add(-time.Hour)
	f.sessions.running = map[string]bool{"sessaaaaaaaa": true}
	f.sessions.list = []session.Session{
		{ID: "sessaaaaaaaa", ProjectID: p.ID, OwnerID: f.owner, Title: "Fix login", Status: session.Ready, Harness: "OpenCode 2.4.5",
			StartedAt: started, StarredAt: at, UpdatedAt: at.Add(2 * time.Minute), CreatedAt: started,
			PR: &session.PullRequest{Number: 42, URL: "https://github.com/octocat/website/pull/42", State: "open", Title: "Fix login"}},
		{ID: "sessbbbbbbbb", ProjectID: p.ID, OwnerID: f.owner, Status: session.Failed, LastError: "clone failed", UpdatedAt: at.Add(time.Minute), CreatedAt: at},
		// Two sessions that changed at the same time keep a stable order.
		{ID: "sesscccccccc", ProjectID: p.ID, OwnerID: f.owner, Status: session.Starting, UpdatedAt: at, CreatedAt: at},
		{ID: "sessdddddddd", ProjectID: p.ID, OwnerID: f.owner, Status: session.Starting, UpdatedAt: at, CreatedAt: at},
		{ID: "sessothereee", ProjectID: other.ID, OwnerID: f.owner, UpdatedAt: at.Add(time.Hour), CreatedAt: at},
	}

	feed := decodeBody[sessionhttp.SessionList](t, f.expect(f.do("GET", "/api/v1/sessions", f.token, ""), 200, ""))
	if len(feed.Sessions) != 5 || feed.Sessions[0].ProjectId != other.ID || feed.Sessions[0].ProjectName == nil || *feed.Sessions[0].ProjectName != "Other" {
		t.Fatalf("feed = %+v", feed)
	}

	all := decodeBody[sessionhttp.SessionList](t, f.expect(f.do("GET", route, f.token, ""), 200, ""))
	if len(all.Sessions) != 4 || all.NextCursor != nil {
		t.Fatalf("sessions = %+v", all)
	}
	first := all.Sessions[0]
	if first.Id != "sessaaaaaaaa" || !first.Starred || first.Lifecycle != sessionhttp.SessionLifecycleWorking ||
		first.Harness != httpkit.Opencode || first.HarnessVersion != "OpenCode 2.4.5" ||
		first.StartedAt == nil || !first.StartedAt.Equal(started) ||
		first.PullRequest == nil || first.PullRequest.Number != 42 || first.PullRequest.State != "open" {
		t.Fatalf("first session = %+v", first)
	}
	failed := all.Sessions[1]
	if failed.Starred || failed.Lifecycle != sessionhttp.SessionLifecycleFailed || failed.LastError != "clone failed" ||
		failed.StartedAt != nil || failed.PullRequest != nil {
		t.Fatalf("failed session = %+v", failed)
	}
	if body := f.do("GET", route, f.token, "").Body.String(); !strings.Contains(body, `"pull_request":null`) || !strings.Contains(body, `"started_at":null`) {
		t.Fatalf("missing nulls in %s", body)
	}

	got := pages(f, route+"&limit=3", func(l sessionhttp.SessionList) ([]string, *string) {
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

	f.expect(f.do("GET", "/api/v1/sessions?project_id=zzzzzzzzzzzz", f.token, ""), 404, "not_found")
	f.expect(f.do("GET", route+"&limit=101", f.token, ""), 400, `"limit":"invalid"`)
	f.expect(f.do("GET", route+"&cursor=%%%", f.token, ""), 400, "")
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
		list := decodeBody[projecthttp.ProjectList](t, f.expect(f.do("GET", "/api/v1/projects", f.token, ""), 200, ""))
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
	starred := decodeBody[projecthttp.Project](t, f.expect(f.do("PATCH", "/api/v1/projects/"+older.ID, f.token, `{"starred":true}`), 200, `"starred":true`))
	if !starred.UpdatedAt.Equal(older.UpdatedAt) {
		t.Fatalf("starring changed updated_at from %v to %v", older.UpdatedAt, starred.UpdatedAt)
	}
	if got := ids(); !slices.Equal(got, []string{older.ID, newer.ID}) {
		t.Fatalf("after starring = %v", got)
	}
	// A starred project stays first across pages.
	first := decodeBody[projecthttp.ProjectList](t, f.expect(f.do("GET", "/api/v1/projects?limit=1", f.token, ""), 200, ""))
	if len(first.Projects) != 1 || first.Projects[0].Id != older.ID || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}
	second := decodeBody[projecthttp.ProjectList](t, f.expect(f.do("GET", "/api/v1/projects?limit=1&cursor="+*first.NextCursor, f.token, ""), 200, ""))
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
	route := "/api/v1/sessions?project_id=" + p.ID
	at := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	f.sessions.running = map[string]bool{"sessworking1": true}
	f.sessions.list = []session.Session{
		// Created first, changed last.
		{ID: "sessworking1", ProjectID: p.ID, OwnerID: f.owner, Title: "Fix Login flow", Status: session.Ready, CreatedAt: at, UpdatedAt: at.Add(time.Hour)},
		{ID: "sessstarting", ProjectID: p.ID, OwnerID: f.owner, Title: "Add tests", Status: session.Starting, CreatedAt: at.Add(time.Minute), UpdatedAt: at.Add(time.Minute)},
		{ID: "sessprdraft1", ProjectID: p.ID, OwnerID: f.owner, Title: "Login copy", Status: session.Ready, CreatedAt: at.Add(2 * time.Minute), UpdatedAt: at.Add(2 * time.Minute),
			PR: &session.PullRequest{Number: 7, State: "draft"}},
		{ID: "sessprmerged", ProjectID: p.ID, OwnerID: f.owner, Title: "Old work", Status: session.Ready, CreatedAt: at.Add(3 * time.Minute), UpdatedAt: at.Add(3 * time.Minute),
			PR: &session.PullRequest{Number: 3, State: "merged"}},
		{ID: "sessfailed11", ProjectID: p.ID, OwnerID: f.owner, Title: "Broken", Status: session.Failed, CreatedAt: at.Add(4 * time.Minute), UpdatedAt: at.Add(4 * time.Minute)},
	}
	ids := func(path string) []string {
		list := decodeBody[sessionhttp.SessionList](t, f.expect(f.do("GET", path, f.token, ""), 200, ""))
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
		{"&sort=newest", []string{"sessfailed11", "sessprmerged", "sessprdraft1", "sessstarting", "sessworking1"}},
		{"&sort=oldest", []string{"sessworking1", "sessstarting", "sessprdraft1", "sessprmerged", "sessfailed11"}},
		{"&query=LOGIN", []string{"sessworking1", "sessprdraft1"}},
		{"&query=%20login%20&sort=oldest", []string{"sessworking1", "sessprdraft1"}},
		{"&query=nothing", []string{}},
		{"&filter=active", []string{"sessworking1", "sessstarting"}},
		{"&filter=pull_request", []string{"sessprdraft1"}},
		{"&filter=stopped&limit=3", []string{"sessfailed11", "sessprmerged", "sessprdraft1"}},
		{"&filter=active&query=tests", []string{"sessstarting"}},
	} {
		if got := ids(route + c.query); !slices.Equal(got, c.want) {
			t.Errorf("%s = %v, want %v", c.query, got, c.want)
		}
	}

	got := pages(f, route+"&sort=oldest&limit=2", func(l sessionhttp.SessionList) ([]string, *string) {
		out := make([]string, len(l.Sessions))
		for i, s := range l.Sessions {
			out[i] = s.Id
		}
		return out, l.NextCursor
	})
	if want := []string{"sessworking1", "sessstarting", "sessprdraft1", "sessprmerged", "sessfailed11"}; !slices.Equal(slices.Concat(got...), want) {
		t.Fatalf("oldest pages = %v", got)
	}

	first := decodeBody[sessionhttp.SessionList](t, f.expect(f.do("GET", route+"&limit=1", f.token, ""), 200, ""))
	f.expect(f.do("GET", route+"&sort=oldest&cursor="+*first.NextCursor, f.token, ""), 400, "invalid_cursor")

	f.expect(f.do("GET", route+"&sort=bogus", f.token, ""), 400, `"sort":"invalid"`)
	f.expect(f.do("GET", route+"&filter=bogus", f.token, ""), 400, `"filter":"invalid"`)
	f.expect(f.do("GET", route+"&filter=active&filter=stopped", f.token, ""), 400, `"filter":"invalid"`)
	f.expect(f.do("GET", route+"&query="+strings.Repeat("q", 201), f.token, ""), 400, `"query":"max"`)
}

func TestLegacyNestedSessionRoutesRemoved(t *testing.T) {
	f := newProjectFixture(t)
	a, err := f.projects.Create(t.Context(), project.CreateRequest{Name: "First"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path string }{
		{"GET", "/api/v1/projects/" + a.ID + "/sessions"},
		{"POST", "/api/v1/projects/" + a.ID + "/sessions"},
		{"PATCH", "/api/v1/projects/" + a.ID + "/sessions/sess00000001"},
		{"DELETE", "/api/v1/projects/" + a.ID + "/sessions/sess00000001"},
	} {
		f.expect(f.do(c.method, c.path, f.token, ""), 404, "not_found")
	}
}
