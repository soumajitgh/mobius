package integration_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	projectmod "github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const (
	projectsPath = "/api/v1/projects"
	gitHubRepo   = "https://github.com/ada/engine"
)

// projectBody is a create or update request. It is a map, because the typed
// inputs cannot leave out git_connection_id.
type projectBody map[string]any

func projectPath(id string) string { return projectsPath + "/" + id }

func createProject(t *testing.T, client *harness.Client, body projectBody) projecthttp.Project {
	t.Helper()
	return harness.Decode[projecthttp.Project](t, client.Post(t, projectsPath, body), http.StatusCreated)
}

func getProject(t *testing.T, client *harness.Client, id string) projecthttp.Project {
	t.Helper()
	return harness.Decode[projecthttp.Project](t, client.Get(t, projectPath(id)), http.StatusOK)
}

func patchProject(t *testing.T, client *harness.Client, id string, body projectBody) projecthttp.Project {
	t.Helper()
	return harness.Decode[projecthttp.Project](t, client.Patch(t, projectPath(id), body), http.StatusOK)
}

func listProjects(t *testing.T, client *harness.Client, query string) projecthttp.ProjectList {
	t.Helper()
	return harness.Decode[projecthttp.ProjectList](t, client.Get(t, projectsPath+"?"+query), http.StatusOK)
}

func projectNames(list projecthttp.ProjectList) []string {
	names := make([]string, len(list.Projects))
	for i, p := range list.Projects {
		names[i] = p.Name
	}
	return names
}

// expectProject checks the settings of got and that a new read returns the same.
func expectProject(t *testing.T, client *harness.Client, got, want projecthttp.Project) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("project = %+v\nwant %+v", got, want)
	}
	if read := getProject(t, client, got.Id); !reflect.DeepEqual(read, want) {
		t.Fatalf("project read back = %+v\nwant %+v", read, want)
	}
}

// expectGitConnection checks a project's connection. An empty want means
// anonymous access.
func expectGitConnection(t *testing.T, p projecthttp.Project, want string) {
	t.Helper()
	got := ""
	if p.GitConnectionID != nil {
		got = *p.GitConnectionID
	}
	if got != want {
		t.Fatalf("Git connection of %s = %q, want %q", p.RepositoryUrl, got, want)
	}
}

// storedText reads one text value from SQLite, such as a project's starred_at.
func storedText(t *testing.T, app *harness.App, query string, args ...any) string {
	t.Helper()
	var value string
	if err := app.DB.WithContext(t.Context()).Raw(query, args...).Scan(&value).Error; err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return value
}

