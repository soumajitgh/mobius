package gitprovider_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
)

type fakeGitLab struct{}

func (fakeGitLab) Kind() gitprovider.Kind { return "gitlab" }
func (fakeGitLab) Name() string           { return "GitLab" }
func (fakeGitLab) Host() string           { return "gitlab.com" }
func (fakeGitLab) ParseRepository(u *url.URL) (gitprovider.Repository, error) {
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 2 {
		return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
	}
	name := strings.TrimSuffix(parts[len(parts)-1], ".git")
	return gitprovider.Repository{Owner: strings.Join(parts[:len(parts)-1], "/"), Name: name}, nil
}
func (fakeGitLab) Verify(_ context.Context, tok string) (gitprovider.Account, error) {
	if tok != "glpat_valid_token_9999" {
		return gitprovider.Account{}, gitprovider.ErrRejected
	}
	return gitprovider.Account{Login: "gluser", Scopes: []string{"api"}}, nil
}
func (fakeGitLab) Repository(context.Context, string, gitprovider.Repository) (gitprovider.RepositoryInfo, error) {
	return gitprovider.RepositoryInfo{DefaultBranch: "main", Private: true, CanPush: true}, nil
}
func (fakeGitLab) AuthHeader(tok string) string { return "Authorization: Bearer " + tok }
func (fakeGitLab) SandboxSecrets(tok string) []secretstore.ResolvedSecret {
	return []secretstore.ResolvedSecret{
		{Name: "GITLAB_TOKEN", Value: tok, Origin: "gitprovider", Redact: true},
		{Name: "GL_TOKEN", Value: tok, Origin: "gitprovider", Redact: true},
	}
}
func (fakeGitLab) GitAuth() gitprovider.GitAuthSpec {
	return gitprovider.GitAuthSpec{Username: "oauth2", TokenEnv: "GITLAB_TOKEN"}
}
func (fakeGitLab) GitIdentity(login string) (string, string) {
	return login, login + "@users.noreply.gitlab.com"
}

