package gitprovider_test

import (
	"testing"

	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/secretstore"
)

func TestSecretSourceAndGitIdentity(t *testing.T) {
	db, owner := openDB(t)
	svc, err := gitprovider.New(db, secret(7), gitprovider.NewRegistry(fakeGitHub(t)))
	if err != nil {
		t.Fatal(err)
	}

	reg := secretstore.NewRegistry(svc.SecretSource())

	// Before connecting GitHub, SecretSource resolves nothing without error.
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

	// Connect GitHub token.
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, token); err != nil {
		t.Fatal(err)
	}

	// Matching GitHub remote resolves GITHUB_TOKEN and GH_TOKEN.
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

	// Non-GitHub remote resolves nothing.
	other, err := reg.Resolve(t.Context(), secretstore.ResolveRequest{
		OwnerID:       owner,
		RepositoryURL: "https://gitlab.com/acme/repo.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	if other.Len() != 0 {
		t.Fatalf("expected 0 secrets for non-GitHub host, got %d", other.Len())
	}

	// GitIdentity returns the GitHub login and noreply email.
	name, email := svc.GitIdentity(t.Context(), owner, "https://github.com/octocat/private.git")
	if name != "octocat" || email != "octocat@users.noreply.github.com" {
		t.Fatalf("GitIdentity = (%q, %q), want (octocat, octocat@users.noreply.github.com)", name, email)
	}
}