func storedCount(t *testing.T, app *harness.App, query string, args ...any) int {
	t.Helper()
	var count int
	if err := app.DB.WithContext(t.Context()).Raw("SELECT count(*) FROM "+query, args...).Scan(&count).Error; err != nil {
		t.Fatalf("count %s: %v", query, err)
	}
	return count
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func expireGitConnection(t *testing.T, app *harness.App, id string) {
	t.Helper()
	// Git connections expire by wall clock, which FakeClock does not drive.
	if err := app.DB.WithContext(t.Context()).Exec("UPDATE git_connections SET expires_at = ? WHERE id = ?",
		database.FormatTimestamp(time.Now().Add(-time.Hour)), id).Error; err != nil {
		t.Fatalf("expire Git connection: %v", err)
	}
}

func TestProjectCreateStoresEveryField(t *testing.T) {
	t.Parallel()

	// An image that is not built yet can be chosen already.
	app := harness.New(t, harness.WithSandboxImages(sandbox.ImageStatus{Name: "postgres", Reference: "mobius-postgres:1"}))
	_, _, authed := app.BootstrapAndLogin(t)

	resp := authed.Post(t, projectsPath, projectBody{
		"name": "  Website ", "description": " Marketing site\n", "repository_url": " https://git.example.com/team/site.git ",
		"default_branch": " release/v1 ", "setup_instructions": " npm ci ", "sandbox_image": " postgres ",
	})
	created := harness.Decode[projecthttp.Project](t, resp, http.StatusCreated)
	resp.ExpectHeader(t, "Location", projectPath(created.Id))
	if created.CreatedAt.IsZero() || !created.CreatedAt.Equal(created.UpdatedAt) {
		t.Errorf("created_at = %v, updated_at = %v", created.CreatedAt, created.UpdatedAt)
	}
	expectProject(t, authed, created, projecthttp.Project{
		Id: created.Id, CreatedAt: created.CreatedAt, UpdatedAt: created.UpdatedAt,
		Name: "Website", Description: "Marketing site", RepositoryUrl: "https://git.example.com/team/site.git",
		DefaultBranch: "release/v1", SetupInstructions: "npm ci", SandboxImage: "postgres",
	})

	// Sessions put their clones in the project's directory, which only the server may read.
	info, err := os.Stat(app.Workspace.ProjectRoot(created.Id))
	if err != nil {
		t.Fatal(err)
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("project directory mode = %v", info.Mode())
	}

	// A name is enough for a project that starts from an empty repository.
	empty := app.CreateProject(t, authed, "Scratch")
	expectProject(t, authed, empty, projecthttp.Project{
		Id: empty.Id, CreatedAt: empty.CreatedAt, UpdatedAt: empty.UpdatedAt, Name: "Scratch",
	})
}

func TestProjectCreateDerivesNameFromRepository(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	for _, tc := range []struct {
		repository string
		name       any
		want       string
	}{
		{"https://github.com/octocat/website.git", nil, "website"},
		{"https://github.com/octocat/Hello-World", nil, "Hello-World"},
		{"https://git.example.com:8443/group/subgroup/tool/", nil, "tool"},
		{"https://github.com/octocat/website.git", "  ", "website"},
		{"https://github.com/octocat/website.git", "My site", "My site"},
	} {
		body := projectBody{"repository_url": tc.repository}
		if tc.name != nil {
			body["name"] = tc.name
		}
		got := createProject(t, authed, body)
		if got.Name != tc.want || got.RepositoryUrl != tc.repository {
			t.Errorf("name %v for %s = %q with URL %q, want %q", tc.name, tc.repository, got.Name, got.RepositoryUrl, tc.want)
		}
	}
}

func TestProjectAcceptsLongestValues(t *testing.T) {
	t.Parallel()

	image := strings.Repeat("i", 63)
	app := harness.New(t, harness.WithSandboxImages(sandbox.ImageStatus{Name: image}))
	_, _, authed := app.BootstrapAndLogin(t)
	repository := "https://git.example.com/"

	// Limits count characters, not bytes.
	body := projectBody{
		"name": strings.Repeat("é", 200), "description": strings.Repeat("d", 2000),
		"repository_url": repository + strings.Repeat("r", 2048-len(repository)),
		"default_branch": strings.Repeat("b", 255), "setup_instructions": strings.Repeat("s", 8000), "sandbox_image": image,
	}
	got := createProject(t, authed, body)
	want := projecthttp.Project{
		Id: got.Id, CreatedAt: got.CreatedAt, UpdatedAt: got.UpdatedAt,
		Name: body["name"].(string), Description: body["description"].(string), RepositoryUrl: body["repository_url"].(string),
		DefaultBranch: body["default_branch"].(string), SetupInstructions: body["setup_instructions"].(string), SandboxImage: image,
	}
	expectProject(t, authed, got, want)
}

type invalidProject struct {
	name   string
	body   projectBody
	fields map[string]string
}

// invalidProjectFields are refused by create and update alike.
var invalidProjectFields = []invalidProject{
	{"control character in name", projectBody{"name": "web\x07site"}, map[string]string{"name": "invalid"}},
	{"long name", projectBody{"name": strings.Repeat("n", 201)}, map[string]string{"name": "max"}},
	{"long description", projectBody{"description": strings.Repeat("d", 2001)}, map[string]string{"description": "max"}},
	{"long repository URL", projectBody{"repository_url": "https://github.com/ada/" + strings.Repeat("r", 2048)}, map[string]string{"repository_url": "max"}},
	{"long branch", projectBody{"default_branch": strings.Repeat("b", 256)}, map[string]string{"default_branch": "max"}},
	{"impossible branch", projectBody{"default_branch": "release..v1"}, map[string]string{"default_branch": "invalid"}},
	{"branch that looks like an option", projectBody{"default_branch": "--upload-pack=evil"}, map[string]string{"default_branch": "invalid"}},
	{"long setup instructions", projectBody{"setup_instructions": strings.Repeat("s", 8001)}, map[string]string{"setup_instructions": "max"}},
	{"long sandbox image", projectBody{"sandbox_image": strings.Repeat("i", 64)}, map[string]string{"sandbox_image": "max"}},
	{"sandbox image the server does not offer", projectBody{"sandbox_image": "ruby"}, map[string]string{"sandbox_image": "invalid"}},
	{"wrong type", projectBody{"description": 7}, map[string]string{"body": "invalid"}},
	{
		"every invalid field is reported",
		projectBody{"description": strings.Repeat("d", 2001), "repository_url": "http://github.com/ada/engine", "sandbox_image": "ruby"},
		map[string]string{"description": "max", "repository_url": "invalid", "sandbox_image": "invalid"},
	},
}

func TestProjectCreateRejectsInvalidFields(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithSandboxImages(sandbox.ImageStatus{Name: "postgres"}))
	_, _, authed := app.BootstrapAndLogin(t)

	for _, tc := range invalidProjectFields {
		t.Run(tc.name, func(t *testing.T) {
			body := projectBody{"name": "Website"}
			maps.Copy(body, tc.body)
			authed.Post(t, projectsPath, body).ExpectInvalid(t, tc.fields)
		})
	}
	for name, body := range map[string]projectBody{
		"nothing to name the project": {},
		"blank name":                  {"name": " \t "},
		"repository without a name":   {"repository_url": "https://git.example.com/.git"},
	} {
		t.Run(name, func(t *testing.T) {
			authed.Post(t, projectsPath, body).ExpectInvalid(t, map[string]string{"name": "required"})
		})
	}

	if n := storedCount(t, app, "projects"); n != 0 {
		t.Errorf("rejected requests stored %d projects", n)
	}
	if dirs := app.ProjectDirectories(t); len(dirs) != 0 {
		t.Errorf("rejected requests left directories %v", dirs)
	}
}

func TestProjectRejectsUncloneableRepositories(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	for name, repository := range map[string]string{
		"plain HTTP":         "http://github.com/ada/engine",
		"SSH":                "ssh://git@github.com/ada/engine",
		"SSH shorthand":      "git@github.com:ada/engine.git",
		"local path":         "/srv/git/engine",
		"no repository path": "https://github.com/",
		"no host":            "https://:443/ada/engine",
		"user name":          "https://ada@github.com/ada/engine",
		"credentials":        "https://ada:secret@github.com/ada/engine",
		"query":              "https://github.com/ada/engine?tab=readme",
		"empty query":        "https://github.com/ada/engine?",
		"fragment":           "https://github.com/ada/engine#readme",
		"space":              "https://github.com/ada/my engine",
		"malformed":          "https://github.com/%zz",
	} {
		t.Run(name, func(t *testing.T) {
			authed.Post(t, projectsPath, projectBody{"name": "Website", "repository_url": repository}).
				ExpectInvalid(t, map[string]string{"repository_url": "invalid"})
		})
	}
	if n := storedCount(t, app, "projects"); n != 0 {
		t.Errorf("rejected requests stored %d projects", n)
	}
}

