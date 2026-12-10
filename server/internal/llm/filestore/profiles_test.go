package filestore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
)

type testValidator struct{}

func (testValidator) ValidateAPIKey(context.Context, string, string) ([]string, error) {
	return nil, nil
}

func TestProfilesResolveCurrentConnection(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "credentials", "providers.json")
	key := bytes.Repeat([]byte{42}, 32)
	owner, other := uuid.New(), uuid.New()
	service := llm.NewService(testStore(t, path, key), testValidator{}, nil)
	saveKey := func(provider, key string) error {
		_, err := service.SaveAPIKey(ctx, owner, llm.APIKeyInput{ID: "shared", Provider: provider, Key: key})
		return err
	}
	if err := saveKey("openai", "test-key-original"); err != nil {
		t.Fatal(err)
	}
	temperature := 0.25
	profile := llm.Profile{
		ID: "planner", Name: "Planner", ConnectionID: "shared", Model: "gpt-example",
		Temperature: &temperature, MaxOutputTokens: 1000,
	}
	if err := service.SaveProfile(ctx, other, profile); !errors.Is(err, llm.ErrNotFound) {
		t.Fatal("profile could link to another owner's connection", err)
	}
	if err := service.SaveProfile(ctx, owner, profile); err != nil {
		t.Fatal(err)
	}
	reviewer := llm.Profile{ID: "reviewer", Name: "Reviewer", ConnectionID: "shared", Model: "gpt-example-review"}
	if err := service.SaveProfile(ctx, owner, reviewer); err != nil {
		t.Fatal(err)
	}
	if items, err := service.ListProfiles(ctx, other); err != nil || len(items) != 0 {
		t.Fatal("profile list crossed the owner boundary", err)
	}
	if _, err := service.ResolveProfile(ctx, other, profile.ID); !errors.Is(err, llm.ErrNotFound) {
		t.Fatal("profile resolver crossed the owner boundary", err)
	}
	if err := service.DeleteConnection(ctx, owner, "shared"); !errors.Is(err, llm.ErrConnectionInUse) {
		t.Fatal("could delete a connection linked by profiles", err)
	}
	if err := saveKey("anthropic", "test-key-wrong-provider"); !errors.Is(err, llm.ErrConnectionInUse) {
		t.Fatal("could change the provider of a linked connection", err)
	}
	if err := saveKey("openai", "test-key-replacement"); err != nil {
		t.Fatal(err)
	}
	reopened := llm.NewService(testStore(t, path, key), testValidator{}, nil)
	items, err := reopened.ListProfiles(ctx, owner)
	if err != nil || len(items) != 2 || items[0].ID != profile.ID || items[1].ID != reviewer.ID {
		t.Fatal("profiles did not survive reopening", err)
	}
	planner, err := reopened.GetProfile(ctx, owner, profile.ID)
	if err != nil || planner.Temperature == nil || *planner.Temperature != temperature || planner.MaxOutputTokens != 1000 {
		t.Fatal("model settings did not round-trip", err)
	}
	for _, expected := range []llm.Profile{profile, reviewer} {
		var runtime llm.ProfileResolver = reopened
		resolved, err := runtime.ResolveProfile(ctx, owner, expected.ID)
		if err != nil || resolved.Profile.Model != expected.Model || resolved.Connection.APIKey != "test-key-replacement" {
			t.Fatal("runtime did not receive the profile model and rotated key", err)
		}
		data, err := json.Marshal(resolved)
		if err != nil || bytes.Contains(data, []byte("test-key-replacement")) {
			t.Fatal("credential appeared in serialized profile", err)
		}
		if err := reopened.DeleteProfile(ctx, owner, expected.ID); err != nil {
			t.Fatal(err)
		}
	}
	if err := reopened.DeleteConnection(ctx, owner, "shared"); err != nil {
		t.Fatal(err)
	}
}

