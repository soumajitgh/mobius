package integration_test

import (
	"bytes"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	githttp "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/httpapi"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

// Access tokens the tests register on the local Git server.
const (
	adaToken  = "ada-access-token-1111"
	adaToken2 = "ada-access-token-2222"
	bobToken  = "bob-access-token-3333"
)

// gitHubAccount is an account whose classic token has the scope Mobius needs.
func gitHubAccount(id int, login string, repos ...harness.GitRepository) harness.GitAccount {
	return harness.GitAccount{ID: id, Login: login, Scopes: []string{"repo"}, Repositories: repos}
}

func connectionsPath(provider string) string {
	return "/api/v1/providers/" + provider + "/connections"
}

func repositoriesPath(provider, connectionID string, query url.Values) string {
	path := connectionsPath(provider) + "/" + connectionID + "/repositories"
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	return path
}

// connectGit saves token through the API and returns the new connection.
func connectGit(t *testing.T, client *harness.Client, provider, token string) providerhttp.ProviderConnection {
	t.Helper()
	return harness.Decode[providerhttp.ProviderConnection](t,
		client.Post(t, connectionsPath(provider), providerhttp.CreateProviderConnectionInput{Token: &token}), http.StatusCreated)
}

// listRepositories returns the full names of the matching repositories in order.
func listRepositories(t *testing.T, client *harness.Client, connectionID string, query url.Values) []string {
	t.Helper()
	list := harness.Decode[githttp.GitRepositoryList](t,
		client.Get(t, repositoriesPath("github", connectionID, query)), http.StatusOK)
	names := make([]string, len(list.Repositories))
	for i, repo := range list.Repositories {
		names[i] = repo.FullName
	}
	return names
}

func TestGitConnectReadsAccountFromProvider(t *testing.T) {
	t.Parallel()

	// Token expiry dates have day precision on GitLab.
	nextYear := time.Now().UTC().AddDate(1, 0, 0).Truncate(24 * time.Hour)
	nextWeek := time.Now().UTC().AddDate(0, 0, 7).Truncate(24 * time.Hour)

	for _, tc := range []struct {
		name, provider string
		selfHosted     bool
		account        harness.GitAccount
		wantHost       string // empty for the self-hosted server's own address
		wantStatus     string
		wantExpiry     *time.Time
	}{
		{
			name: "GitHub", provider: "github", wantHost: "github.com", wantStatus: "connected", wantExpiry: &nextYear,
			account: harness.GitAccount{ID: 11, Login: "ada", Scopes: []string{"read:org", "repo"}, ExpiresAt: nextYear},
		},
		{
			name: "GitHub token close to its expiry", provider: "github", wantHost: "github.com", wantStatus: "expiring_soon", wantExpiry: &nextWeek,
			account: harness.GitAccount{ID: 11, Login: "ada", Scopes: []string{"repo"}, ExpiresAt: nextWeek},
		},
		{
			name: "GitLab", provider: "gitlab", wantHost: "gitlab.com", wantStatus: "connected", wantExpiry: &nextYear,
			account: harness.GitAccount{ID: 12, Login: "ada", Scopes: []string{"api"}, ExpiresAt: nextYear},
		},
		{
			name: "self-hosted GitLab without token details", provider: "gitlab", selfHosted: true, wantStatus: "connected",
			account: harness.GitAccount{ID: 13, Login: "ada"},
		},
		{
			name: "Gitea", provider: "gitea", wantHost: "gitea.com", wantStatus: "connected",
			account: harness.GitAccount{ID: 14, Login: "ada"},
		},
		{
			name: "self-hosted Gitea", provider: "gitea", selfHosted: true, wantStatus: "connected",
			account: harness.GitAccount{ID: 15, Login: "ada"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			public := harness.NewGitServer(t)
			server, in := public, providerhttp.CreateProviderConnectionInput{Token: new(adaToken)}
			if tc.selfHosted {
				server = harness.NewGitServer(t)
				tc.wantHost = server.Host()
				in.Host = new("https://" + tc.wantHost + "/")
			}
			server.SetAccount(adaToken, tc.account)
			app := harness.New(t, harness.WithGitProviders(public.Providers()...))
			_, _, authed := app.BootstrapAndLogin(t)

			resp := authed.Post(t, connectionsPath(tc.provider), in)
			got := harness.Decode[providerhttp.ProviderConnection](t, resp, http.StatusCreated)
			path := connectionsPath(tc.provider) + "/" + got.ID
			resp.ExpectHeader(t, "Location", path)
			if got.Name != "ada" || got.Status != tc.wantStatus || got.Managed || got.Git == nil {
				t.Fatalf("connection = %s", resp.Body)
			}
			want := providerhttp.GitConnectionDetails{
				AccountID: fmt.Sprint(tc.account.ID), Default: true, Host: &tc.wantHost, Login: new("ada"),
				TokenHint: new("1111"), ExpiresAt: tc.wantExpiry, UpdatedAt: got.Git.UpdatedAt,
			}
			if tc.account.Scopes != nil && tc.provider != "gitea" {
				want.Scopes = &tc.account.Scopes
			}
			if !reflect.DeepEqual(*got.Git, want) {
				t.Errorf("git details = %s", resp.Body)
			}
			if stored := harness.Decode[providerhttp.ProviderConnection](t, authed.Get(t, path), http.StatusOK); !reflect.DeepEqual(stored, got) {
				t.Errorf("stored connection = %+v, created %+v", stored, got)
			}
			// A self-hosted token must never reach the public provider.
			if tc.selfHosted && len(public.Requests("")) != 0 {
				t.Errorf("public provider received %v", public.Requests(""))
			}
		})
	}
}

func TestGitConnectFailuresSaveNothing(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	_, _, authed := app.BootstrapAndLogin(t)

	for _, tc := range []struct {
		name, provider, token string
		setup                 func(*harness.GitServer)
		status                int
		code                  string
		offline               bool // the token is refused without asking the provider
	}{
		{name: "GitHub rejects the token", provider: "github", status: 422, code: "git_token_rejected"},
		{name: "GitLab rejects the token", provider: "gitlab", status: 422, code: "git_token_rejected"},
		{name: "Gitea rejects the token", provider: "gitea", status: 422, code: "git_token_rejected"},
		{
			name: "GitHub forbids the token", provider: "github", status: 422, code: "git_token_rejected",
			setup: func(s *harness.GitServer) { s.FailWith(http.StatusForbidden) },
		},
		{
			name: "GitLab token is revoked", provider: "gitlab", status: 422, code: "git_token_rejected",
			setup: func(s *harness.GitServer) {
				s.SetAccount(adaToken, harness.GitAccount{ID: 1, Login: "ada", Scopes: []string{"api"}, Revoked: true})
			},
		},
		{
			name: "GitHub token lacks the repo scope", provider: "github", status: 422, code: "git_missing_scopes",
			setup: func(s *harness.GitServer) {
				s.SetAccount(adaToken, harness.GitAccount{ID: 1, Login: "ada", Scopes: []string{"public_repo", "read:org"}})
			},
		},
		{
			name: "GitHub token has no scopes", provider: "github", status: 422, code: "git_missing_scopes",
			setup: func(s *harness.GitServer) {
				s.SetAccount(adaToken, harness.GitAccount{ID: 1, Login: "ada", Scopes: []string{}})
			},
		},
		{
			name: "GitLab token lacks the api scope", provider: "gitlab", status: 422, code: "git_missing_scopes",
			setup: func(s *harness.GitServer) {
				s.SetAccount(adaToken, harness.GitAccount{ID: 1, Login: "ada", Scopes: []string{"read_api"}})
			},
		},
		{
			name: "GitHub fine-grained token", provider: "github", token: "github_pat_1234567890",
			status: 422, code: "git_token_type_unsupported", offline: true,
		},
		{
			name: "GitHub token is not a classic one", provider: "github", status: 422, code: "git_token_type_unsupported",
			setup: func(s *harness.GitServer) { s.SetAccount(adaToken, harness.GitAccount{ID: 1, Login: "ada"}) },
		},
		{
			name: "GitHub fails", provider: "github", status: 502, code: "git_provider_unavailable",
			setup: func(s *harness.GitServer) { s.FailWith(http.StatusInternalServerError) },
		},
		{
			name: "Gitea answers without an account", provider: "gitea", status: 502, code: "git_provider_unavailable",
			setup: func(s *harness.GitServer) { s.SetAccount(adaToken, harness.GitAccount{}) },
		},
		// Last, because the server does not come back.
		{
			name: "GitLab is unreachable", provider: "gitlab", status: 502, code: "git_provider_unavailable",
			setup: (*harness.GitServer).Close, offline: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server.FailWith(0)
			server.Revoke(adaToken)
			if tc.setup != nil {
				tc.setup(server)
			}
			before := len(server.Requests(""))
			token := adaToken
			if tc.token != "" {
				token = tc.token
			}

			resp := authed.Post(t, connectionsPath(tc.provider), providerhttp.CreateProviderConnectionInput{Token: &token})
			resp.ExpectProblem(t, tc.status, tc.code)
			if bytes.Contains(resp.Body, []byte(token)) {
				t.Errorf("problem contains the token: %s", resp.Body)
			}
			if asked := len(server.Requests("")) > before; asked == tc.offline {
				t.Errorf("provider was asked = %v, want %v", asked, !tc.offline)
			}
			list := harness.Decode[providerhttp.ProviderConnectionList](t, authed.Get(t, connectionsPath(tc.provider)), http.StatusOK)
			if len(list.Connections) != 0 {
				t.Errorf("failed connect saved %+v", list.Connections)
			}
		})
	}
}

