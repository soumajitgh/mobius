package filestore

import (
	"bytes"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
)

func TestModelCatalogFallback(t *testing.T) {
	ctx := t.Context()
	owner := uuid.New()
	store := testStore(t, filepath.Join(t.TempDir(), "credentials", "providers.json"), bytes.Repeat([]byte{43}, 32))
	validator := providerCatalogValidator{models: map[string][]string{"openai": {"gpt-4o"}}}
	service := llm.NewService(store, validator, nil)
	if _, err := service.SaveAPIKey(ctx, owner, llm.APIKeyInput{ID: "c-openai", Name: "OpenAI", Provider: "openai", Key: "test-key"}); err != nil {
		t.Fatal(err)
	}

	// Simulate a cold start with saved presets but no cached discovery result.
	validator.reject = map[string]error{"openai": llm.ErrProviderUnavailable}
	service = llm.NewService(store, validator, nil)
	items, err := service.ModelCatalog(ctx, owner, "openai", "c-openai")
	if err != nil || len(items) != 1 || items[0].Model != "gpt-4o" {
		t.Fatalf("discovery failed, expected saved preset, got %v, %v", items, err)
	}
	validator.reject = nil
	validator.models["openai"] = []string{}
	service = llm.NewService(store, validator, nil)
	items, err = service.ModelCatalog(ctx, owner, "openai", "c-openai")
	if err != nil || len(items) != 0 {
		t.Fatalf("provider confirmed empty catalog, got %v, %v", items, err)
	}
}