func TestProjectUpdateChangesOnlySentFields(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithSandboxImages(sandbox.ImageStatus{Name: "postgres"}, sandbox.ImageStatus{Name: "ruby"}))
	_, _, authed := app.BootstrapAndLogin(t)
	other := app.CreateProject(t, authed, "Other")
	want := createProject(t, authed, projectBody{
		"name": "Website", "description": "Marketing site", "repository_url": "https://git.example.com/team/site",
		"default_branch": "main", "setup_instructions": "npm ci", "sandbox_image": "postgres",
	})
	id := want.Id

	// update sends body and expects want, with a later updated_at.
	update := func(body projectBody) {
		t.Helper()
		got := patchProject(t, authed, id, body)
		if !got.UpdatedAt.After(want.UpdatedAt) {
			t.Fatalf("updated_at after %v = %v, was %v", body, got.UpdatedAt, want.UpdatedAt)
		}
		want.UpdatedAt = got.UpdatedAt
		expectProject(t, authed, got, want)
	}
	want.Name = "Site"
	update(projectBody{"name": " Site "})
	want.RepositoryUrl, want.DefaultBranch = "https://git.example.com/team/new-site", "release/v2"
	update(projectBody{"repository_url": want.RepositoryUrl, "default_branch": want.DefaultBranch})
	want.SandboxImage = "ruby"
	update(projectBody{"sandbox_image": "ruby"})

	// An empty string clears an optional field.
	want.Description, want.DefaultBranch, want.SetupInstructions, want.SandboxImage, want.RepositoryUrl = "", "", "", "", ""
	update(projectBody{"description": "", "default_branch": "", "setup_instructions": " ", "sandbox_image": "", "repository_url": ""})

	// A request that changes nothing is not an edit, and null means "not sent".
	for _, body := range []projectBody{{}, {"name": "Site"}, {"name": nil, "description": nil, "starred": nil}} {
		expectProject(t, authed, patchProject(t, authed, id, body), want)
	}
	expectProject(t, authed, getProject(t, authed, other.Id), other)
}

func TestProjectUpdateRejectsInvalidFields(t *testing.T) {
	t.Parallel()

	app := harness.New(t, harness.WithSandboxImages(sandbox.ImageStatus{Name: "postgres"}))
	_, _, authed := app.BootstrapAndLogin(t)
	before := createProject(t, authed, projectBody{"name": "Website", "description": "Marketing site", "sandbox_image": "postgres"})

	cases := slices.Concat(invalidProjectFields, []invalidProject{
		{"empty name", projectBody{"name": ""}, map[string]string{"name": "required"}},
		{"blank name", projectBody{"name": "  "}, map[string]string{"name": "required"}},
	})
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// The valid star must not be saved without the rest.
			body := projectBody{"starred": true}
			maps.Copy(body, tc.body)
			authed.Patch(t, projectPath(before.Id), body).ExpectInvalid(t, tc.fields)
			if got := getProject(t, authed, before.Id); !reflect.DeepEqual(got, before) {
				t.Errorf("rejected update changed the project to %+v", got)
			}
		})
	}
}

func TestProjectStarIsNotAnEdit(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	want := app.CreateProject(t, authed, "Website")
	starredAt := func() string {
		t.Helper()
		return storedText(t, app, "SELECT starred_at FROM projects WHERE id = ?", want.Id)
	}
	star := func(starred bool) {
		t.Helper()
		want.Starred = starred
		expectProject(t, authed, patchProject(t, authed, want.Id, projectBody{"starred": starred}), want)
	}

	star(true)
	first := starredAt()
	if first == "" {
		t.Fatal("no star time was stored")
	}
	star(true)
	if got := starredAt(); got != first {
		t.Errorf("starring again moved the star from %s to %s", first, got)
	}

	// An edit keeps the star, and both can change together.
	renamed := patchProject(t, authed, want.Id, projectBody{"name": "Site"})
	if !renamed.Starred || renamed.Name != "Site" {
		t.Errorf("renamed project = %+v", renamed)
	}
	want = patchProject(t, authed, want.Id, projectBody{"name": "Shop", "starred": false})
	if want.Starred || want.Name != "Shop" || !want.UpdatedAt.After(renamed.UpdatedAt) {
		t.Errorf("renamed and unstarred project = %+v", want)
	}
	star(false)

	// Both are saved or neither is.
	app.RejectWrites(t, "UPDATE OF name ON projects")
	authed.Patch(t, projectPath(want.Id), projectBody{"name": "Store", "starred": true}).
		ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	expectProject(t, authed, getProject(t, authed, want.Id), want)
}

func TestProjectListOrdersByActivity(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	first := app.CreateProject(t, authed, "first")
	second := app.CreateProject(t, authed, "second")
	third := app.CreateProject(t, authed, "third")
	expect := func(names ...string) projecthttp.ProjectList {
		t.Helper()
		list := listProjects(t, authed, "")
		if got := projectNames(list); !slices.Equal(got, names) {
			t.Fatalf("projects = %v, want %v", got, names)
		}
		return list
	}
	expect("third", "second", "first")

	app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: first.Id})
	latest := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: first.Id})
	list := expect("first", "third", "second")

	// Activity is not an edit of the project.
	first.SessionCount, first.LastActivityAt = 2, &latest.UpdatedAt
	expectProject(t, authed, list.Projects[0], first)
	if !reflect.DeepEqual(list.Projects[1:], []projecthttp.Project{third, second}) {
		t.Errorf("projects without sessions = %+v", list.Projects[1:])
	}

	patchProject(t, authed, second.Id, projectBody{"description": "edited"})
	expect("second", "first", "third")
	patchProject(t, authed, third.Id, projectBody{"starred": true})
	expect("third", "second", "first")
	// An edit counts even when the project has older sessions.
	patchProject(t, authed, first.Id, projectBody{"description": "edited"})
	expect("third", "first", "second")
}

