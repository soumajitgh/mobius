package restapi_test

import (
	githttp "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/httpapi"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
)

func TestGitConnectionRoutes(t *testing.T) {
	f := newProjectFixture(t)
	const base = "/api/v1/providers/github/connections"
	const projects = "/api/v1/projects"
	const remote = `"repository_url":"https://github.com/org/test.git"`
	create := func(token string) string {
		c := decodeBody[providerhttp.ProviderConnection](t, f.expect(f.do("POST", base, f.token, `{"token":"`+token+`"}`), 201, ""))
		if c.ID == "" || c.ID == "github" || c.Git == nil || c.Git.Login == nil {
			t.Fatalf("connection: %+v", c)
		}
		return c.ID
	}
	personal, work := create(browserToken), create(workToken)
	if work == personal {
		t.Fatal("shared connection ID")
	}
	w := base + "/" + work
	f.expect(f.do("POST", base, f.token, `{"token":"`+workToken+`"}`), 409, "provider_connection_conflict")
	f.expect(f.do("GET", w+"/repositories", f.token, ""), 200, "work-only")
	f.expect(f.do("PATCH", w, f.token, `{"token":"`+browserToken+`"}`), 409, "provider_connection_conflict")
	f.expect(f.do("PATCH", w, f.token, `{"name":"Office"}`), 200, "Office")
	f.expect(f.do("GET", "/api/v1/providers/gitlab/connections/"+work, f.token, ""), 404, "not_found")
	f.expect(f.do("GET", "/api/v1/providers?category=git&connected=true", f.token, ""), 200, `"multiple_connections":true`)
	f.expect(f.do("POST", projects, f.token, "{"+remote+"}"), 409, "git_connection_required")
	f.expect(f.do("POST", projects, f.token, `{"repository_url":"https://other.com/org/test","git_connection_id":"`+work+`"}`), 400, "git_connection_id")
	f.expect(f.do("PATCH", w, f.token, `{"is_default":true}`), 200, `"is_default":true`)
	p := decodeBody[projecthttp.Project](t, f.expect(f.do("POST", projects, f.token, "{"+remote+"}"), 201, work))
	path := projects + "/" + p.Id
	f.expect(f.do("DELETE", w, f.token, ""), 409, "provider_connection_in_use")
	f.expect(f.do("PATCH", path, f.token, `{"git_connection_id":null}`), 200, `"git_connection_id":null`)
	f.expect(f.do("PATCH", path, f.token, `{"git_connection_id":"`+personal+`"}`), 200, personal)
	f.expect(f.do("DELETE", w, f.token, ""), 204, "")
	f.expect(f.do("GET", w, f.token, ""), 404, "not_found")
	f.expect(f.do("POST", projects, f.token, `{`+remote+`,"git_connection_id":null}`), 201, `"git_connection_id":null`)
	for _, q := range []string{"category=unknown", "connected=maybe"} {
		f.expect(f.do("GET", "/api/v1/providers?"+q, f.token, ""), 400, "")
	}
}

func TestGitRepositoryPicker(t *testing.T) {
	f := newProjectFixture(t)
	c, err := f.git.Connect(t.Context(), f.owner, gitprovider.GitHub, browserToken)
	if err != nil {
		t.Fatal(err)
	}
	repos := "/api/v1/providers/github/connections/" + c.ID + "/repositories"
	f.expect(f.do("PATCH", "/api/v1/account/preferences", f.token, `{"default_git_connection_id":"`+c.ID+`"}`), 200, c.ID)
	f.expect(f.do("PATCH", "/api/v1/account/preferences", f.token, `{"default_git_connection_id":"BAD!"}`), 400, "invalid")
	all := decodeBody[githttp.GitRepositoryList](t, f.expect(f.do("GET", repos, f.token, ""), 200, ""))
	if len(all.Repositories) != 2 {
		t.Fatalf("repositories = %+v", all)
	}
	site := all.Repositories[0]
	if site.FullName != "octocat/website" || site.CloneUrl != "https://github.com/octocat/website.git" ||
		site.PushedAt == nil || all.Repositories[1].PushedAt != nil || !all.Repositories[1].Private {
		t.Fatalf("repositories = %+v", all)
	}
	matched := decodeBody[githttp.GitRepositoryList](t, f.expect(f.do("GET", repos+"?query=mob&limit=5", f.token, ""), 200, ""))
	if len(matched.Repositories) != 1 || matched.Repositories[0].Name != "mobius" {
		t.Fatalf("query results = %+v", matched)
	}
	limited := decodeBody[githttp.GitRepositoryList](t, f.expect(f.do("GET", repos+"?limit=1", f.token, ""), 200, ""))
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
	created := decodeBody[projecthttp.Project](t, f.expect(f.do("POST", "/api/v1/projects", f.token, `{"repository_url":"`+site.CloneUrl+`","default_branch":"`+site.DefaultBranch+`"}`), 201, ""))
	if created.Name != "website" || created.RepositoryUrl != site.CloneUrl {
		t.Fatalf("created from picker = %+v", created)
	}
}
