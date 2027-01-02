package gitprovider_test

import (
	"encoding/base64"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/gitlab"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
)

const gitlabToken = "glpat-example1234567890"

func TestGitLabParseRepository(t *testing.T) {
	gl := gitlab.New(nil)
	valid := []struct {
		raw       string
		wantOwner string
		wantName  string
	}{
		{"https://gitlab.com/acme/web.git", "acme", "web"},
		{"https://gitlab.com/acme/web", "acme", "web"},
		{"https://gitlab.com/org/team/sub/service.git", "org/team/sub", "service"},
	}
	for _, tc := range valid {
		u, _ := url.Parse(tc.raw)
		repo, err := gl.ParseRepository(u)
		if err != nil {
			t.Fatalf("ParseRepository(%q) err = %v", tc.raw, err)
		}
		if repo.Owner != tc.wantOwner || repo.Name != tc.wantName {
			t.Fatalf("ParseRepository(%q) = %+v, want %s/%s", tc.raw, repo, tc.wantOwner, tc.wantName)
		}
	}

	invalid := []string{
		"https://gitlab.com/",
		"https://gitlab.com/onlyone",
		"https://gitlab.com/.hidden/repo",
		"https://gitlab.com/acme/..",
		"https://gitlab.com/acme/repo.atom",
		"https://gitlab.com/acme/repo.git.git",
	}
	for _, raw := range invalid {
		u, _ := url.Parse(raw)
		if _, err := gl.ParseRepository(u); !errors.Is(err, gitprovider.ErrInvalidRemote) {
			t.Fatalf("ParseRepository(%q) = %v, want ErrInvalidRemote", raw, err)
		}
	}
}