func TestProjectActivityIgnoresOtherAccounts(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	profile := app.SeedLLMProfile(t, owner.Id)
	want := app.CreateProject(t, authed, "Website")
	foreign, err := app.Sessions.Create(t.Context(), session.CreateRequest{
		ProjectID: want.Id, OwnerID: app.SeedOtherUser(t), ProfileID: profile.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitSessionSettled(t, foreign.ID)

	expectProject(t, authed, getProject(t, authed, want.Id), want)
	if list := listProjects(t, authed, ""); !reflect.DeepEqual(list.Projects, []projecthttp.Project{want}) {
		t.Errorf("projects = %+v, want %+v", list.Projects, want)
	}
}

func TestProjectListSortsAndFilters(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	for _, name := range []string{"web shop", "Backend", "Website", "api"} {
		p := app.CreateProject(t, authed, name)
		if name == "Website" || name == "Backend" {
			patchProject(t, authed, p.Id, projectBody{"starred": true})
		}
	}

	for _, tc := range []struct {
		query string
		want  []string
	}{
		{"sort=recent", []string{"Website", "Backend", "api", "web shop"}},
		{"sort=newest", []string{"api", "Website", "Backend", "web shop"}},
		{"sort=oldest", []string{"web shop", "Backend", "Website", "api"}},
		// Names sort without regard to case, and stars do not matter.
		{"sort=name", []string{"api", "Backend", "web shop", "Website"}},
		{"starred=true", []string{"Website", "Backend"}},
		{"starred=false&sort=oldest", []string{"web shop", "api"}},
		{"query=+WEB+&sort=oldest", []string{"web shop", "Website"}},
		{"query=web&starred=true", []string{"Website"}},
		{"query=&sort=name&limit=1", []string{"api"}},
		{"query=%25", []string{}},
	} {
		if got := projectNames(listProjects(t, authed, tc.query)); !slices.Equal(got, tc.want) {
			t.Errorf("projects for %q = %v, want %v", tc.query, got, tc.want)
		}
	}

	// Clients iterate over the list, so it must be [] and not null.
	if body := authed.Get(t, projectsPath+"?query=nothing").Body; string(bytes.TrimSpace(body)) != `{"data":{"next_cursor":null,"items":[]}}` {
		t.Errorf("empty list = %s", body)
	}
}

func TestProjectListPages(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	for i, name := range []string{"delta", "Same", "same", "alpha", "SAME"} {
		p := app.CreateProject(t, authed, name)
		// Three stars, so that one page ends among them and the next one after them.
		if i < 3 {
			patchProject(t, authed, p.Id, projectBody{"starred": true})
		}
	}
	// Projects that share a time or a name must neither repeat nor go missing.
	now := database.FormatTimestamp(time.Now())
	if err := app.DB.WithContext(t.Context()).Exec("UPDATE projects SET created_at = ?, updated_at = ?", now, now).Error; err != nil {
		t.Fatal(err)
	}

	cursors := map[string]string{}
	for _, sort := range []string{"recent", "newest", "oldest", "name"} {
		all := listProjects(t, authed, "sort="+sort)
		if len(all.Projects) != 5 || all.NextCursor != nil {
			t.Fatalf("one page by %s = %+v", sort, all)
		}
		var paged []projecthttp.Project
		query := "limit=2&sort=" + sort
		for _, size := range []int{2, 2, 1} {
			page := listProjects(t, authed, query)
			if len(page.Projects) != size || (page.NextCursor != nil) != (size == 2) {
				t.Fatalf("page by %s = %+v, want %d projects", sort, page, size)
			}
			paged = append(paged, page.Projects...)
			if page.NextCursor != nil {
				cursors[sort] = *page.NextCursor
				query = "limit=2&sort=" + sort + "&cursor=" + url.QueryEscape(*page.NextCursor)
			}
		}
		if !reflect.DeepEqual(paged, all.Projects) {
			t.Errorf("pages by %s = %+v\nwant %+v", sort, paged, all.Projects)
		}
	}

	// A cursor is a place in one order, so another order refuses it.
	for _, query := range []string{
		"sort=oldest&cursor=" + cursors["newest"],
		"sort=recent&cursor=" + cursors["name"],
		"cursor=" + cursors["oldest"],
		"cursor=bm90LWEtY3Vyc29y",
		"cursor=%21",
		"cursor=",
	} {
		authed.Get(t, projectsPath+"?"+query).ExpectProblem(t, http.StatusBadRequest, "invalid_cursor")
	}
}

func TestProjectListCursorKeepsItsPlace(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	var created []projecthttp.Project
	for _, name := range []string{"one", "two", "three", "four"} {
		created = append(created, app.CreateProject(t, authed, name))
	}
	first := listProjects(t, authed, "sort=newest&limit=2")
	if got := projectNames(first); !slices.Equal(got, []string{"four", "three"}) || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first)
	}

	// New projects do not shift the next page, and neither does losing the one
	// the cursor points at.
	app.CreateProject(t, authed, "five")
	authed.Delete(t, projectPath(created[2].Id)).ExpectStatus(t, http.StatusNoContent)
	next := listProjects(t, authed, "sort=newest&limit=2&cursor="+*first.NextCursor)
	if got := projectNames(next); !slices.Equal(got, []string{"two", "one"}) || next.NextCursor != nil {
		t.Errorf("second page = %+v", next)
	}

	// Deleted projects take no room on a page.
	authed.Delete(t, projectPath(created[3].Id)).ExpectStatus(t, http.StatusNoContent)
	if got := projectNames(listProjects(t, authed, "sort=newest&limit=2")); !slices.Equal(got, []string{"five", "two"}) {
		t.Errorf("first page after deletes = %v", got)
	}
}

