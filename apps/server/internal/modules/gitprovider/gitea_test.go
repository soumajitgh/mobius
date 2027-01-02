package gitprovider_test

import (
	"encoding/base64"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/gitea"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
)

const giteaToken = "gitea_tok_example1234567890"

func TestNormalizeHost(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"  ", ""},
		{"gitlab.example.com", "gitlab.example.com"},
		{"HTTPS://Git.Example.COM/", "git.example.com"},
		{"https://gitea.example.com:443", "gitea.example.com"},
		{"gitea.example.com:8443", "gitea.example.com:8443"},
		{"https://192.168.1.10:3000", "192.168.1.10:3000"},
	}
	for _, tc := range valid {
		got, err := gitprovider.NormalizeHost(tc.in)
		if err != nil || got != tc.want {
			t.Fatalf("NormalizeHost(%q) = (%q, %v), want (%q, nil)", tc.in, got, err, tc.want)
		}
	}

	invalid := []string{
		"http://git.example.com",
		"https://user:pass@git.example.com",
		"https://git.example.com/subpath",
		"https://git.example.com?a=1",
		"git.example.com/repo",
		"bad host",
		"git..example.com",
		"git.example.com:99999",
	}
	for _, in := range invalid {
		if got, err := gitprovider.NormalizeHost(in); !errors.Is(err, gitprovider.ErrInvalidHost) {
			t.Fatalf("NormalizeHost(%q) = (%q, %v), want ErrInvalidHost", in, got, err)
		}
	}
}