func TestGitRepositoriesMapProviderData(t *testing.T) {
	t.Parallel()

	older := time.Date(2026, time.March, 1, 8, 0, 0, 0, time.UTC)
	newer := older.AddDate(0, 1, 0)

	for _, tc := range []struct{ provider, owner, host string }{
		{provider: "github", owner: "ada", host: "github.com"},
		{provider: "gitlab", owner: "group/subgroup", host: "gitlab.com"},
		{provider: "gitea", owner: "ada", host: "gitea.com"},
	} {
		t.Run(tc.provider, func(t *testing.T) {
			t.Parallel()
			server := harness.NewGitServer(t)
			server.SetAccount(adaToken, harness.GitAccount{
				ID: 1, Login: "ada", Scopes: []string{"repo", "api"},
				Repositories: []harness.GitRepository{
					{Owner: tc.owner, Name: "engine", Description: "Notes", DefaultBranch: "trunk", Private: true, UpdatedAt: older},
					// A name that cannot be part of a clone URL is left out.
					{Owner: tc.owner, Name: "bad name", UpdatedAt: newer},
					{Owner: tc.owner, Name: "fork", DefaultBranch: "main", Archived: true, Fork: true, UpdatedAt: newer},
				},
			})
			app := harness.New(t, harness.WithGitProviders(server.Providers()...))
			_, _, authed := app.BootstrapAndLogin(t)
			conn := connectGit(t, authed, tc.provider, adaToken)

			got := harness.Decode[githttp.GitRepositoryList](t, authed.Get(t, repositoriesPath(tc.provider, conn.ID, nil)), http.StatusOK)
			want := []githttp.GitRepository{
				{
					FullName: tc.owner + "/fork", Owner: tc.owner, Name: "fork", DefaultBranch: "main",
					CloneUrl: "https://" + tc.host + "/" + tc.owner + "/fork.git", Archived: true, Fork: true, PushedAt: &newer,
				},
				{
					FullName: tc.owner + "/engine", Owner: tc.owner, Name: "engine", Description: "Notes", DefaultBranch: "trunk",
					CloneUrl: "https://" + tc.host + "/" + tc.owner + "/engine.git", Private: true, PushedAt: &older,
				},
			}
			if !reflect.DeepEqual(got.Repositories, want) {
				t.Errorf("repositories = %+v, want newest first %+v", got.Repositories, want)
			}
		})
	}
}