func TestProjectListRejectsInvalidQueries(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	for query, fields := range map[string]map[string]string{
		"limit=0":                            {"limit": "invalid"},
		"limit=101":                          {"limit": "invalid"},
		"limit=ten":                          {"limit": "invalid"},
		"sort=updated":                       {"sort": "invalid"},
		"starred=yes":                        {"starred": "invalid"},
		"starred=true&starred=false":         {"starred": "invalid"},
		"query=" + strings.Repeat("q", 201):  {"query": "max"},
		"name=web":                           {"name": "unknown"},
		"sort=updated&limit=0&cursor=broken": {"sort": "invalid", "limit": "invalid"},
	} {
		authed.Get(t, projectsPath+"?"+query).ExpectInvalid(t, fields)
	}
	listProjects(t, authed, "limit=100&query="+strings.Repeat("q", 200))
}

func TestProjectCreateSelectsGitConnection(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	expect := func(want string, body projectBody) {
		t.Helper()
		created := createProject(t, authed, body)
		expectGitConnection(t, created, want)
		if got := storedText(t, app, "SELECT COALESCE(git_connection_id, '') FROM projects WHERE id = ?", created.Id); got != want {
			t.Fatalf("stored connection = %q, want %q", got, want)
		}
	}

	expect("", projectBody{"repository_url": gitHubRepo})
	personal := app.SeedGitConnection(t, owner.Id, "ada")
	expect(personal.ID, projectBody{"repository_url": gitHubRepo})
	expect(personal.ID, projectBody{"repository_url": "https://GitHub.com/ada/engine"})
	expect("", projectBody{"repository_url": gitHubRepo, "git_connection_id": nil})
	// The account's token must not go to another host.
	expect("", projectBody{"repository_url": "https://gitlab.com/ada/engine"})
	expect("", projectBody{"name": "No repository"})

	// With two accounts on the host, the client has to choose.
	work := app.SeedGitConnection(t, owner.Id, "ada-work")
	before := storedCount(t, app, "projects")
	authed.Post(t, projectsPath, projectBody{"repository_url": gitHubRepo}).
		ExpectProblem(t, http.StatusConflict, "git_connection_required")
	if after := storedCount(t, app, "projects"); after != before || len(app.ProjectDirectories(t)) != before {
		t.Errorf("refused request left a project: %d rows, directories %v, want %d", after, app.ProjectDirectories(t), before)
	}
	expect(work.ID, projectBody{"repository_url": gitHubRepo, "git_connection_id": work.ID})
	expect("", projectBody{"repository_url": gitHubRepo, "git_connection_id": nil})

	// A connection that cannot be used is no choice.
	expireGitConnection(t, app, work.ID)
	expect(personal.ID, projectBody{"repository_url": gitHubRepo})
}

func TestProjectMatchesSelfHostedGitServer(t *testing.T) {
	t.Parallel()

	public, private := harness.NewGitServer(t), harness.NewGitServer(t)
	account := harness.GitAccount{ID: 1, Login: "ada", Scopes: []string{"api"}}
	public.SetAccount(adaToken, account)
	private.SetAccount(adaToken2, account)
	private.SetAccount(bobToken, harness.GitAccount{ID: 2, Login: "bob"})
	app := harness.New(t, harness.WithGitProviders(public.Providers()...))
	_, _, authed := app.BootstrapAndLogin(t)
	connect := func(provider, token, host string) string {
		t.Helper()
		return harness.Decode[providerhttp.ProviderConnection](t, authed.Post(t, connectionsPath(provider),
			providerhttp.CreateProviderConnectionInput{Token: &token, Host: &host}), http.StatusCreated).ID
	}
	gitlab := connect("gitlab", adaToken, "https://gitlab.com")
	selfHosted := connect("gitlab", adaToken2, "https://"+private.Host())

	onPublic := projectBody{"repository_url": "https://gitlab.com/team/tools/engine"}
	onPrivate := projectBody{"repository_url": "https://" + private.Host() + "/team/tools/engine.git"}
	expectGitConnection(t, createProject(t, authed, onPublic), gitlab)
	expectGitConnection(t, createProject(t, authed, onPrivate), selfHosted)

	// Two kinds of provider on one host are ambiguous too.
	gitea := connect("gitea", bobToken, "https://"+private.Host())
	authed.Post(t, projectsPath, onPrivate).ExpectProblem(t, http.StatusConflict, "git_connection_required")
	onPrivate["git_connection_id"] = gitea
	expectGitConnection(t, createProject(t, authed, onPrivate), gitea)
}

func TestProjectRejectsUnavailableGitConnections(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	usable := app.SeedGitConnection(t, owner.Id, "ada")
	expired := app.SeedGitConnection(t, owner.Id, "ada-expired")
	foreign := app.SeedGitConnection(t, app.SeedOtherUser(t), "eve")
	rejected := syncGitHubToken(t, app, owner.Id, "a-token-github-refuses")
	before := createProject(t, authed, projectBody{"repository_url": gitHubRepo, "git_connection_id": expired.ID})
	expireGitConnection(t, app, expired.ID)

	for _, tc := range []struct {
		name, repository, connection string
	}{
		{"unknown", gitHubRepo, uuid.NewString()},
		{"empty", gitHubRepo, ""},
		{"expired", gitHubRepo, expired.ID},
		{"rejected by the provider", gitHubRepo, rejected.ID},
		{"of another account", gitHubRepo, foreign.ID},
		{"for another host", "https://gitlab.com/ada/engine", usable.ID},
		{"without a repository", "", usable.ID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := projectBody{"name": "Engine", "repository_url": tc.repository, "git_connection_id": tc.connection}
			want := map[string]string{"git_connection_id": "invalid"}
			authed.Post(t, projectsPath, body).ExpectInvalid(t, want)
			authed.Patch(t, projectPath(before.Id), body).ExpectInvalid(t, want)
		})
	}
	expectProject(t, authed, getProject(t, authed, before.Id), before)
	if n := storedCount(t, app, "projects"); n != 1 {
		t.Errorf("%d projects are stored, want 1", n)
	}

	// A project whose own connection expired can still be renamed.
	renamed := patchProject(t, authed, before.Id, projectBody{"name": "Engine"})
	expectGitConnection(t, renamed, expired.ID)
}

