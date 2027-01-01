package gitapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider/gitapi"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/project/projectapi"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/apitest"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

type stubGitConnections struct {
	connections map[gitprovider.Kind]gitprovider.Connection
}

func (s *stubGitConnections) Providers() []gitprovider.Provider {
	return []gitprovider.Provider{gitprovider.NewGitHub(nil)}
}

func (s *stubGitConnections) SupportsCustomHost(kind gitprovider.Kind) bool {
	return kind != gitprovider.GitHub
}

func (s *stubGitConnections) Connections(_ context.Context, _ uuid.UUID) ([]gitprovider.Connection, error) {
	out := make([]gitprovider.Connection, 0, len(s.connections))
	for _, c := range s.connections {
		out = append(out, c)
	}
	return out, nil
}

func (s *stubGitConnections) ConnectWithHost(_ context.Context, _ uuid.UUID, kind gitprovider.Kind, _ string, host string) (gitprovider.Connection, error) {
	if host == "" {
		host = "github.com"
	}
	c := gitprovider.Connection{
		Provider:     kind,
		ProviderName: "GitHub",
		Login:        "octocat",
		Host:         host,
		TokenHint:    "ghp_…1234",
		Status:       gitprovider.StatusVerified,
		Default:      len(s.connections) == 0,
		UpdatedAt:    time.Now().UTC(),
	}
	s.connections[kind] = c
	return c, nil
}

func (s *stubGitConnections) SetDefaultProvider(_ context.Context, _ uuid.UUID, kind gitprovider.Kind) error {
	c, ok := s.connections[kind]
	if !ok {
		return gitprovider.ErrNotConnected
	}
	c.Default = true
	s.connections[kind] = c
	return nil
}

func (s *stubGitConnections) Disconnect(_ context.Context, _ uuid.UUID, kind gitprovider.Kind) error {
	if _, ok := s.connections[kind]; !ok {
		return gitprovider.ErrNotConnected
	}
	delete(s.connections, kind)
	return nil
}

func TestGitConnectionRoutes(t *testing.T) {
	stub := &stubGitConnections{connections: map[gitprovider.Kind]gitprovider.Connection{}}
	r := chi.NewRouter()
	owner := uuid.New()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			p := identity.Principal{User: identity.Account{ID: owner, Role: "admin", IsActive: true}, Session: uuid.New()}
			next.ServeHTTP(w, middleware.With(req, p))
		})
	})
	group := rest.NewSpec().Authenticated(r)
	gitapi.ConnectionRoutes(group, group, group, stub, zap.NewNop().Sugar())

	putRec := apitest.DoJSON(t, r, http.MethodPut, "/api/v1/connections/git/github", "", map[string]string{"token": "ghp_test_token"})
	if putRec.Code != http.StatusOK {
		t.Fatalf("PUT git connection got %d: %s", putRec.Code, putRec.Body.String())
	}
	var conn gitapi.GitConnection
	if err := json.NewDecoder(putRec.Body).Decode(&conn); err != nil {
		t.Fatal(err)
	}
	if conn.Provider != "github" || conn.Login == nil || *conn.Login != "octocat" {
		t.Fatalf("unexpected git connection: %+v", conn)
	}

	listRec := apitest.DoJSON(t, r, http.MethodGet, "/api/v1/connections/git", "", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET git connections got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed gitapi.GitConnectionList
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Connections) != 1 || len(listed.Providers) == 0 {
		t.Fatalf("unexpected git connection list: %+v", listed)
	}

	delRec := apitest.DoJSON(t, r, http.MethodDelete, "/api/v1/connections/git/github", "", nil)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE git connection got %d: %s", delRec.Code, delRec.Body.String())
	}
}

