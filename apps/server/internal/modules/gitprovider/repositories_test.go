package gitprovider_test

import (
	"errors"
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/github"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
)

func TestRankRepositories(t *testing.T) {
	repo := func(owner, name, description string) gitprovider.RepositorySummary {
		return gitprovider.RepositorySummary{Repository: gitprovider.Repository{Owner: owner, Name: name}, Description: description}
	}
	repos := []gitprovider.RepositorySummary{
		repo("octocat", "website", "Marketing site for mobius"),
		repo("octocat", "mobius-docs", ""),
		repo("mobius-org", "api", ""),
		repo("octocat", "mobius", ""),
		repo("octocat", "the-mobius-strip", ""),
	}
	names := func(list []gitprovider.RepositorySummary) string {
		var out []string
		for _, r := range list {
			out = append(out, r.String())
		}
		return strings.Join(out, " ")
	}
	for query, want := range map[string]string{
		"":         "octocat/website octocat/mobius-docs mobius-org/api octocat/mobius octocat/the-mobius-strip",
		" Mobius ": "octocat/mobius octocat/mobius-docs mobius-org/api octocat/the-mobius-strip octocat/website",
		"cat/mob":  "octocat/mobius-docs octocat/mobius",
		"nothing":  "",
	} {
		if got := names(gitprovider.RankRepositories(repos, query, 0)); got != want {
			t.Errorf("RankRepositories(%q) = %q, want %q", query, got, want)
		}
	}
	if got := gitprovider.RankRepositories(repos, "mobius", 2); len(got) != 2 {
		t.Fatalf("limit returned %d repositories", len(got))
	}
}

// fakeRepositories serves 60 repositories over two pages of /user/repos.
func fakeRepositories(t *testing.T) (*github.Provider, *atomic.Int32) {
	t.Helper()
	var calls atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user":
			w.Header().Set("X-OAuth-Scopes", "repo")
			_, _ = w.Write([]byte(`{"login":"octocat"}`))
		case "/user/repos":
			calls.Add(1)
			if r.URL.Query().Get("sort") != "pushed" || r.URL.Query().Get("per_page") != "50" {
				t.Errorf("unexpected listing query %q", r.URL.RawQuery)
			}
			first, count := 0, 50
			if r.URL.Query().Get("page") == "2" {
				first, count = 50, 10
			}
			var items []string
			for i := first; i < first+count; i++ {
				items = append(items, fmt.Sprintf(`{"name":"repo-%02d","owner":{"login":"octocat"},"description":null,"default_branch":"main","private":%t,"pushed_at":"2026-12-01T10:00:00Z"}`, i, i%2 == 0))
			}
			// A malformed name from the API is skipped rather than offered.
			if first == 50 {
				items = append(items, `{"name":"../escape","owner":{"login":"octocat"}}`)
			}
			_, _ = w.Write([]byte("[" + strings.Join(items, ",") + "]"))
		case "/repos/octocat/repo-07":
			_, _ = w.Write([]byte(`{"default_branch":"trunk","private":false,"permissions":{"pull":true}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	gh := github.New(server.Client())
	gh.APIBase = server.URL
	return gh, &calls
}

func TestGitHubRepositoriesPagesAndCaches(t *testing.T) {
	gh, calls := fakeRepositories(t)
	all, err := gh.Repositories(t.Context(), token, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 60 || calls.Load() != 2 {
		t.Fatalf("listed %d repositories in %d requests", len(all), calls.Load())
	}
	first := all[0]
	if first.String() != "octocat/repo-00" || !first.Private || first.DefaultBranch != "main" || first.PushedAt.IsZero() ||
		first.CloneURL != "https://github.com/octocat/repo-00.git" {
		t.Fatalf("first repository = %+v", first)
	}
	found, err := gh.Repositories(t.Context(), token, "repo-5", 5)
	if err != nil || len(found) != 5 || found[0].Name != "repo-50" {
		t.Fatalf("search = %+v, %v", found, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("search refetched the listing: %d requests", calls.Load())
	}
	if _, err := gh.Repositories(t.Context(), "ghp_other1234567890", "", 5); !errors.Is(err, gitprovider.ErrRejected) {
		t.Fatalf("rejected token error = %v", err)
	}
}

func TestServiceBrowsesConnectedProvider(t *testing.T) {
	db, owner := openDB(t)
	gh, _ := fakeRepositories(t)
	svc, err := gitprovider.New(db, secret(1), gitprovider.NewRegistry(gh))
	if err != nil {
		t.Fatal(err)
	}
	if !svc.Browsable(gitprovider.GitHub) || svc.Browsable("gitlab") {
		t.Fatal("Browsable misreported provider support")
	}
	if _, err := svc.Repositories(t.Context(), owner, gitprovider.GitHub, "", 5); !errors.Is(err, gitprovider.ErrNotConnected) {
		t.Fatalf("Repositories without a token = %v", err)
	}
	if _, err := svc.Repositories(t.Context(), owner, "gitlab", "", 5); !errors.Is(err, gitprovider.ErrUnsupported) {
		t.Fatalf("Repositories for an unknown provider = %v", err)
	}
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, token); err != nil {
		t.Fatal(err)
	}
	repos, err := svc.Repositories(t.Context(), owner, gitprovider.GitHub, "repo-07", 5)
	if err != nil || len(repos) != 1 {
		t.Fatalf("Repositories = %+v, %v", repos, err)
	}
	summary, err := svc.LookupRepository(t.Context(), owner, gitprovider.GitHub, "octocat/repo-07")
	if err != nil || summary.DefaultBranch != "trunk" || summary.CloneURL != "https://github.com/octocat/repo-07.git" {
		t.Fatalf("LookupRepository = %+v, %v", summary, err)
	}
	for _, path := range []string{"octocat", "octocat/../x", "a/b/c"} {
		if _, err := svc.LookupRepository(t.Context(), owner, gitprovider.GitHub, path); !errors.Is(err, gitprovider.ErrInvalidRemote) {
			t.Errorf("LookupRepository(%q) = %v", path, err)
		}
	}
	if _, err := svc.LookupRepository(t.Context(), owner, gitprovider.GitHub, "octocat/missing"); !errors.Is(err, gitprovider.ErrRepositoryAccess) {
		t.Fatalf("LookupRepository for a hidden repository = %v", err)
	}
}