func TestGitRepositoriesOnSelfHostedServer(t *testing.T) {
	t.Parallel()

	for _, provider := range []string{"gitlab", "gitea"} {
		t.Run(provider, func(t *testing.T) {
			t.Parallel()
			public, private := harness.NewGitServer(t), harness.NewGitServer(t)
			// The same token is valid on both servers, with different repositories.
			public.SetAccount(adaToken, harness.GitAccount{ID: 1, Login: "ada", Repositories: []harness.GitRepository{{Owner: "ada", Name: "public"}}})
			private.SetAccount(adaToken, harness.GitAccount{ID: 2, Login: "ada", Repositories: []harness.GitRepository{{Owner: "ada", Name: "internal"}}})
			app := harness.New(t, harness.WithGitProviders(public.Providers()...))
			_, _, authed := app.BootstrapAndLogin(t)

			connectGit(t, authed, provider, adaToken)
			selfHosted := harness.Decode[providerhttp.ProviderConnection](t,
				authed.Post(t, connectionsPath(provider), providerhttp.CreateProviderConnectionInput{Token: new(adaToken), Host: new(private.Host())}), http.StatusCreated)

			got := harness.Decode[githttp.GitRepositoryList](t, authed.Get(t, repositoriesPath(provider, selfHosted.ID, nil)), http.StatusOK)
			if len(got.Repositories) != 1 || got.Repositories[0].CloneUrl != "https://"+private.Host()+"/ada/internal.git" {
				t.Errorf("repositories = %+v, want only the self-hosted one", got.Repositories)
			}
		})
	}
}