func TestSecretSourceAndGitIdentity(t *testing.T) {
	db, owner := openDB(t)
	svc, err := gitprovider.New(db, secret(7), gitprovider.NewRegistry(fakeGitHub(t), fakeGitLab{}))
	if err != nil {
		t.Fatal(err)
	}

	reg := secretstore.NewRegistry(svc.SecretSource())

	// Before connecting any provider, SecretSource resolves nothing without error.
	bundle, err := reg.Resolve(t.Context(), secretstore.ResolveRequest{
		OwnerID:       owner,
		RepositoryURL: "https://github.com/octocat/private.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Len() != 0 {
		t.Fatalf("expected 0 secrets before connect, got %d", bundle.Len())
	}
	if svc.HasConnectionForRemote(t.Context(), owner, "") {
		t.Fatal("expected HasConnectionForRemote=false before connect")
	}

	// Connect GitHub token.
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, token); err != nil {
		t.Fatal(err)
	}
	if def, err := svc.DefaultProvider(t.Context(), owner); err != nil || def != gitprovider.GitHub {
		t.Fatalf("DefaultProvider after GitHub connect = (%q, %v), want github", def, err)
	}

	// Matching GitHub remote resolves GITHUB_TOKEN, GH_TOKEN, and GitHub GitAuth.
	bundle, err = reg.Resolve(t.Context(), secretstore.ResolveRequest{
		OwnerID:       owner,
		RepositoryURL: "https://github.com/octocat/private.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	env := bundle.Env()
	if env["GITHUB_TOKEN"] != token || env["GH_TOKEN"] != token {
		t.Fatalf("unexpected resolved env: %v", env)
	}
	auth, err := svc.SandboxGitAuth(t.Context(), owner, "https://github.com/octocat/private.git")
	if err != nil || auth == nil || auth.Username != "x-access-token" || auth.TokenEnv != "GITHUB_TOKEN" {
		t.Fatalf("SandboxGitAuth(github) = (%+v, %v)", auth, err)
	}

	// Unconnected GitLab remote resolves nothing.
	other, err := reg.Resolve(t.Context(), secretstore.ResolveRequest{
		OwnerID:       owner,
		RepositoryURL: "https://gitlab.com/acme/repo.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	if other.Len() != 0 {
		t.Fatalf("expected 0 secrets for unconnected GitLab host, got %d", other.Len())
	}
	if svc.HasConnectionForRemote(t.Context(), owner, "https://gitlab.com/acme/repo.git") {
		t.Fatal("expected HasConnectionForRemote=false for unconnected GitLab")
	}

	// Connect second provider (GitLab) and switch default provider to GitLab.
	const glToken = "glpat_valid_token_9999"
	gl, err := svc.Connect(t.Context(), owner, "gitlab", glToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetDefaultConnection(t.Context(), owner, gl.ID); err != nil {
		t.Fatal(err)
	}
	if def, err := svc.DefaultProvider(t.Context(), owner); err != nil || def != "gitlab" {
		t.Fatalf("DefaultProvider after set = (%q, %v), want gitlab", def, err)
	}
	if !svc.HasConnectionForRemote(t.Context(), owner, "https://gitlab.com/acme/sub/repo.git") {
		t.Fatal("expected HasConnectionForRemote=true for connected GitLab")
	}

	// Empty remote resolves the owner's default provider (GitLab).
	defBundle, err := reg.Resolve(t.Context(), secretstore.ResolveRequest{OwnerID: owner})
	if err != nil {
		t.Fatal(err)
	}
	if defBundle.Env()["GITLAB_TOKEN"] != glToken || defBundle.Env()["GL_TOKEN"] != glToken {
		t.Fatalf("default provider secrets = %v", defBundle.Env())
	}
	glAuth, err := svc.SandboxGitAuth(t.Context(), owner, "https://gitlab.com/acme/sub/repo.git")
	if err != nil || glAuth == nil || glAuth.Username != "oauth2" || glAuth.TokenEnv != "GITLAB_TOKEN" {
		t.Fatalf("SandboxGitAuth(gitlab) = (%+v, %v)", glAuth, err)
	}

	// GitIdentity delegates to each provider's IdentityFormatter.
	if name, email := svc.GitIdentity(t.Context(), owner, "https://github.com/octocat/private.git"); name != "octocat" || email != "octocat@users.noreply.github.com" {
		t.Fatalf("GitHub GitIdentity = (%q, %q)", name, email)
	}
	if name, email := svc.GitIdentity(t.Context(), owner, "https://gitlab.com/acme/repo.git"); name != "gluser" || email != "gluser@users.noreply.gitlab.com" {
		t.Fatalf("GitLab GitIdentity = (%q, %q)", name, email)
	}

	// Disconnecting the default provider falls back to the remaining connected provider.
	if err := svc.Disconnect(t.Context(), owner, "gitlab", gl.ID); err != nil {
		t.Fatal(err)
	}
	if def, err := svc.DefaultProvider(t.Context(), owner); err != nil || def != gitprovider.GitHub {
		t.Fatalf("DefaultProvider after disconnect = (%q, %v), want github", def, err)
	}
}

type multipleGitLab struct{ fakeGitLab }

func (multipleGitLab) Verify(_ context.Context, tok string) (gitprovider.Account, error) {
	if strings.HasPrefix(tok, "glpat_work") {
		return gitprovider.Account{ID: "2", Login: "work"}, nil
	}
	return gitprovider.Account{ID: "1", Login: "private"}, nil
}

func TestPinnedAccountCredentials(t *testing.T) {
	db, owner := openDB(t)
	ctx := t.Context()
	svc, err := gitprovider.New(db, secret(5), gitprovider.NewRegistry(multipleGitLab{}))
	if err != nil {
		t.Fatal(err)
	}
	const remote = "https://gitlab.com/org/test.git"
	personal, err := svc.Connect(ctx, owner, gitprovider.GitLab, "glpat_private_123456")
	if err != nil {
		t.Fatal(err)
	}
	work, err := svc.Connect(ctx, owner, gitprovider.GitLab, "glpat_work_12345678")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.SetDefaultConnection(ctx, owner, personal.ID); err != nil {
		t.Fatal(err)
	}
	pinned := gitprovider.WithConnection(ctx, work.ID)
	rotated := "glpat_work_87654321"
	if err := svc.UpdateConnection(ctx, owner, gitprovider.GitLab, work.ID, nil, &rotated); err != nil {
		t.Fatal(err)
	}
	if name, _ := svc.GitIdentity(pinned, owner, remote); name != "work" {
		t.Fatal(name)
	}
	auth, err := svc.RepositoryAuth(pinned, owner, remote)
	if err != nil || auth == nil || auth.Header != "Authorization: Bearer "+rotated {
		t.Fatalf("incorrect clone credentials: %v", err)
	}
	req := secretstore.ResolveRequest{OwnerID: owner, RepositoryURL: remote}
	secrets, err := svc.SecretSource().Resolve(pinned, req)
	if err != nil || len(secrets) != 2 || secrets[0].Value != rotated {
		t.Fatalf("incorrect sandbox secrets: %v", err)
	}
	if anon, err := svc.SecretSource().Resolve(gitprovider.WithConnection(ctx, ""), req); err != nil || len(anon) != 0 {
		t.Fatal("anonymous session inherited credentials")
	}
	if err := svc.Disconnect(ctx, owner, gitprovider.GitLab, work.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RepositoryAuth(pinned, owner, remote); !errors.Is(err, gitprovider.ErrUnavailableConnection) {
		t.Fatalf("missing connection fell back to default: %v", err)
	}
}