func TestGitRepositoryPicker(t *testing.T) {
	f := apitest.New(t)
	const sources, repos = "/api/v1/git/sources", "/api/v1/git/sources/github/repositories"

	before := apitest.Decode[gitapi.GitSourceList](t, f.Expect(f.Do("GET", sources, f.Token, ""), 200, ""))
	if len(before.Sources) != 1 || before.Sources[0].Provider != "github" || before.Sources[0].Connected || before.Sources[0].Login != nil {
		t.Fatalf("sources before connecting = %+v", before)
	}
	f.Expect(f.Do("GET", repos, f.Token, ""), 409, "git_provider_not_connected")

	if _, err := f.Git.Connect(t.Context(), f.Owner, gitprovider.GitHub, apitest.BrowserToken); err != nil {
		t.Fatal(err)
	}
	after := apitest.Decode[gitapi.GitSourceList](t, f.Expect(f.Do("GET", sources, f.Token, ""), 200, ""))
	if !after.Sources[0].Connected || after.Sources[0].Login == nil || *after.Sources[0].Login != "octocat" || after.Sources[0].Default == nil || !*after.Sources[0].Default || after.Sources[0].Host == nil || *after.Sources[0].Host != "github.com" {
		t.Fatalf("sources after connecting = %+v", after)
	}
	f.Expect(f.Do("PATCH", "/api/v1/account/preferences", f.Token, `{"default_git_provider":"github"}`), 200, `"default_git_provider":"github"`)
	f.Expect(f.Do("PATCH", "/api/v1/account/preferences", f.Token, `{"default_git_provider":"gitlab"}`), 404, "not_found")
	f.Expect(f.Do("PATCH", "/api/v1/account/preferences", f.Token, `{"default_git_provider":"BAD!"}`), 400, `"default_git_provider":"invalid"`)
	if strings.Contains(f.Do("GET", sources, f.Token, "").Body.String(), apitest.BrowserToken) {
		t.Fatal("sources disclosed the token")
	}

	all := apitest.Decode[gitapi.GitRepositoryList](t, f.Expect(f.Do("GET", repos, f.Token, ""), 200, ""))
	if len(all.Repositories) != 2 {
		t.Fatalf("repositories = %+v", all)
	}
	site := all.Repositories[0]
	if site.FullName != "octocat/website" || site.CloneUrl != "https://github.com/octocat/website.git" ||
		site.PushedAt == nil || all.Repositories[1].PushedAt != nil || !all.Repositories[1].Private {
		t.Fatalf("repositories = %+v", all)
	}
	matched := apitest.Decode[gitapi.GitRepositoryList](t, f.Expect(f.Do("GET", repos+"?query=mob&limit=5", f.Token, ""), 200, ""))
	if len(matched.Repositories) != 1 || matched.Repositories[0].Name != "mobius" {
		t.Fatalf("query results = %+v", matched)
	}
	limited := apitest.Decode[gitapi.GitRepositoryList](t, f.Expect(f.Do("GET", repos+"?limit=1", f.Token, ""), 200, ""))
	if len(limited.Repositories) != 1 {
		t.Fatalf("limit=1 returned %d", len(limited.Repositories))
	}

	f.Expect(f.Do("GET", repos+"?limit=0", f.Token, ""), 400, `"limit":"invalid"`)
	f.Expect(f.Do("GET", repos+"?limit=51", f.Token, ""), 400, `"limit":"invalid"`)
	f.Expect(f.Do("GET", repos+"?limit=x", f.Token, ""), 400, `"limit":"invalid"`)
	f.Expect(f.Do("GET", repos+"?query="+strings.Repeat("q", 201), f.Token, ""), 400, `"query":"max"`)
	f.Expect(f.Do("GET", repos+"?query=down", f.Token, ""), 502, "git_provider_unavailable")
	f.Expect(f.Do("GET", "/api/v1/git/sources/gitlab/repositories", f.Token, ""), 404, "not_found")
	f.Expect(f.Do("GET", "/api/v1/git/sources/GitHub/repositories", f.Token, ""), 404, "not_found")

	// A picked repository's clone URL creates a project.
	created := apitest.Decode[projectapi.Project](t, f.Expect(f.Do("POST", "/api/v1/projects", f.Token, `{"repository_url":"`+site.CloneUrl+`","default_branch":"`+site.DefaultBranch+`"}`), 201, ""))
	if created.Name != "website" || created.RepositoryUrl != site.CloneUrl {
		t.Fatalf("created from picker = %+v", created)
	}
}
