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
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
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
		case "gpt-5.4-mini":
			if p.Model != "gpt-5.4-mini" {
				t.Fatal(p)
			}
			p.Name = "My model"
			if err := service.UpdateProfile(ctx, owner, p); err != nil {
				t.Fatal(err)
			}
		case "gpt-5-nano":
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
	// Deleting the default profile reassigns to a remaining profile; deleting the last clears it.
	if err := service.DeleteProfile(ctx, owner, second.ID); err != nil {
		t.Fatal(err)
	}
	if def, err := service.DefaultProfile(ctx, owner); err != nil || def != first.ID {
		t.Fatalf("default after deleting active default = %q, want %q (err=%v)", def, first.ID, err)
	}
	if err := service.DeleteProfile(ctx, owner, first.ID); err != nil {
		t.Fatal(err)
	}
	if def, err := service.DefaultProfile(ctx, owner); err != nil || def != "" {
		t.Fatalf("default after deleting last profile = %q, %v", def, err)
	}

	// Self-healing: existing catalogs with profiles but no default_profiles entry auto-assign one on read.
	if err := service.SaveProfile(ctx, owner, first); err != nil {
		t.Fatal(err)
	}
	store := testStore(t, path, bytes.Repeat([]byte{42}, 32))
	if err := store.locked(ctx, func(dir *os.Root) error {
		all, err := store.read(dir)
		if err != nil {
			return err
		}
		all.DefaultProfiles = nil
		return store.write(dir, all, store.aead)
	}); err != nil {
		t.Fatal(err)
	}
	if def, err := service.DefaultProfile(ctx, owner); err != nil || def != first.ID {
		t.Fatalf("self-healed default = %q, want %q (err=%v)", def, first.ID, err)
	}
}

type providerCatalogValidator struct {
	models map[string][]string
	reject map[string]error
}

func (v providerCatalogValidator) ValidateAPIKey(_ context.Context, provider, _ string) ([]string, error) {
	if err := v.reject[provider]; err != nil {
		return nil, err
	}
	return v.models[provider], nil
}

func (v providerCatalogValidator) ListConnectionModels(_ context.Context, c llm.Connection) ([]string, error) {
	if err := v.reject[c.Metadata.Provider]; err != nil {
		return nil, err
	}
	return v.models[c.Metadata.Provider], nil
}

func TestStarterProfilesAllProvidersAndFallback(t *testing.T) {
	ctx := t.Context()
	owner := uuid.New()
	validator := providerCatalogValidator{
		models: map[string][]string{
			"anthropic":  {"claude-sonnet-4-6", "claude-haiku-4-5-20251001", "claude-opus-4-6"},
			"gemini":     {"gemini-2.5-flash", "gemini-2.5-flash-lite", "gemini-2.5-pro"},
			"openrouter": {"anthropic/claude-sonnet-4.6", "google/gemini-2.5-flash", "anthropic/claude-opus-4.6"},
			"openai":     {"text-embedding-3-large", "gpt-custom-chat-1", "gpt-custom-chat-2"},
		},
	}
	service := llm.NewService(testStore(t, filepath.Join(t.TempDir(), "credentials", "providers.json"), bytes.Repeat([]byte{43}, 32)), validator, nil)

	for _, tc := range []struct {
		id, provider string
		want         []string
	}{
		{"c-anthropic", "anthropic", []string{"claude-sonnet-4-6", "claude-haiku-4-5-20251001", "claude-opus-4-6"}},
		{"c-gemini", "gemini", []string{"gemini-2.5-flash", "gemini-2.5-flash-lite", "gemini-2.5-pro"}},
		{"c-openrouter", "openrouter", []string{"anthropic/claude-sonnet-4.6", "google/gemini-2.5-flash", "anthropic/claude-opus-4.6"}},
		{"c-openai-fallback", "openai", []string{"gpt-custom-chat-1", "gpt-custom-chat-2"}},
	} {
		res, err := service.SaveAPIKey(ctx, owner, llm.APIKeyInput{ID: tc.id, Name: tc.id, Provider: tc.provider, Key: "test-key"})
		if err != nil || res.CreatedProfiles != len(tc.want) {
			t.Fatalf("%s: created %d, want %d (err=%v)", tc.provider, res.CreatedProfiles, len(tc.want), err)
		}
		all, err := service.ListProfiles(ctx, owner)
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]bool{}
		for _, p := range all {
			if p.ConnectionID == tc.id {
				if p.Name != p.Model {
					t.Fatalf("%s: expected model-ID name, got Name=%q Model=%q", tc.provider, p.Name, p.Model)
				}
				got[p.Model] = true
			}
		}
		for _, model := range tc.want {
			if !got[model] {
				t.Fatalf("%s: missing starter profile %q in %v", tc.provider, model, got)
			}
		}
	}
}

