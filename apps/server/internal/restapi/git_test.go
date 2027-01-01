package restapi_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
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
	group := restapi.NewSpec().Authenticated(r)
	restapi.ProviderRoutes(group, group, group, restapi.ProviderDependencies{Git: stub, Logger: zap.NewNop().Sugar()})

	putRec := doAuthedJSON(t, r, http.MethodPost, "/api/v1/providers/github/connections", "", map[string]string{"token": "ghp_test_token"})
	if putRec.Code != http.StatusCreated {
		t.Fatalf("POST git connection got %d: %s", putRec.Code, putRec.Body.String())
	}
	var conn restapi.ProviderConnection
	if err := decodeData(putRec.Body.Bytes(), &conn); err != nil {
		t.Fatal(err)
	}
	if conn.ProviderID != "github" || conn.ID != "github" || conn.Git == nil || conn.Git.Login == nil || *conn.Git.Login != "octocat" {
		t.Fatalf("unexpected git connection: %+v", conn)
	}

	listRec := doAuthedJSON(t, r, http.MethodGet, "/api/v1/providers/connections", "", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET git connections got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed restapi.ProviderConnectionList
	if err := decodeData(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Connections) != 1 || listed.Connections[0].Category != "git" {
		t.Fatalf("unexpected git connection list: %+v", listed)
	}

	const base = "/api/v1/providers/github/connections"
	for _, tc := range []struct {
		method, path string
		body         any
		status       int
	}{
		{"POST", base, map[string]string{"token": "other"}, 409},
		{"PATCH", base + "/wrong", map[string]string{"token": "other"}, 404},
		{"DELETE", base + "/wrong", nil, 404},
		{"PATCH", base + "/github", map[string]bool{"default": true}, 200},
		{"PATCH", base + "/github", map[string]string{"token": "updated"}, 200},
		{"POST", base, map[string]string{"api_key": "wrong"}, 400},
		{"GET", "/api/v1/providers?category=unknown", nil, 400},
		{"GET", "/api/v1/providers?connected=maybe", nil, 400},
		{"GET", "/api/v1/providers/missing", nil, 404},
		{"GET", "/api/v1/providers/github/connections/github", nil, 200},
	} {
		rec := doAuthedJSON(t, r, tc.method, tc.path, "", tc.body)
		if rec.Code != tc.status {
			t.Fatalf("%s %s got %d %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
	catalog := doAuthedJSON(t, r, "GET", "/api/v1/providers?category=git&connected=true", "", nil)
	var items restapi.ProviderList
	if err := decodeData(catalog.Body.Bytes(), &items); err != nil || len(items.Providers) != 1 || items.Providers[0].ID != "github" || items.Providers[0].Capabilities.MultipleConnections {
		t.Fatalf("catalog: %s, %v", catalog.Body, err)
	}
	delRec := doAuthedJSON(t, r, http.MethodDelete, "/api/v1/providers/github/connections/github", "", nil)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE git connection got %d: %s", delRec.Code, delRec.Body.String())
	}
}

func TestGitRepositoryPicker(t *testing.T) {
	f := newProjectFixture(t)
	const sources, repos = "/api/v1/git/sources", "/api/v1/git/sources/github/repositories"

	before := decodeBody[restapi.GitSourceList](t, f.expect(f.do("GET", sources, f.token, ""), 200, ""))
	if len(before.Sources) != 1 || before.Sources[0].Provider != "github" || before.Sources[0].Connected || before.Sources[0].Login != nil {
		t.Fatalf("sources before connecting = %+v", before)
	}
	f.expect(f.do("GET", repos, f.token, ""), 409, "git_provider_not_connected")

	if _, err := f.git.Connect(t.Context(), f.owner, gitprovider.GitHub, browserToken); err != nil {
		t.Fatal(err)
	}
	after := decodeBody[restapi.GitSourceList](t, f.expect(f.do("GET", sources, f.token, ""), 200, ""))
	if !after.Sources[0].Connected || after.Sources[0].Login == nil || *after.Sources[0].Login != "octocat" || after.Sources[0].Default == nil || !*after.Sources[0].Default || after.Sources[0].Host == nil || *after.Sources[0].Host != "github.com" {
		t.Fatalf("sources after connecting = %+v", after)
	}
	f.expect(f.do("PATCH", "/api/v1/account/preferences", f.token, `{"default_git_provider":"github"}`), 200, `"default_git_provider":"github"`)
	f.expect(f.do("PATCH", "/api/v1/account/preferences", f.token, `{"default_git_provider":"gitlab"}`), 404, "not_found")
	f.expect(f.do("PATCH", "/api/v1/account/preferences", f.token, `{"default_git_provider":"BAD!"}`), 400, `"default_git_provider":"invalid"`)
	if strings.Contains(f.do("GET", sources, f.token, "").Body.String(), browserToken) {
		t.Fatal("sources disclosed the token")
	}

	all := decodeBody[restapi.GitRepositoryList](t, f.expect(f.do("GET", repos, f.token, ""), 200, ""))
	if len(all.Repositories) != 2 {
		t.Fatalf("repositories = %+v", all)
	}
	site := all.Repositories[0]
	if site.FullName != "octocat/website" || site.CloneUrl != "https://github.com/octocat/website.git" ||
		site.PushedAt == nil || all.Repositories[1].PushedAt != nil || !all.Repositories[1].Private {
		t.Fatalf("repositories = %+v", all)
	}
	matched := decodeBody[restapi.GitRepositoryList](t, f.expect(f.do("GET", repos+"?query=mob&limit=5", f.token, ""), 200, ""))
	if len(matched.Repositories) != 1 || matched.Repositories[0].Name != "mobius" {
		t.Fatalf("query results = %+v", matched)
	}
	limited := decodeBody[restapi.GitRepositoryList](t, f.expect(f.do("GET", repos+"?limit=1", f.token, ""), 200, ""))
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
	created := decodeBody[restapi.Project](t, f.expect(f.do("POST", "/api/v1/projects", f.token, `{"repository_url":"`+site.CloneUrl+`","default_branch":"`+site.DefaultBranch+`"}`), 201, ""))
	if created.Name != "website" || created.RepositoryUrl != site.CloneUrl {
		t.Fatalf("created from picker = %+v", created)
	}
}