func TestProfileWriteUpgradesCredentialOnlyFile(t *testing.T) {
	ctx := t.Context()
	dir := filepath.Join(t.TempDir(), "credentials")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "providers.json")
	key := bytes.Repeat([]byte{42}, 32)
	owner := uuid.MustParse("1c946581-3c58-4780-aa04-1f6adee00a56")
	s := testStore(t, path, key)
	legacy := []byte(`{"1c946581-3c58-4780-aa04-1f6adee00a56":{"shared":{"provider":"openai","auth_type":"api_key","api_key":"test-key-legacy"}}}`)
	original, err := json.Marshal(envelope{
		Version: 1, Sealed: s.aead.Seal(nil, nil, legacy, []byte("mobius/agentcreds/providers/v1")),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, original) {
		t.Fatal("opening the existing file changed its contents", err)
	}
	profile := llm.Profile{ID: "legacy-profile", Name: "Legacy profile", ConnectionID: "shared", Model: "gpt-example"}
	if err := s.SaveProfile(ctx, owner, profile); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(path)
	var encoded envelope
	if err != nil || json.Unmarshal(updated, &encoded) != nil || encoded.Version != catalogVersion {
		t.Fatal("profile write did not upgrade the catalog", err)
	}
	next := bytes.Repeat([]byte{85}, 32)
	if err := s.Rekey(ctx, next); err != nil {
		t.Fatal(err)
	}
	reopened := testStore(t, path, next)
	got, err := reopened.ResolveProfile(ctx, owner, profile.ID)
	if err != nil || got.Profile != profile || got.Connection.APIKey != "test-key-legacy" {
		t.Fatal("profile or legacy credential did not survive the upgrade and rekey", err)
	}
}

func TestConcurrentProfileSaveAndConnectionDelete(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "credentials", "providers.json")
	key := bytes.Repeat([]byte{42}, 32)
	owner := uuid.New()
	first := llm.NewService(testStore(t, path, key), testValidator{}, nil)
	second := llm.NewService(testStore(t, path, key), testValidator{}, nil)
	if _, err := first.SaveAPIKey(ctx, owner, llm.APIKeyInput{ID: "shared", Provider: "openai", Key: "test-key"}); err != nil {
		t.Fatal(err)
	}
	profile := llm.Profile{ID: "planner", Name: "Planner", ConnectionID: "shared", Model: "gpt-example"}
	saved, deleted := make(chan error, 1), make(chan error, 1)
	go func() { saved <- first.SaveProfile(ctx, owner, profile) }()
	go func() { deleted <- second.DeleteConnection(ctx, owner, profile.ConnectionID) }()
	saveErr, deleteErr := <-saved, <-deleted
	switch {
	case saveErr == nil && errors.Is(deleteErr, llm.ErrConnectionInUse):
		if _, err := first.ResolveProfile(ctx, owner, profile.ID); err != nil {
			t.Fatal("saved profile has no live connection", err)
		}
	case errors.Is(saveErr, llm.ErrNotFound) && deleteErr == nil:
		if _, err := first.GetProfile(ctx, owner, profile.ID); !errors.Is(err, llm.ErrNotFound) {
			t.Fatal("profile was saved after its connection was deleted", err)
		}
	default:
		t.Fatalf("unexpected concurrent results: save %v, delete %v", saveErr, deleteErr)
	}
}

type catalogValidator []string

func (v catalogValidator) ValidateAPIKey(context.Context, string, string) ([]string, error) {
	return v, nil
}