func TestProjectUpdateSelectsGitConnection(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	personal := app.SeedGitConnection(t, owner.Id, "ada")
	p := app.CreateProject(t, authed, "Engine")
	patch := func(want string, body projectBody) {
		t.Helper()
		got := patchProject(t, authed, p.Id, body)
		expectGitConnection(t, got, want)
		expectProject(t, authed, getProject(t, authed, p.Id), got)
	}

	// The first repository selects a connection as on creation.
	patch(personal.ID, projectBody{"repository_url": gitHubRepo})
	patch("", projectBody{"repository_url": ""})
	work := app.SeedGitConnection(t, owner.Id, "ada-work")
	authed.Patch(t, projectPath(p.Id), projectBody{"repository_url": gitHubRepo}).
		ExpectProblem(t, http.StatusConflict, "git_connection_required")
	patch(work.ID, projectBody{"repository_url": gitHubRepo, "git_connection_id": work.ID})

	// Later the selection stays, although two accounts match.
	patch(work.ID, projectBody{"repository_url": "https://github.com/ada/compiler"})
	patch(personal.ID, projectBody{"git_connection_id": personal.ID})

	// A connection never follows the project to another host.
	gitLabRepo := "https://gitlab.com/ada/engine"
	authed.Patch(t, projectPath(p.Id), projectBody{"repository_url": gitLabRepo}).
		ExpectInvalid(t, map[string]string{"git_connection_id": "invalid"})
	if got := getProject(t, authed, p.Id); got.RepositoryUrl != "https://github.com/ada/compiler" {
		t.Fatalf("refused update changed the repository to %s", got.RepositoryUrl)
	}
	patch("", projectBody{"repository_url": gitLabRepo, "git_connection_id": nil})

	// Anonymous access is a selection as well.
	patch("", projectBody{"repository_url": gitHubRepo})
}

func TestProjectUpdateRefusesStaleGitSelection(t *testing.T) {
	t.Parallel()

	hook := &harness.GitLookupHook{}
	app := harness.New(t, harness.WithGitProviders(hook))
	owner, _, authed := app.BootstrapAndLogin(t)
	conn := app.SeedGitConnection(t, owner.Id, "ada")
	p := createProject(t, authed, projectBody{"repository_url": gitHubRepo})
	expectGitConnection(t, p, conn.ID)

	// Another client moves the project to GitLab while this request checks that
	// the connection matches GitHub. Saving both would mix the two.
	moved, anonymous := "https://gitlab.com/ada/engine", ""
	updated := make(chan error, 1)
	hook.RunOnNextLookup(func() {
		updated <- app.Projects.Update(t.Context(), p.Id, projectmod.UpdateRequest{RepositoryURL: &moved, GitConnectionID: &anonymous})
	})
	body := projectBody{"git_connection_id": conn.ID, "name": "Stale"}
	authed.Patch(t, projectPath(p.Id), body).ExpectProblem(t, http.StatusConflict, "provider_connection_conflict")
	if err := harness.Receive(t, "the other update", updated); err != nil {
		t.Fatal(err)
	}
	got := getProject(t, authed, p.Id)
	expectGitConnection(t, got, "")
	if got.RepositoryUrl != moved || got.Name != p.Name {
		t.Errorf("project = %+v, want only the other update", got)
	}
}

func TestProjectConcurrentUpdatesKeepEveryField(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	p := app.CreateProject(t, authed, "Website")
	patch := func(body projectBody) func() *harness.Response {
		return func() *harness.Response { return authed.Patch(t, projectPath(p.Id), body) }
	}
	for round := range 4 {
		name, description, starred := fmt.Sprintf("Website %d", round), fmt.Sprintf("Round %d", round), round%2 == 0
		for _, resp := range harness.Concurrently(t,
			patch(projectBody{"name": name}), patch(projectBody{"description": description}), patch(projectBody{"starred": starred}),
		) {
			resp.ExpectStatus(t, http.StatusOK)
		}
		if got := getProject(t, authed, p.Id); got.Name != name || got.Description != description || got.Starred != starred {
			t.Fatalf("round %d lost an update: %+v", round, got)
		}
	}
}