func TestGitLabVerifyRepositoriesAndMergeRequests(t *testing.T) {
	var listCalls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("PRIVATE-TOKEN")
		switch tok {
		case "glpat-bad":
			w.WriteHeader(http.StatusUnauthorized)
			return
		case "glpat-readonly":
			switch r.URL.Path {
			case "/user":
				_, _ = w.Write([]byte(`{"username":"gluser"}`))
			case "/personal_access_tokens/self":
				_, _ = w.Write([]byte(`{"scopes":["read_user"],"expires_at":"2027-06-01"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		case "glpat-revoked":
			switch r.URL.Path {
			case "/user":
				_, _ = w.Write([]byte(`{"username":"gluser"}`))
			case "/personal_access_tokens/self":
				_, _ = w.Write([]byte(`{"scopes":["api"],"revoked":true}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		case "glpat-legacy":
			if r.URL.Path == "/user" {
				_, _ = w.Write([]byte(`{"username":"legacyuser"}`))
				return
			}
			w.WriteHeader(http.StatusNotFound)
			return
		case gitlabToken:
		default:
			w.WriteHeader(http.StatusUnauthorized)
			return
		}

		switch r.URL.EscapedPath() {
		case "/user":
			_, _ = w.Write([]byte(`{"username":"gluser"}`))
		case "/personal_access_tokens/self":
			_, _ = w.Write([]byte(`{"scopes":["api","read_user"],"expires_at":"2027-06-01"}`))
		case "/projects":
			listCalls.Add(1)
			_, _ = w.Write([]byte(`[
				{"path_with_namespace":"org/team/api","description":"Core API","default_branch":"main","visibility":"private","archived":false,"last_activity_at":"2026-12-10T10:00:00Z"},
				{"path_with_namespace":"gluser/docs","description":"Public docs","default_branch":"trunk","visibility":"public","archived":true,"forked_from_project":{"id":1},"last_activity_at":"2026-12-09T10:00:00Z"}
			]`))
		case "/projects/org%2Fteam%2Fapi":
			_, _ = w.Write([]byte(`{"default_branch":"main","visibility":"private","permissions":{"group_access":{"access_level":30}}}`))
		case "/projects/org%2Fteam%2Fapi/merge_requests":
			switch r.URL.Query().Get("source_branch") {
			case "mobius/session/open1":
				_, _ = w.Write([]byte(`[{"iid":7,"web_url":"https://gitlab.com/org/team/api/-/merge_requests/7","title":"Add endpoint","state":"opened","draft":false,"target_branch":"main","source_branch":"mobius/session/open1"}]`))
			case "mobius/session/draft1":
				_, _ = w.Write([]byte(`[{"iid":8,"web_url":"https://gitlab.com/org/team/api/-/merge_requests/8","title":"Draft: WIP","state":"opened","draft":true,"target_branch":"main","source_branch":"mobius/session/draft1"}]`))
			case "mobius/session/merged1":
				_, _ = w.Write([]byte(`[{"iid":9,"web_url":"https://gitlab.com/org/team/api/-/merge_requests/9","title":"Done","state":"merged","draft":false,"target_branch":"main","source_branch":"mobius/session/merged1"}]`))
			case "mobius/session/closed1":
				_, _ = w.Write([]byte(`[{"iid":10,"web_url":"https://gitlab.com/org/team/api/-/merge_requests/10","title":"Drop","state":"closed","draft":false,"target_branch":"main","source_branch":"mobius/session/closed1"}]`))
			default:
				_, _ = w.Write([]byte(`[]`))
			}
		case "/projects/org%2Fteam%2Fapi/merge_requests/9":
			_, _ = w.Write([]byte(`{"iid":9,"web_url":"https://gitlab.com/org/team/api/-/merge_requests/9","title":"Done","state":"merged","draft":false,"target_branch":"main","source_branch":"mobius/session/merged1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	gl := gitlab.New(srv.Client())
	gl.APIBase = srv.URL

	db, owner := openDB(t)
	svc, err := gitprovider.New(db, secret(11), gitprovider.NewRegistry(gl))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitLab, "glpat-bad"); !errors.Is(err, gitprovider.ErrRejected) {
		t.Fatalf("bad token err = %v, want ErrRejected", err)
	}
	var missing *gitprovider.MissingScopesError
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitLab, "glpat-readonly"); !errors.As(err, &missing) || len(missing.Scopes) != 1 || missing.Scopes[0] != "api" {
		t.Fatalf("readonly token err = %v, want MissingScopesError(api)", err)
	}
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitLab, "glpat-revoked"); !errors.Is(err, gitprovider.ErrRejected) {
		t.Fatalf("revoked token err = %v, want ErrRejected", err)
	}
	// Older GitLab without /personal_access_tokens/self still verifies via /user.
	legacy, err := svc.Connect(t.Context(), owner, gitprovider.GitLab, "glpat-legacy")
	if err != nil || legacy.Login != "legacyuser" {
		t.Fatalf("legacy connect = (%+v, %v)", legacy, err)
	}

	conn, err := svc.Connect(t.Context(), owner, gitprovider.GitLab, gitlabToken)
	if err != nil {
		t.Fatalf("Connect GitLab: %v", err)
	}
	if conn.Login != "gluser" || conn.Host != "gitlab.com" || conn.ExpiresAt == nil || conn.ExpiresAt.Format("2006-01-02") != "2027-06-01" {
		t.Fatalf("unexpected connection: %+v", conn)
	}

	if err := svc.SetDefaultConnection(t.Context(), owner, conn.ID); err != nil {
		t.Fatal(err)
	}
	// Repository listing and caching.
	repos, err := svc.Repositories(t.Context(), owner, gitprovider.GitLab, "", 10)
	if err != nil || len(repos) != 2 {
		t.Fatalf("Repositories = (%+v, %v)", repos, err)
	}
	if repos[0].String() != "org/team/api" || !repos[0].Private || repos[0].CloneURL != "https://gitlab.com/org/team/api.git" {
		t.Fatalf("unexpected first repo: %+v", repos[0])
	}
	if repos[1].String() != "gluser/docs" || repos[1].Private || !repos[1].Archived || !repos[1].Fork {
		t.Fatalf("unexpected second repo: %+v", repos[1])
	}
	filtered, err := svc.Repositories(t.Context(), owner, gitprovider.GitLab, "api", 10)
	if err != nil || len(filtered) != 1 || filtered[0].Name != "api" {
		t.Fatalf("filtered Repositories = (%+v, %v)", filtered, err)
	}
	if listCalls.Load() != 1 {
		t.Fatalf("expected cached listing (1 call), got %d", listCalls.Load())
	}

	// RepositoryAuth uses oauth2:<token> Basic auth and checks nested subgroup access.
	remote := "https://gitlab.com/org/team/api.git"
	auth, err := svc.RepositoryAuth(t.Context(), owner, remote)
	if err != nil || auth == nil {
		t.Fatalf("RepositoryAuth = (%+v, %v)", auth, err)
	}
	wantHeader := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:"+gitlabToken))
	if auth.Header != wantHeader {
		t.Fatalf("AuthHeader = %q, want %q", auth.Header, wantHeader)
	}

	// Merge request lookups by branch and IID.
	mrCases := []struct {
		branch    string
		wantNum   int
		wantState string
		wantDraft bool
		wantNil   bool
	}{
		{"mobius/session/open1", 7, gitprovider.PRStateOpen, false, false},
		{"mobius/session/draft1", 8, gitprovider.PRStateDraft, true, false},
		{"mobius/session/merged1", 9, gitprovider.PRStateMerged, false, false},
		{"mobius/session/closed1", 10, gitprovider.PRStateClosed, false, false},
		{"mobius/session/none", 0, "", false, true},
	}
	for _, tc := range mrCases {
		mr, err := svc.PullRequestByBranch(t.Context(), owner, remote, tc.branch)
		if err != nil {
			t.Fatalf("PullRequestByBranch(%s): %v", tc.branch, err)
		}
		if tc.wantNil {
			if mr != nil {
				t.Fatalf("expected nil MR, got %+v", mr)
			}
			continue
		}
		if mr == nil || mr.Number != tc.wantNum || mr.State != tc.wantState || mr.Draft != tc.wantDraft {
			t.Fatalf("PullRequestByBranch(%s) = %+v, want num=%d state=%s draft=%t", tc.branch, mr, tc.wantNum, tc.wantState, tc.wantDraft)
		}
	}
	mr, err := svc.PullRequest(t.Context(), owner, remote, 9)
	if err != nil || mr == nil || mr.State != gitprovider.PRStateMerged || mr.Base != "main" {
		t.Fatalf("PullRequest(9) = (%+v, %v)", mr, err)
	}

	// PRInstructions emit GitLab API v4 instructions with escaped subgroup path.
	inst, ok := svc.PRInstructions(t.Context(), owner, remote, 0, "main", "mobius/session/abc", true)
	if !ok || !strings.Contains(inst, "https://gitlab.com/api/v4/projects/org%2Fteam%2Fapi/merge_requests") || !strings.Contains(inst, "GITLAB_TOKEN") || !strings.Contains(inst, "Draft: ") {
		t.Fatalf("unexpected GitLab create PRInstructions: ok=%t %q", ok, inst)
	}
	updateInst, ok := svc.PRInstructions(t.Context(), owner, remote, 7, "main", "mobius/session/abc", false)
	if !ok || !strings.Contains(updateInst, "PUT https://gitlab.com/api/v4/projects/org%2Fteam%2Fapi/merge_requests/7") {
		t.Fatalf("unexpected GitLab update PRInstructions: ok=%t %q", ok, updateInst)
	}
}

// hostRewriteTransport routes requests for one expected HTTPS host to a local
// httptest server, asserting that tokens are only sent to that host.
type hostRewriteTransport struct {
	wantHost string
	target   *url.URL
	base     http.RoundTripper
}

func (t hostRewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if !strings.EqualFold(req.URL.Host, t.wantHost) {
		return nil, errors.New("unexpected host: " + req.URL.Host)
	}
	cloned := req.Clone(req.Context())
	cloned.URL.Scheme = t.target.Scheme
	cloned.URL.Host = t.target.Host
	return t.base.RoundTrip(cloned)
}

func TestGitLabSelfHostedCustomHost(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != gitlabToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.EscapedPath() {
		case "/api/v4/user":
			_, _ = w.Write([]byte(`{"username":"alice"}`))
		case "/api/v4/personal_access_tokens/self":
			_, _ = w.Write([]byte(`{"scopes":["api"]}`))
		case "/api/v4/projects":
			_, _ = w.Write([]byte(`[{"path_with_namespace":"platform/core","default_branch":"main","visibility":"private","last_activity_at":"2026-12-10T00:00:00Z"}]`))
		case "/api/v4/projects/platform%2Fcore":
			_, _ = w.Write([]byte(`{"default_branch":"main","visibility":"private","permissions":{"project_access":{"access_level":40}}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	target, _ := url.Parse(srv.URL)
	client := srv.Client()
	client.Transport = hostRewriteTransport{
		wantHost: "gitlab.corp.example",
		target:   target,
		base:     client.Transport,
	}

	db, owner := openDB(t)
	svc, err := gitprovider.New(db, secret(12), gitprovider.NewRegistry(gitlab.New(client)))
	if err != nil {
		t.Fatal(err)
	}

	conn, err := svc.CreateConnection(t.Context(), owner, gitprovider.GitLab, gitlabToken, "https://gitlab.corp.example/", "")
	if err != nil {
		t.Fatalf("ConnectWithHost: %v", err)
	}
	if conn.Host != "gitlab.corp.example" || conn.Login != "alice" {
		t.Fatalf("unexpected custom-host connection: %+v", conn)
	}

	repos, err := svc.Repositories(t.Context(), owner, gitprovider.GitLab, "", 10)
	if err != nil || len(repos) != 1 || repos[0].CloneURL != "https://gitlab.corp.example/platform/core.git" {
		t.Fatalf("custom-host Repositories = (%+v, %v)", repos, err)
	}

	remote := "https://gitlab.corp.example/platform/core.git"
	if !svc.HasConnectionForRemote(t.Context(), owner, remote) {
		t.Fatal("expected HasConnectionForRemote=true for self-hosted GitLab")
	}
	if _, err := svc.RepositoryAuth(t.Context(), owner, remote); err != nil {
		t.Fatalf("RepositoryAuth on self-hosted GitLab: %v", err)
	}

	reg := secretstore.NewRegistry(svc.SecretSource())
	bundle, err := reg.Resolve(t.Context(), secretstore.ResolveRequest{OwnerID: owner, RepositoryURL: remote})
	if err != nil {
		t.Fatal(err)
	}
	if env := bundle.Env(); env["GITLAB_TOKEN"] != gitlabToken || env["GL_TOKEN"] != gitlabToken {
		t.Fatalf("unexpected self-hosted GitLab secrets: %v", env)
	}
	gitAuth, err := svc.SandboxGitAuth(t.Context(), owner, remote)
	if err != nil || gitAuth == nil || gitAuth.Username != "oauth2" || gitAuth.TokenEnv != "GITLAB_TOKEN" {
		t.Fatalf("SandboxGitAuth = (%+v, %v)", gitAuth, err)
	}
	name, email := svc.GitIdentity(t.Context(), owner, remote)
	if name != "alice" || email != "alice@users.noreply.gitlab.corp.example" {
		t.Fatalf("GitIdentity = (%q, %q)", name, email)
	}
	inst, ok := svc.PRInstructions(t.Context(), owner, remote, 0, "main", "mobius/session/s1", false)
	if !ok || !strings.Contains(inst, "https://gitlab.corp.example/api/v4/projects/platform%2Fcore/merge_requests") {
		t.Fatalf("PRInstructions = (%t, %q)", ok, inst)
	}
}