func TestGitRepositorySearchRanksMatches(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	// Listed in the reverse of the expected order, so the order proves ranking.
	now := time.Now().UTC()
	repos := []harness.GitRepository{
		{Owner: "ada", Name: "unrelated"},
		{Owner: "ada", Name: "notes", Description: "All about the API"},
		{Owner: "my-api-org", Name: "site"},
		{Owner: "ada", Name: "public-api"},
		{Owner: "api-team", Name: "docs"},
		{Owner: "ada", Name: "api-client"},
		{Owner: "ada", Name: "API"},
	}
	for i := range repos {
		repos[i].UpdatedAt = now.Add(-time.Duration(i) * time.Hour)
	}
	server.SetAccount(adaToken, gitHubAccount(1, "ada", repos...))
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	_, _, authed := app.BootstrapAndLogin(t)
	conn := connectGit(t, authed, "github", adaToken)

	ranked := []string{"ada/API", "ada/api-client", "api-team/docs", "ada/public-api", "my-api-org/site", "ada/notes"}
	for _, tc := range []struct {
		name  string
		query url.Values
		want  []string
	}{
		{"name, owner and description matches", url.Values{"query": {"api"}}, ranked},
		{"case and surrounding spaces are ignored", url.Values{"query": {"  aPi "}}, ranked},
		{"limit keeps the best matches", url.Values{"query": {"api"}, "limit": {"2"}}, ranked[:2]},
		{"full name", url.Values{"query": {"ada/api-client"}}, []string{"ada/api-client"}},
		{"no match", url.Values{"query": {"compiler"}}, []string{}},
		{"no query lists the most recent", url.Values{"limit": {"2"}}, []string{"ada/unrelated", "ada/notes"}},
	} {
		if got := listRepositories(t, authed, conn.ID, tc.query); !slices.Equal(got, tc.want) {
			t.Errorf("%s: repositories = %v, want %v", tc.name, got, tc.want)
		}
	}
	if resp := authed.Get(t, repositoriesPath("github", conn.ID, url.Values{"query": {"compiler"}})); !bytes.Contains(resp.Body, []byte(`"items":[]`)) {
		t.Errorf("no match = %s, want an empty list", resp.Body)
	}
	// Typing in the picker filters one saved listing instead of asking GitHub again.
	if got := len(server.Requests("/user/repos")); got != 1 {
		t.Errorf("listing requests = %d, want 1", got)
	}
}