func TestEnvironmentKeysAutoSeedValidProvidersOnce(t *testing.T) {
	ctx := t.Context()
	owner := uuid.New()
	store := testStore(t, filepath.Join(t.TempDir(), "credentials", "providers.json"), bytes.Repeat([]byte{44}, 32))
	validator := providerCatalogValidator{
		models: map[string][]string{
			"anthropic":        {"claude-sonnet-4-6", "claude-opus-4-6"},
			"openrouter":       {"anthropic/claude-sonnet-4.6"},
			llm.ProviderOllama: {"llama3.2:latest", "qwen2.5-coder:7b"},
		},
		reject: map[string]error{
			"openai": llm.ErrProviderRejected,
		},
	}
	service := llm.NewService(store, validator, nil)
	desired := []llm.Connection{
		{Metadata: llm.ConnectionMetadata{ID: "env-anthropic", Name: "Anthropic (environment)", Provider: "anthropic", AuthType: llm.AuthAPIKey}, APIKey: "valid-key"},
		{Metadata: llm.ConnectionMetadata{ID: "env-openrouter", Name: "OpenRouter (environment)", Provider: "openrouter", AuthType: llm.AuthAPIKey}, APIKey: "valid-key"},
		{Metadata: llm.ConnectionMetadata{ID: "env-ollama", Name: "Ollama (environment)", Provider: llm.ProviderOllama, AuthType: llm.AuthAPIKey}, APIKey: "valid-key", BaseURL: "http://127.0.0.1:11434"},
		{Metadata: llm.ConnectionMetadata{ID: "env-openai", Name: "OpenAI (environment)", Provider: "openai", AuthType: llm.AuthAPIKey}, APIKey: "bad-key"},
	}
	if err := service.SyncEnvironmentKeys(ctx, owner, desired); err != nil {
		t.Fatal(err)
	}
	list, err := service.ListProfiles(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	byConn := map[string][]string{}
	for _, p := range list {
		if p.Name != p.Model {
			t.Fatalf("expected model-ID name, got %+v", p)
		}
		byConn[p.ConnectionID] = append(byConn[p.ConnectionID], p.Model)
	}
	if len(byConn["env-anthropic"]) != 2 || len(byConn["env-openrouter"]) != 1 || len(byConn["env-ollama"]) != 2 || len(byConn["env-openai"]) != 0 {
		t.Fatalf("unexpected seeded env profiles: %v", byConn)
	}

	// Deleting a seeded profile and syncing again (restart/key rotation) must not recreate it.
	if err := service.DeleteProfile(ctx, owner, list[0].ID); err != nil {
		t.Fatal(err)
	}
	desired[0].APIKey = "rotated-key"
	if err := service.SyncEnvironmentKeys(ctx, owner, desired); err != nil {
		t.Fatal(err)
	}
	after, err := service.ListProfiles(ctx, owner)
	if err != nil || len(after) != len(list)-1 {
		t.Fatalf("restart recreated deleted starter profiles: got %d, want %d (err=%v)", len(after), len(list)-1, err)
	}
}

func TestProviderModelChoices(t *testing.T) {
	ctx, owner := t.Context(), uuid.New()
	store := testStore(t, filepath.Join(t.TempDir(), "credentials", "providers.json"), bytes.Repeat([]byte{42}, 32))
	validator := providerCatalogValidator{models: map[string][]string{"openai": {"gpt-5.4-mini", "gpt-5", "extra", "extra", "text-embedding-3-large", "bad id", "other", "another"}}, reject: map[string]error{}}
	service := llm.NewService(store, validator, nil)
	for _, id := range []string{"team", "personal"} {
		if err := store.SaveConnection(ctx, owner, llm.Connection{Metadata: llm.ConnectionMetadata{ID: id, Provider: "openai", AuthType: llm.AuthAPIKey}, APIKey: "key"}); err != nil {
			t.Fatal(err)
		}
	}
	conns, _ := service.ListConnections(ctx, owner)
	choices, err := service.SessionProfiles(ctx, owner, conns)
	if err != nil || len(choices) != 10 {
		t.Fatal(choices, err)
	}
	if saved, _ := service.ListProfiles(ctx, owner); len(saved) != 0 {
		t.Fatal("listing should not save the whole catalog")
	}
	var extra, mini string
	for _, p := range choices {
		if p.ConnectionID != "team" {
			continue
		}
		if p.Model == "extra" {
			extra = p.ID
		}
		if p.Model == "gpt-5.4-mini" {
			mini = p.ID
		}
	}
	if err := service.SetDefaultProfile(ctx, owner, extra); err != nil {
		t.Fatal(err)
	}
	if id, err := service.WorkflowDefaults().DefaultProfile(ctx, owner); err != nil || id != mini {
		t.Fatal("workflow selection", id, err)
	}
	if err := service.SetModelStar(ctx, owner, mini, true); err != nil {
		t.Fatal(err)
	}
	if err := service.SetModelStar(ctx, uuid.New(), mini, false); !errors.Is(err, llm.ErrNotFound) {
		t.Fatal("cross-owner star", err)
	}
	service = llm.NewService(store, validator, nil)
	validator.reject["openai"] = llm.ErrProviderUnavailable
	if p, err := service.ResolveProfile(ctx, owner, mini); err != nil || !p.Profile.Starred || p.Connection.Metadata.ID != "team" {
		t.Fatal("offline choice", err)
	}
	if err := service.SetModelStar(ctx, owner, mini, false); err != nil {
		t.Fatal(err)
	}
	delete(validator.reject, "openai")
	validator.models["openai"] = []string{"extra"}
	cleared := ""
	service.ClearSessionModel = func(_ context.Context, u uuid.UUID, id string) error {
		if u != owner {
			t.Fatal("owner")
		}
		cleared = id
		return nil
	}
	if err := store.ReplaceConnection(ctx, owner, llm.Connection{Metadata: llm.ConnectionMetadata{ID: "team", Provider: "openai", AuthType: llm.AuthAPIKey}, APIKey: "rotated"}); err != nil {
		t.Fatal(err)
	}
	choices, err = service.SessionProfiles(ctx, owner, conns)
	if err != nil || cleared != mini || len(choices) != 2 || choices[0].ID != extra || choices[1].ConnectionID != "personal" {
		t.Fatal(choices, cleared, err)
	}
	if _, err := service.ResolveProfile(ctx, owner, mini); !errors.Is(err, llm.ErrNotFound) {
		t.Fatal("removed model", err)
	}
}