func TestGiteaVerifyRepositoriesAndPullRequests(t *testing.T) {
	var listCalls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token "+giteaToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user":
			w.Header().Set("X-OAuth-Scopes", "write:repository, read:user")
			_, _ = w.Write([]byte(`{"login":"bob","username":"bob"}`))
		case "/user/repos":
			listCalls.Add(1)
			// Return older repo first to verify local sorting by updated_at desc.
			_, _ = w.Write([]byte(`[
				{"name":"older","owner":{"login":"bob"},"description":"Old repo","default_branch":"main","private":false,"archived":false,"fork":true,"updated_at":"2026-12-01T10:00:00Z"},
				{"name":"app","owner":{"login":"acme"},"description":"Main app","default_branch":"main","private":true,"archived":false,"fork":false,"updated_at":"2026-12-12T10:00:00Z"}
			]`))
		case "/repos/acme/app":
			_, _ = w.Write([]byte(`{"default_branch":"main","private":true,"permissions":{"pull":true,"push":true}}`))
		case "/repos/acme/secret":
			_, _ = w.Write([]byte(`{"default_branch":"main","private":true,"permissions":{"pull":false,"push":false}}`))
		case "/repos/acme/app/pulls":
			_, _ = w.Write([]byte(`[
				{"number":21,"html_url":"https://gitea.com/acme/app/pulls/21","title":"Open PR","state":"open","draft":false,"merged":false,"base":{"ref":"main"},"head":{"ref":"mobius/session/open1"}},
				{"number":22,"html_url":"https://gitea.com/acme/app/pulls/22","title":"WIP: Draft PR","state":"open","draft":true,"merged":false,"base":{"ref":"main"},"head":{"ref":"mobius/session/draft1"}},
				{"number":23,"html_url":"https://gitea.com/acme/app/pulls/23","title":"Merged PR","state":"closed","draft":false,"merged":true,"merged_at":"2026-12-12T00:00:00Z","base":{"ref":"main"},"head":{"ref":"mobius/session/merged1"}},
				{"number":24,"html_url":"https://gitea.com/acme/app/pulls/24","title":"Closed PR","state":"closed","draft":false,"merged":false,"base":{"ref":"main"},"head":{"ref":"mobius/session/closed1"}}
			]`))
		case "/repos/acme/app/pulls/23":
			_, _ = w.Write([]byte(`{"number":23,"html_url":"https://gitea.com/acme/app/pulls/23","title":"Merged PR","state":"closed","draft":false,"merged":true,"merged_at":"2026-12-12T00:00:00Z","base":{"ref":"main"},"head":{"ref":"mobius/session/merged1"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	gt := gitea.New(srv.Client())
	gt.APIBase = srv.URL

	db, owner := openDB(t)
	svc, err := gitprovider.New(db, secret(13), gitprovider.NewRegistry(gt))
	if err != nil {
		t.Fatal(err)
	}

	if _, err := svc.Connect(t.Context(), owner, gitprovider.Gitea, "wrong"); !errors.Is(err, gitprovider.ErrRejected) {
		t.Fatalf("bad token err = %v, want ErrRejected", err)
	}

	conn, err := svc.Connect(t.Context(), owner, gitprovider.Gitea, giteaToken)
	if err != nil {
		t.Fatalf("Connect Gitea: %v", err)
	}
	if conn.Login != "bob" || conn.Host != "gitea.com" || len(conn.Scopes) != 2 {
		t.Fatalf("unexpected Gitea connection: %+v", conn)
	}

	// Repositories are sorted most recently updated first and cached.
	repos, err := svc.Repositories(t.Context(), owner, gitprovider.Gitea, "", 10)
	if err != nil || len(repos) != 2 {
		t.Fatalf("Repositories = (%+v, %v)", repos, err)
	}
	if repos[0].String() != "acme/app" || !repos[0].Private || repos[0].CloneURL != "https://gitea.com/acme/app.git" {
		t.Fatalf("unexpected first repo (want acme/app sorted first): %+v", repos[0])
	}
	if repos[1].String() != "bob/older" || !repos[1].Fork {
		t.Fatalf("unexpected second repo: %+v", repos[1])
	}
	if _, err := svc.Repositories(t.Context(), owner, gitprovider.Gitea, "app", 10); err != nil {
		t.Fatal(err)
	}
	if listCalls.Load() != 1 {
		t.Fatalf("expected cached listing (1 call), got %d", listCalls.Load())
	}

	// RepositoryAuth uses Basic x-access-token:<token>.
	remote := "https://gitea.com/acme/app.git"
	auth, err := svc.RepositoryAuth(t.Context(), owner, remote)
	if err != nil || auth == nil {
		t.Fatalf("RepositoryAuth = (%+v, %v)", auth, err)
	}
	wantHeader := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+giteaToken))
	if auth.Header != wantHeader {
		t.Fatalf("AuthHeader = %q, want %q", auth.Header, wantHeader)
	}
	if _, err := svc.RepositoryAuth(t.Context(), owner, "https://gitea.com/acme/secret.git"); !errors.Is(err, gitprovider.ErrRepositoryAccess) {
		t.Fatalf("unreadable private repo err = %v, want ErrRepositoryAccess", err)
	}

	// Pull requests by branch and number.
	cases := []struct {
		branch    string
		wantNum   int
		wantState string
		wantDraft bool
		wantNil   bool
	}{
		{"mobius/session/open1", 21, gitprovider.PRStateOpen, false, false},
		{"mobius/session/draft1", 22, gitprovider.PRStateDraft, true, false},
		{"mobius/session/merged1", 23, gitprovider.PRStateMerged, false, false},
		{"mobius/session/closed1", 24, gitprovider.PRStateClosed, false, false},
		{"mobius/session/none", 0, "", false, true},
	}
	for _, tc := range cases {
		pr, err := svc.PullRequestByBranch(t.Context(), owner, remote, tc.branch)
		if err != nil {
			t.Fatalf("PullRequestByBranch(%s): %v", tc.branch, err)
		}
		if tc.wantNil {
			if pr != nil {
				t.Fatalf("expected nil PR, got %+v", pr)
			}
			continue
		}
		if pr == nil || pr.Number != tc.wantNum || pr.State != tc.wantState || pr.Draft != tc.wantDraft {
			t.Fatalf("PullRequestByBranch(%s) = %+v, want num=%d state=%s draft=%t", tc.branch, pr, tc.wantNum, tc.wantState, tc.wantDraft)
		}
	}
	pr, err := svc.PullRequest(t.Context(), owner, remote, 23)
	if err != nil || pr == nil || pr.State != gitprovider.PRStateMerged {
		t.Fatalf("PullRequest(23) = (%+v, %v)", pr, err)
	}

	inst, ok := svc.PRInstructions(t.Context(), owner, remote, 0, "main", "mobius/session/xyz", true)
	if !ok || !strings.Contains(inst, "https://gitea.com/api/v1/repos/acme/app/pulls") || !strings.Contains(inst, "GITEA_TOKEN") || !strings.Contains(inst, "WIP: ") {
		t.Fatalf("unexpected Gitea create PRInstructions: ok=%t %q", ok, inst)
	}
	updateInst, ok := svc.PRInstructions(t.Context(), owner, remote, 21, "main", "mobius/session/xyz", false)
	if !ok || !strings.Contains(updateInst, "PATCH https://gitea.com/api/v1/repos/acme/app/pulls/21") {
		t.Fatalf("unexpected Gitea update PRInstructions: ok=%t %q", ok, updateInst)
	}
}

func TestGiteaSelfHostedAndEnvironmentSync(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "token "+giteaToken {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/api/v1/user":
			_, _ = w.Write([]byte(`{"username":"forgeuser"}`))
		case "/api/v1/user/repos":
			_, _ = w.Write([]byte(`[{"name":"infra","owner":{"username":"ops"},"default_branch":"main","private":true,"updated_at":"2026-12-10T00:00:00Z"}]`))
		case "/api/v1/repos/ops/infra":
			_, _ = w.Write([]byte(`{"default_branch":"main","private":true,"permissions":{"pull":true,"push":true}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	target, _ := url.Parse(srv.URL)
	client := srv.Client()
	client.Transport = hostRewriteTransport{
		wantHost: "git.company.example:8443",
		target:   target,
		base:     client.Transport,
	}

	envLookup := func(key string) (string, bool) {
		switch key {
		case "MOBIUS_SERVER_GITEA_TOKEN":
			return giteaToken, true
		case "MOBIUS_SERVER_GITEA_HOST":
			return "https://git.company.example:8443/", true
		default:
			return "", false
		}
	}
	tokens, err := gitprovider.LoadEnvironmentTokens(envLookup)
	if err != nil || tokens[gitprovider.Gitea] != giteaToken {
		t.Fatalf("LoadEnvironmentTokens = (%v, %v)", tokens, err)
	}
	hosts, err := gitprovider.LoadEnvironmentHosts(envLookup)
	if err != nil || hosts[gitprovider.Gitea] != "git.company.example:8443" {
		t.Fatalf("LoadEnvironmentHosts = (%v, %v)", hosts, err)
	}

	db, owner := openDB(t)
	svc, err := gitprovider.New(db, secret(14), gitprovider.NewRegistry(gitea.New(client)))
	if err != nil {
		t.Fatal(err)
	}

	synced, err := svc.SyncEnvironmentWithHosts(t.Context(), owner, tokens, hosts)
	if err != nil || len(synced) != 1 {
		t.Fatalf("SyncEnvironmentWithHosts = (%+v, %v)", synced, err)
	}
	if synced[0].Host != "git.company.example:8443" || synced[0].Login != "forgeuser" || !synced[0].Managed {
		t.Fatalf("unexpected synced connection: %+v", synced[0])
	}

	remote := "https://git.company.example:8443/ops/infra.git"
	if !svc.HasConnectionForRemote(t.Context(), owner, remote) {
		t.Fatal("expected HasConnectionForRemote=true for self-hosted Gitea")
	}
	repos, err := svc.Repositories(t.Context(), owner, gitprovider.Gitea, "", 10)
	if err != nil || len(repos) != 1 || repos[0].CloneURL != remote {
		t.Fatalf("custom-host Gitea Repositories = (%+v, %v)", repos, err)
	}
	reg := secretstore.NewRegistry(svc.SecretSource())
	bundle, err := reg.Resolve(t.Context(), secretstore.ResolveRequest{OwnerID: owner, RepositoryURL: remote})
	if err != nil {
		t.Fatal(err)
	}
	if env := bundle.Env(); env["GITEA_TOKEN"] != giteaToken {
		t.Fatalf("unexpected Gitea secrets: %v", env)
	}
	gitAuth, err := svc.SandboxGitAuth(t.Context(), owner, remote)
	if err != nil || gitAuth == nil || gitAuth.Username != "x-access-token" || gitAuth.TokenEnv != "GITEA_TOKEN" {
		t.Fatalf("SandboxGitAuth = (%+v, %v)", gitAuth, err)
	}
	name, email := svc.GitIdentity(t.Context(), owner, remote)
	if name != "forgeuser" || email != "forgeuser@noreply.git.company.example" {
		t.Fatalf("GitIdentity = (%q, %q)", name, email)
	}
}