func TestGitRepositoriesReadEveryPage(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		provider, listing   string
		repositories, pages int
		last                int // the last repository the search can find
	}{
		{provider: "github", listing: "/user/repos", repositories: 120, pages: 3, last: 119},
		{provider: "gitlab", listing: "/api/v4/projects", repositories: 120, pages: 3, last: 119},
		{provider: "gitea", listing: "/api/v1/user/repos", repositories: 120, pages: 3, last: 119},
		// Mobius stops after the 500 most recent repositories.
		{provider: "github", listing: "/user/repos", repositories: 510, pages: 10, last: 499},
	} {
		t.Run(fmt.Sprintf("%s with %d repositories", tc.provider, tc.repositories), func(t *testing.T) {
			t.Parallel()
			now := time.Now().UTC()
			account := harness.GitAccount{ID: 1, Login: "ada", Scopes: []string{"repo", "api"}}
			for i := range tc.repositories {
				account.Repositories = append(account.Repositories, harness.GitRepository{
					Owner: "ada", Name: fmt.Sprintf("repo-%03d", i), UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
				})
			}
			server := harness.NewGitServer(t)
			server.SetAccount(adaToken, account)
			app := harness.New(t, harness.WithGitProviders(server.Providers()...))
			_, _, authed := app.BootstrapAndLogin(t)
			conn := connectGit(t, authed, tc.provider, adaToken)
			search := func(query url.Values) []githttp.GitRepository {
				t.Helper()
				return harness.Decode[githttp.GitRepositoryList](t, authed.Get(t, repositoriesPath(tc.provider, conn.ID, query)), http.StatusOK).Repositories
			}

			if got := search(nil); len(got) != 20 || got[0].Name != "repo-000" || got[19].Name != "repo-019" {
				t.Errorf("default listing has %d repositories, want the 20 most recent", len(got))
			}
			if got := search(url.Values{"limit": {"50"}}); len(got) != 50 {
				t.Errorf("limit 50 returned %d repositories", len(got))
			}
			if got := search(url.Values{"query": {fmt.Sprintf("repo-%03d", tc.last)}}); len(got) != 1 {
				t.Errorf("repository %d was not found: %+v", tc.last, got)
			}
			if got := search(url.Values{"query": {fmt.Sprintf("repo-%03d", tc.last+1)}}); len(got) != 0 {
				t.Errorf("found %+v beyond the last repository", got)
			}
			var pages []string
			for _, r := range server.Requests(tc.listing) {
				pages = append(pages, r.Query.Get("page"))
			}
			if len(pages) != tc.pages || pages[0] != "1" || pages[tc.pages-1] != fmt.Sprint(tc.pages) {
				t.Errorf("requested pages %v, want 1 to %d once each", pages, tc.pages)
			}
		})
	}
}

func TestGitRepositoriesProviderFailures(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	account := gitHubAccount(1, "ada", harness.GitRepository{Owner: "ada", Name: "engine"})
	server.SetAccount(adaToken, account)
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	_, _, authed := app.BootstrapAndLogin(t)
	conn := connectGit(t, authed, "github", adaToken)
	path := repositoriesPath("github", conn.ID, nil)

	server.FailWith(http.StatusServiceUnavailable)
	authed.Get(t, path).ExpectProblem(t, http.StatusBadGateway, "git_provider_unavailable")
	server.FailWith(0)
	server.Revoke(adaToken)
	authed.Get(t, path).ExpectProblem(t, http.StatusConflict, "git_connection_rejected")

	// Failures are not remembered: the next request asks GitHub again.
	server.SetAccount(adaToken, account)
	if got := listRepositories(t, authed, conn.ID, nil); !slices.Equal(got, []string{"ada/engine"}) {
		t.Errorf("repositories after recovery = %v", got)
	}

	server.SetAccount(bobToken, gitHubAccount(2, "bob"))
	other := connectGit(t, authed, "github", bobToken)
	server.Close()
	authed.Get(t, repositoriesPath("github", other.ID, nil)).ExpectProblem(t, http.StatusBadGateway, "git_provider_unavailable")
}

