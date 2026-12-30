package secretstore_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
)

func TestRegistryMultiSourcePrecedenceAndRedaction(t *testing.T) {
	owner := uuid.New()

	baseSource := secretstore.SourceFunc(func(_ context.Context, _ secretstore.ResolveRequest) ([]secretstore.ResolvedSecret, error) {
		return []secretstore.ResolvedSecret{
			{Name: "GITHUB_TOKEN", Value: "ghp_old_token_1111", Origin: "user", Redact: true},
			{Name: "NPM_TOKEN", Value: "npm_token_2222", Origin: "user", Redact: true},
			{Name: "PUBLIC_FLAG", Value: "enabled_flag", Origin: "user", Redact: false},
		}, nil
	})
	gitProviderSource := secretstore.SourceFunc(func(_ context.Context, _ secretstore.ResolveRequest) ([]secretstore.ResolvedSecret, error) {
		return []secretstore.ResolvedSecret{
			{Name: "GITHUB_TOKEN", Value: "ghp_live_token_9999", Origin: "gitprovider", Redact: true},
			{Name: "GH_TOKEN", Value: "ghp_live_token_9999", Origin: "gitprovider", Redact: true},
		}, nil
	})

	reg := secretstore.NewRegistry(nil, baseSource, gitProviderSource)
	bundle, err := reg.Resolve(t.Context(), secretstore.ResolveRequest{
		OwnerID:       owner,
		ProjectID:     "proj-1",
		SessionID:     "sess-1",
		RepositoryURL: "https://github.com/acme/repo.git",
	})
	if err != nil {
		t.Fatal(err)
	}

	if bundle.Len() != 4 {
		t.Fatalf("bundle.Len() = %d, want 4", bundle.Len())
	}
	gh, ok := bundle.Get("GITHUB_TOKEN")
	if !ok || gh.Value != "ghp_live_token_9999" || gh.Origin != "gitprovider" {
		t.Fatalf("unexpected GITHUB_TOKEN: %+v, ok=%v", gh, ok)
	}
	if strings.Contains(fmt.Sprint(gh), gh.Value) || strings.Contains(fmt.Sprintf("%#v", gh), gh.Value) {
		t.Fatalf("ResolvedSecret leaked plaintext: %s", gh.String())
	}

	// Mutating Env() must not affect the bundle.
	env := bundle.Env()
	env["NPM_TOKEN"] = "tampered"
	if got, _ := bundle.Get("NPM_TOKEN"); got.Value != "npm_token_2222" {
		t.Fatal("mutating Env() map mutated Bundle")
	}

	// Redactor masks active secrets, overridden secrets, and extra runtime keys,
	// while leaving non-redactable values untouched.
	redactor := bundle.Redactor("sk-model-extra-key-5555")
	out := redactor.Mask("live=ghp_live_token_9999 old=ghp_old_token_1111 npm=npm_token_2222 model=sk-model-extra-key-5555 flag=enabled_flag")
	want := "live=[REDACTED] old=[REDACTED] npm=[REDACTED] model=[REDACTED] flag=enabled_flag"
	if out != want {
		t.Fatalf("Mask() =\n  %q\nwant:\n  %q", out, want)
	}
}

func TestRegistryRejectsReservedAndInvalidSecrets(t *testing.T) {
	owner := uuid.New()

	reservedSrc := secretstore.SourceFunc(func(_ context.Context, _ secretstore.ResolveRequest) ([]secretstore.ResolvedSecret, error) {
		return []secretstore.ResolvedSecret{
			{Name: "LD_PRELOAD", Value: "/evil.so", Origin: "bad", Redact: true},
		}, nil
	})
	if _, err := secretstore.NewRegistry(reservedSrc).Resolve(t.Context(), secretstore.ResolveRequest{OwnerID: owner}); !errors.Is(err, secretstore.ErrReservedName) {
		t.Fatalf("expected ErrReservedName, got %v", err)
	}

	invalidValSrc := secretstore.SourceFunc(func(_ context.Context, _ secretstore.ResolveRequest) ([]secretstore.ResolvedSecret, error) {
		return []secretstore.ResolvedSecret{
			{Name: "VALID_NAME", Value: "", Origin: "bad", Redact: true},
		}, nil
	})
	if _, err := secretstore.NewRegistry(invalidValSrc).Resolve(t.Context(), secretstore.ResolveRequest{OwnerID: owner}); !errors.Is(err, secretstore.ErrInvalidValue) {
		t.Fatalf("expected ErrInvalidValue, got %v", err)
	}

	if _, err := secretstore.NewRegistry().Resolve(t.Context(), secretstore.ResolveRequest{}); !errors.Is(err, secretstore.ErrInvalidOwner) {
		t.Fatalf("expected ErrInvalidOwner, got %v", err)
	}
}

func TestNilBundleSafety(t *testing.T) {
	var b *secretstore.Bundle
	if b.Len() != 0 || b.Env() != nil || b.Secrets() != nil || b.Values() != nil {
		t.Fatal("nil bundle methods should return zero values")
	}
	if _, ok := b.Get("ANY"); ok {
		t.Fatal("nil bundle Get should return false")
	}
	if !b.Redactor().Empty() {
		t.Fatal("nil bundle Redactor() with no extras should be empty")
	}
}