func TestStarterProfilesCreatedOnce(t *testing.T) {
	ctx := t.Context()
	owner := uuid.New()
	service := llm.NewService(testStore(t, filepath.Join(t.TempDir(), "credentials", "providers.json"), bytes.Repeat([]byte{42}, 32)), catalogValidator{"gpt-5-mini", "gpt-5.4-mini", "gpt-5-nano", "unrelated-model"}, nil)
	input := llm.APIKeyInput{ID: "team", Provider: "openai", Key: "test-key"}
	results := make(chan int, 2)
	for range 2 {
		go func() {
			result, err := service.SaveAPIKey(ctx, owner, input)
			if err != nil {
				t.Error(err)
			}
			results <- result.CreatedProfiles
		}()
	}
	if total := <-results + <-results; total != 2 {
		t.Fatalf("created %d profiles", total)
	}
	list, err := service.ListProfiles(ctx, owner)
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	for _, p := range list {
		switch p.Name {
		case "Balanced":
			if p.Model != "gpt-5.4-mini" {
				t.Fatal(p)
			}
			p.Name = "My model"
			if err := service.UpdateProfile(ctx, owner, p); err != nil {
				t.Fatal(err)
			}
		case "Fast":
			if p.Model != "gpt-5-nano" {
				t.Fatal(p)
			}
			if err := service.DeleteProfile(ctx, owner, p.ID); err != nil {
				t.Fatal(err)
			}
		default:
			t.Fatal(p)
		}
	}
	input.Replace = true
	input.Key = "rotated-key"
	result, err := service.SaveAPIKey(ctx, owner, input)
	if err != nil || result.CreatedProfiles != 0 {
		t.Fatal(result, err)
	}
	list, err = service.ListProfiles(ctx, owner)
	if err != nil || len(list) != 1 || list[0].Name != "My model" {
		t.Fatal(list, err)
	}
}

func TestDefaultProfileLifecycle(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "credentials", "providers.json")
	service := llm.NewService(testStore(t, path, bytes.Repeat([]byte{42}, 32)), testValidator{}, nil)
	owner, other := uuid.New(), uuid.New()

	if def, err := service.DefaultProfile(ctx, owner); err != nil || def != "" {
		t.Fatalf("empty default = %q, %v", def, err)
	}
	if _, err := service.SaveAPIKey(ctx, owner, llm.APIKeyInput{ID: "conn", Provider: "openai", Key: "test-key"}); err != nil {
		t.Fatal(err)
	}
	first := llm.Profile{ID: "first", Name: "First", ConnectionID: "conn", Model: "gpt-4.1-mini"}
	second := llm.Profile{ID: "second", Name: "Second", ConnectionID: "conn", Model: "gpt-4.1"}
	if err := service.SaveProfile(ctx, owner, first); err != nil {
		t.Fatal(err)
	}
	// First saved profile becomes the default automatically.
	if def, err := service.DefaultProfile(ctx, owner); err != nil || def != first.ID {
		t.Fatalf("auto default = %q, %v", def, err)
	}
	if err := service.SaveProfile(ctx, owner, second); err != nil {
		t.Fatal(err)
	}
	// Saving another profile does not overwrite the existing default.
	if def, err := service.DefaultProfile(ctx, owner); err != nil || def != first.ID {
		t.Fatalf("default after second save = %q, %v", def, err)
	}
	// Changing default works for the owner and rejects unknown/other-owner IDs.
	if err := service.SetDefaultProfile(ctx, owner, second.ID); err != nil {
		t.Fatal(err)
	}
	if def, err := service.DefaultProfile(ctx, owner); err != nil || def != second.ID {
		t.Fatalf("updated default = %q, %v", def, err)
	}
	if err := service.SetDefaultProfile(ctx, other, second.ID); !errors.Is(err, llm.ErrNotFound) {
		t.Fatalf("cross-owner SetDefaultProfile = %v", err)
	}
	if err := service.SetDefaultProfile(ctx, owner, "missing"); !errors.Is(err, llm.ErrNotFound) {
		t.Fatalf("missing SetDefaultProfile = %v", err)
	}
	// Deleting the default profile clears it.
	if err := service.DeleteProfile(ctx, owner, second.ID); err != nil {
		t.Fatal(err)
	}
	if def, err := service.DefaultProfile(ctx, owner); err != nil || def != "" {
		t.Fatalf("default after delete = %q, %v", def, err)
	}
}