func TestGitRepositoriesRequireOwnUsableConnection(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	server.SetAccount(adaToken, gitHubAccount(1, "ada"))
	server.SetAccount(adaToken2, harness.GitAccount{ID: 2, Login: "old", Scopes: []string{"repo"}, ExpiresAt: time.Now().Add(-time.Hour)})
	server.SetAccount(bobToken, gitHubAccount(3, "bob"))
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	_, _, authed := app.BootstrapAndLogin(t)
	conn := connectGit(t, authed, "github", adaToken)
	expired := connectGit(t, authed, "github", adaToken2)
	if expired.Status != "expired" {
		t.Errorf("expired token status = %q", expired.Status)
	}

	stranger, err := app.Git.Connect(t.Context(), app.SeedOtherUser(t), gitprovider.GitHub, bobToken)
	if err != nil {
		t.Fatal(err)
	}

	for name, path := range map[string]string{
		"unknown connection":             repositoriesPath("github", uuid.NewString(), nil),
		"connection of another provider": repositoriesPath("gitlab", conn.ID, nil),
		"connection of another account":  repositoriesPath("github", stranger.ID, nil),
		"expired token":                  repositoriesPath("github", expired.ID, nil),
		"unknown provider":               repositoriesPath("sourcehut", conn.ID, nil),
		"LLM provider":                   repositoriesPath("anthropic", conn.ID, nil),
	} {
		t.Run(name, func(t *testing.T) { authed.Get(t, path).ExpectProblem(t, http.StatusNotFound, "not_found") })
	}
	for name, tc := range map[string]struct {
		query  url.Values
		fields map[string]string
	}{
		"limit too small": {url.Values{"limit": {"0"}}, map[string]string{"limit": "invalid"}},
		"limit too large": {url.Values{"limit": {"51"}}, map[string]string{"limit": "invalid"}},
		"query too long":  {url.Values{"query": {strings.Repeat("a", 201)}}, map[string]string{"query": "max"}},
	} {
		t.Run(name, func(t *testing.T) {
			authed.Get(t, repositoriesPath("github", conn.ID, tc.query)).ExpectInvalid(t, tc.fields)
		})
	}
	app.Client().Get(t, repositoriesPath("github", conn.ID, nil)).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")

	if got := server.Requests("/user/repos"); len(got) != 0 {
		t.Errorf("refused requests still reached GitHub: %v", got)
	}
}

func TestGitTokenRotationKeepsTheAccount(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	server.SetAccount(adaToken, gitHubAccount(1, "ada", harness.GitRepository{Owner: "ada", Name: "before"}))
	server.SetAccount(adaToken2, gitHubAccount(1, "ada-renamed", harness.GitRepository{Owner: "ada", Name: "after"}))
	server.SetAccount(bobToken, gitHubAccount(2, "ada"))
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	_, _, authed := app.BootstrapAndLogin(t)
	conn := connectGit(t, authed, "github", adaToken)
	path := connectionsPath("github") + "/" + conn.ID
	rotate := func(token string) *harness.Response {
		return authed.Patch(t, path, providerhttp.UpdateProviderConnectionInput{Token: &token})
	}

	// A token of another account is refused, even when the login looks the same.
	rotate(bobToken).ExpectProblem(t, http.StatusConflict, "provider_connection_conflict")
	rotate("token-nobody-knows").ExpectProblem(t, http.StatusUnprocessableEntity, "git_token_rejected")
	if got := listRepositories(t, authed, conn.ID, nil); !slices.Equal(got, []string{"ada/before"}) {
		t.Errorf("repositories after refused tokens = %v, want the original account's", got)
	}

	// A new token of the same account replaces the old one at once, including
	// the saved repository listing. The account may have changed its login.
	rotated := harness.Decode[providerhttp.ProviderConnection](t, rotate(adaToken2), http.StatusOK)
	if rotated.ID != conn.ID || *rotated.Git.Login != "ada-renamed" || *rotated.Git.TokenHint != "2222" {
		t.Errorf("rotated connection = %+v %+v", rotated, rotated.Git)
	}
	if got := listRepositories(t, authed, conn.ID, nil); !slices.Equal(got, []string{"ada/after"}) {
		t.Errorf("repositories after rotation = %v", got)
	}
}