func TestProjectDeleteRemovesItsSessions(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	profile := app.SeedLLMProfile(t, owner.Id)
	doomed, kept := app.CreateProject(t, authed, "Doomed"), app.CreateProject(t, authed, "Kept")
	newSession := func(projectID string) string {
		t.Helper()
		return app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: projectID}).Id
	}
	first, second, other := newSession(doomed.Id), newSession(doomed.Id), newSession(kept.Id)
	postTurn(t, authed, first).ExpectStatus(t, http.StatusAccepted)
	app.WaitSessionIdle(t, first)
	// The database allows sessions of several accounts in one project.
	foreign, err := app.Sessions.Create(t.Context(), session.CreateRequest{
		ProjectID: doomed.Id, OwnerID: app.SeedOtherUser(t), ProfileID: profile.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitSessionSettled(t, foreign.ID)

	secrets, err := secretstore.New(app.DB, app.Config.Secret)
	if err != nil {
		t.Fatal(err)
	}
	for scopeID, scope := range map[string]secretstore.Scope{
		doomed.Id: secretstore.ScopeProject, kept.Id: secretstore.ScopeProject, first: secretstore.ScopeSession,
	} {
		if _, err := secrets.Set(t.Context(), secretstore.SetInput{
			OwnerID: owner.Id, Scope: scope, ScopeID: scopeID, Name: "API_KEY", Value: "a-secret-value",
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{first, second} {
		if err := os.WriteFile(filepath.Join(app.Workspace.SessionWorkspace(doomed.Id, id), "draft.txt"), []byte("unsaved"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if storedCount(t, app, "session_events WHERE session_id = ?", first) == 0 {
		t.Fatal("the turn stored no events")
	}

	resp := authed.Delete(t, projectPath(doomed.Id)).ExpectStatus(t, http.StatusNoContent)
	if len(resp.Body) != 0 {
		t.Errorf("delete returned a body: %s", resp.Body)
	}

	removed := app.Runner.RemovedSessions()
	slices.Sort(removed)
	if want := slices.Sorted(slices.Values([]string{first, second, foreign.ID})); !slices.Equal(removed, want) {
		t.Errorf("removed sandboxes = %v, want %v", removed, want)
	}
	for _, id := range []string{first, second} {
		if app.Runner.Running(id) {
			t.Errorf("session %s still runs", id)
		}
		if exists(t, app.Workspace.SessionRoot(doomed.Id, id)) {
			t.Errorf("session %s left files behind", id)
		}
		authed.Get(t, "/api/v1/sessions/"+id).ExpectProblem(t, http.StatusNotFound, "not_found")
	}
	for _, left := range []struct{ rows, id string }{
		{"project_sessions WHERE project_id = ?", doomed.Id},
		{"session_events WHERE session_id = ?", first},
		{"secrets WHERE scope_id = ?", doomed.Id},
		{"secrets WHERE scope_id = ?", first},
	} {
		if n := storedCount(t, app, left.rows, left.id); n != 0 {
			t.Errorf("%d rows are left in %s %s", n, left.rows, left.id)
		}
	}
	// The project's own directory stays on the server, as the API documents.
	if !exists(t, app.Workspace.ProjectRoot(doomed.Id)) {
		t.Error("the project directory is gone")
	}

	// The project is gone for every endpoint, and the other one is untouched.
	authed.Get(t, projectPath(doomed.Id)).ExpectProblem(t, http.StatusNotFound, "not_found")
	authed.Patch(t, projectPath(doomed.Id), projectBody{"starred": true}).ExpectProblem(t, http.StatusNotFound, "not_found")
	authed.Delete(t, projectPath(doomed.Id)).ExpectProblem(t, http.StatusNotFound, "not_found")
	authed.Post(t, "/api/v1/sessions", sessionhttp.CreateSessionInput{ProjectId: doomed.Id}).
		ExpectProblem(t, http.StatusNotFound, "not_found")
	list := listProjects(t, authed, "")
	if len(list.Projects) != 1 || list.Projects[0].Id != kept.Id || list.Projects[0].SessionCount != 1 {
		t.Errorf("projects = %+v, want only Kept with its session", list.Projects)
	}
	if !app.Runner.Running(other) || !exists(t, app.Workspace.SessionWorkspace(kept.Id, other)) {
		t.Error("deleting a project stopped another project's session")
	}
	if n := storedCount(t, app, "secrets WHERE scope_id = ?", kept.Id); n != 1 {
		t.Errorf("the other project has %d secrets, want 1", n)
	}
}

func TestProjectDeleteStopsRunningTurn(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	p := app.CreateProject(t, authed, "Website")
	s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: p.Id})
	started, stopped := make(chan struct{}), make(chan struct{})
	app.Runner.SetTurn(func(turn *harness.Turn) error {
		close(started)
		<-turn.Context.Done()
		close(stopped)
		return turn.Context.Err()
	})
	postTurn(t, authed, s.Id).ExpectStatus(t, http.StatusAccepted)
	harness.Receive(t, "the turn to start", started)

	authed.Delete(t, projectPath(p.Id)).ExpectStatus(t, http.StatusNoContent)
	harness.Receive(t, "the turn to stop", stopped)
	harness.Eventually(t, "the session host to exit", func() bool { return !app.Runner.Running(s.Id) })
	if app.Sessions.Running(s.Id) || !slices.Equal(app.Runner.RemovedSessions(), []string{s.Id}) {
		t.Errorf("turn running = %v, removed sandboxes = %v", app.Sessions.Running(s.Id), app.Runner.RemovedSessions())
	}
	if n := storedCount(t, app, "project_sessions"); n != 0 || exists(t, app.Workspace.SessionRoot(p.Id, s.Id)) {
		t.Errorf("%d sessions are left, files left = %v", n, exists(t, app.Workspace.SessionRoot(p.Id, s.Id)))
	}
}

func TestProjectDeleteWaitsForStartingSession(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	p := app.CreateProject(t, authed, "Website")
	ready := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: p.Id})

	held, released := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(released) })
	t.Cleanup(release) // The app cannot shut down while the start is held.
	app.Runner.SetReady(func(protocol.StartRequest, *protocol.Event) {
		close(held)
		<-released
	})
	starting := harness.Decode[sessionhttp.Session](t,
		authed.Post(t, "/api/v1/sessions", sessionhttp.CreateSessionInput{ProjectId: p.Id}), http.StatusCreated)
	harness.Receive(t, "the start", held)
	deleted := make(chan int, 1)
	go func() { deleted <- authed.Delete(t, projectPath(p.Id)).StatusCode }()

	// Sessions go oldest first, so the delete now reaches the starting one.
	harness.Eventually(t, "the first session to be removed", func() bool {
		return slices.Contains(app.Runner.RemovedSessions(), ready.Id)
	})
	// It must not remove a session whose host is about to run. A delete that does
	// not wait finishes during these reads.
	for range 5 {
		authed.Get(t, "/api/v1/sessions/"+starting.Id).ExpectStatus(t, http.StatusOK)
	}
	release()
	if got := harness.Receive(t, "the delete", deleted); got != http.StatusNoContent {
		t.Fatalf("delete = %d, want 204", got)
	}
	harness.Eventually(t, "the started host to exit", func() bool { return !app.Runner.Running(starting.Id) })
	if got := app.Runner.RemovedSessions(); !slices.Equal(got, []string{ready.Id, starting.Id}) {
		t.Errorf("removed sandboxes = %v, want %v", got, []string{ready.Id, starting.Id})
	}
	if n := storedCount(t, app, "project_sessions"); n != 0 || exists(t, app.Workspace.SessionRoot(p.Id, starting.Id)) {
		t.Errorf("%d sessions are left, files left = %v", n, exists(t, app.Workspace.SessionRoot(p.Id, starting.Id)))
	}
}

func TestProjectDeleteCanBeRetried(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	p := app.CreateProject(t, authed, "Website")
	s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: p.Id})

	// A project must not disappear while one of its sessions is still stored,
	// because nobody could find and delete that session any more.
	allow := app.RejectWrites(t, "DELETE ON project_sessions")
	authed.Delete(t, projectPath(p.Id)).ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	if got := getProject(t, authed, p.Id); got.SessionCount != 1 {
		t.Errorf("project after a failed delete = %+v, want its session", got)
	}
	authed.Get(t, "/api/v1/sessions/"+s.Id).ExpectStatus(t, http.StatusOK)

	// The project also survives when only its own row cannot be written.
	allow()
	allow = app.RejectWrites(t, "UPDATE OF deleted_at ON projects")
	authed.Delete(t, projectPath(p.Id)).ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	if got := getProject(t, authed, p.Id); got.SessionCount != 0 {
		t.Errorf("project after its sessions were deleted = %+v", got)
	}

	allow()
	authed.Delete(t, projectPath(p.Id)).ExpectStatus(t, http.StatusNoContent)
	authed.Get(t, projectPath(p.Id)).ExpectProblem(t, http.StatusNotFound, "not_found")
	if n := storedCount(t, app, "project_sessions"); n != 0 {
		t.Errorf("%d sessions are left", n)
	}
}