func TestGitTokensStaySealed(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	server.SetAccount(adaToken, gitHubAccount(1, "ada"))
	server.SetAccount(bobToken, gitHubAccount(2, "bob"))
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	_, _, authed := app.BootstrapAndLogin(t)
	ada := connectGit(t, authed, "github", adaToken)
	bob := connectGit(t, authed, "github", bobToken)

	// No response that describes the connection contains the token.
	for _, path := range []string{
		"/api/v1/providers", "/api/v1/providers/connections", "/api/v1/providers/github",
		connectionsPath("github"), connectionsPath("github") + "/" + ada.ID, repositoriesPath("github", ada.ID, nil),
	} {
		if resp := authed.Get(t, path).ExpectStatus(t, http.StatusOK); bytes.Contains(resp.Body, []byte(adaToken)) {
			t.Errorf("GET %s returns the token", path)
		}
	}

	// No column of the stored row contains it either.
	var rows []map[string]any
	if err := app.DB.Table("git_connections").Find(&rows).Error; err != nil || len(rows) != 2 {
		t.Fatalf("read stored connections: %v, %d rows", err, len(rows))
	}
	for _, row := range rows {
		for column, value := range row {
			if text := fmt.Sprintf("%s", value); strings.Contains(text, adaToken) || strings.Contains(text, bobToken) {
				t.Errorf("column %s stores a readable token", column)
			}
		}
	}

	// A sealed token works only in its own row, so copying Bob's into Ada's
	// connection does not give access to Bob's account.
	if err := app.DB.Exec(`UPDATE git_connections SET sealed_token = (SELECT sealed_token FROM git_connections WHERE id = ?) WHERE id = ?`, bob.ID, ada.ID).Error; err != nil {
		t.Fatal(err)
	}
	before := len(server.Requests(""))
	authed.Get(t, repositoriesPath("github", ada.ID, url.Values{"query": {"x"}})).ExpectProblem(t, http.StatusBadGateway, "git_provider_unavailable")
	if got := server.Requests("")[before:]; len(got) != 0 {
		t.Errorf("a copied token was sent to GitHub: %v", got)
	}
}

func TestGitEnvironmentConnectionIsReadOnly(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	server.SetAccount(adaToken, gitHubAccount(1, "ada", harness.GitRepository{Owner: "ada", Name: "engine"}))
	server.SetAccount(adaToken2, gitHubAccount(1, "ada"))
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	owner, _, authed := app.BootstrapAndLogin(t)
	conn := syncGitHubToken(t, app, owner.Id, adaToken)
	path := connectionsPath("github") + "/" + conn.ID

	before := authed.Get(t, path)
	view := harness.Decode[providerhttp.ProviderConnection](t, before, http.StatusOK)
	if !view.Managed || view.StatusLabel != "Managed by environment" || *view.Git.EnvironmentVariable != "MOBIUS_SERVER_GITHUB_TOKEN" {
		t.Errorf("managed connection = %s", before.Body)
	}
	if got := listRepositories(t, authed, conn.ID, nil); !slices.Equal(got, []string{"ada/engine"}) {
		t.Errorf("repositories = %v", got)
	}

	for name, resp := range map[string]*harness.Response{
		"rename":  authed.Patch(t, path, providerhttp.UpdateProviderConnectionInput{Name: new("Mine")}),
		"rotate":  authed.Patch(t, path, providerhttp.UpdateProviderConnectionInput{Token: new(adaToken2)}),
		"delete":  authed.Delete(t, path),
		"connect": authed.Post(t, connectionsPath("github"), providerhttp.CreateProviderConnectionInput{Token: new(adaToken2)}),
	} {
		t.Run(name, func(t *testing.T) {
			resp.ExpectProblem(t, http.StatusConflict, "provider_connection_managed")
		})
	}
	if after := authed.Get(t, path); !bytes.Equal(after.Body, before.Body) {
		t.Errorf("refused changes altered the connection:\nbefore %s\nafter  %s", before.Body, after.Body)
	}
}