func TestProjectStorageFailures(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name     string
		fail     func(*testing.T, *harness.App)
		requests map[string]projectBody // "METHOD" for the project, "METHOD list" for the collection
	}{
		{
			name: "projects",
			fail: func(t *testing.T, app *harness.App) { app.BreakTable(t, "projects") },
			requests: map[string]projectBody{
				"GET list": nil, "POST list": {"name": "New"}, "GET": nil, "PATCH": {"name": "New"}, "DELETE": nil,
			},
		},
		{
			name:     "sessions",
			fail:     func(t *testing.T, app *harness.App) { app.BreakTable(t, "project_sessions") },
			requests: map[string]projectBody{"GET list": nil, "GET": nil, "DELETE": nil},
		},
		{
			name: "Git connections",
			fail: func(t *testing.T, app *harness.App) { app.BreakTable(t, "git_connections") },
			requests: map[string]projectBody{
				"POST list": {"repository_url": gitHubRepo}, "PATCH": {"repository_url": gitHubRepo},
			},
		},
		{
			name: "projects directory",
			fail: func(t *testing.T, app *harness.App) {
				// A disk that is not mounted looks like this.
				if err := os.Rename(app.DataDir.ProjectsPath(), app.DataDir.ProjectsPath()+".unmounted"); err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Rename(app.DataDir.ProjectsPath()+".unmounted", app.DataDir.ProjectsPath()) })
			},
			requests: map[string]projectBody{"POST list": {"name": "New"}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			app := harness.New(t)
			_, _, authed := app.BootstrapAndLogin(t)
			p := app.CreateProject(t, authed, "Website")
			tc.fail(t, app)
			for request, body := range tc.requests {
				method, path := request, projectPath(p.Id)
				if m, ok := strings.CutSuffix(request, " list"); ok {
					method, path = m, projectsPath
				}
				var payload any
				if body != nil {
					payload = body
				}
				resp := authed.Do(t, method, path, payload)
				resp.ExpectProblem(t, http.StatusInternalServerError, "internal_error")
				if bytes.Contains(resp.Body, []byte("no such")) {
					t.Errorf("%s leaks the cause: %s", request, resp.Body)
				}
			}
			if tc.name == "projects" {
				if dirs := app.ProjectDirectories(t); !slices.Equal(dirs, []string{p.Id}) {
					t.Errorf("a failed create left directories %v, want only %s", dirs, p.Id)
				}
			} else if n := storedCount(t, app, "projects WHERE deleted_at IS NULL AND name = 'Website' AND repository_url = ''"); n != 1 || storedCount(t, app, "projects") != 1 {
				t.Errorf("failed requests changed the stored projects")
			}
		})
	}
}

func TestProjectNotFound(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	for _, id := range []string{"abcdefghijkl", "NOT-AN-ID", uuid.NewString()} {
		authed.Get(t, projectPath(id)).ExpectProblem(t, http.StatusNotFound, "not_found")
		authed.Delete(t, projectPath(id)).ExpectProblem(t, http.StatusNotFound, "not_found")
		for _, body := range []projectBody{{"name": "New"}, {"starred": true}, {"git_connection_id": nil}} {
			authed.Patch(t, projectPath(id), body).ExpectProblem(t, http.StatusNotFound, "not_found")
		}
	}
}

func TestProjectEndpointsRequireAuth(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	p := app.CreateProject(t, authed, "Website")
	for _, client := range []*harness.Client{app.Client(), app.Client().WithBearer("not-a-token")} {
		for _, resp := range []*harness.Response{
			client.Get(t, projectsPath),
			client.Post(t, projectsPath, projectBody{"name": "Mallory"}),
			client.Get(t, projectPath(p.Id)),
			client.Patch(t, projectPath(p.Id), projectBody{"name": "Mallory"}),
			client.Delete(t, projectPath(p.Id)),
		} {
			resp.ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
		}
	}
	if list := listProjects(t, authed, ""); !reflect.DeepEqual(list.Projects, []projecthttp.Project{p}) {
		t.Errorf("projects = %+v, want %+v unchanged", list.Projects, p)
	}
}