func TestGitEnvironmentTokenLifecycle(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	account := gitHubAccount(1, "ada", harness.GitRepository{Owner: "ada", Name: "engine"})
	server.SetAccount(adaToken, account)
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	owner, _, authed := app.BootstrapAndLogin(t)
	expectStatus := func(id, status string) {
		t.Helper()
		resp := authed.Get(t, connectionsPath("github")+"/"+id)
		got := harness.Decode[providerhttp.ProviderConnection](t, resp, http.StatusOK)
		if got.Status != status || (got.Git.Problem != nil) != (status != "connected") {
			t.Errorf("connection = %s, want status %s", resp.Body, status)
		}
	}

	conn := syncGitHubToken(t, app, owner.Id, adaToken)
	expectStatus(conn.ID, "connected")

	// GitHub being down at startup does not disable a token that worked before.
	server.FailWith(http.StatusServiceUnavailable)
	syncGitHubToken(t, app, owner.Id, adaToken)
	expectStatus(conn.ID, "unverified")
	server.FailWith(0)
	if got := listRepositories(t, authed, conn.ID, nil); !slices.Equal(got, []string{"ada/engine"}) {
		t.Errorf("repositories with an unverified token = %v", got)
	}

	// A rejected token stays visible with the reason, but is not used.
	server.Revoke(adaToken)
	syncGitHubToken(t, app, owner.Id, adaToken)
	expectStatus(conn.ID, "invalid")
	authed.Get(t, repositoriesPath("github", conn.ID, nil)).ExpectProblem(t, http.StatusNotFound, "not_found")
	server.SetAccount(adaToken, account)
	syncGitHubToken(t, app, owner.Id, adaToken)
	expectStatus(conn.ID, "connected")

	// A project keeps its connection when the variable is removed, as a
	// placeholder without a token, so it never switches to another account.
	created := harness.Decode[projecthttp.Project](t, authed.Post(t, "/api/v1/projects", map[string]any{
		"repository_url": "https://github.com/ada/engine", "git_connection_id": conn.ID,
	}), http.StatusCreated)
	if created.GitConnectionID == nil || *created.GitConnectionID != conn.ID {
		t.Fatalf("project connection = %v, want %s", created.GitConnectionID, conn.ID)
	}
	if _, err := app.Git.SyncEnvironment(t.Context(), owner.Id, nil); err != nil {
		t.Fatal(err)
	}
	expectStatus(conn.ID, "invalid")
	authed.Get(t, repositoriesPath("github", conn.ID, nil)).ExpectProblem(t, http.StatusNotFound, "not_found")

	// Without the project, nothing needs the placeholder any more.
	authed.Delete(t, "/api/v1/projects/"+created.Id).ExpectStatus(t, http.StatusNoContent)
	if _, err := app.Git.SyncEnvironment(t.Context(), owner.Id, nil); err != nil {
		t.Fatal(err)
	}
	authed.Get(t, connectionsPath("github")+"/"+conn.ID).ExpectProblem(t, http.StatusNotFound, "not_found")
}

// syncGitHubToken applies MOBIUS_SERVER_GITHUB_TOKEN as a server start does.
func syncGitHubToken(t *testing.T, app *harness.App, owner uuid.UUID, token string) gitprovider.Connection {
	t.Helper()
	synced, err := app.Git.SyncEnvironment(t.Context(), owner, gitprovider.EnvironmentTokens{gitprovider.GitHub: token})
	if err != nil || len(synced) != 1 {
		t.Fatalf("sync environment token: %v, %d connections", err, len(synced))
	}
	return synced[0]
}
