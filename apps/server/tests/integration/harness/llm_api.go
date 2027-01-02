package harness

import (
	"context"
	"slices"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/filestore"
)

// LLMCatalogs plays the LLM providers' model lists, one per API key, so that two
// connections to one provider can offer different models.
type LLMCatalogs struct {
	mu      sync.Mutex
	models  map[string][]string
	errs    map[string]error
	lookups map[string]int
}

// ScriptLLMCatalogs replaces the fixed model lists of a.LLMValidator. Every key
// is rejected until Set gives it models.
func (a *App) ScriptLLMCatalogs() *LLMCatalogs {
	c := &LLMCatalogs{models: map[string][]string{}, errs: map[string]error{}, lookups: map[string]int{}}
	a.LLMValidator.SetValidateFunc(func(_ context.Context, _, key string) ([]string, error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.lookups[key]++
		if err := c.errs[key]; err != nil {
			return nil, err
		}
		models, ok := c.models[key]
		if !ok {
			return nil, llm.ErrProviderRejected
		}
		return slices.Clone(models), nil
	})
	return c
}

// Set makes key valid and lists models for it. No models is a complete, empty list.
func (c *LLMCatalogs) Set(key string, models ...string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.errs, key)
	c.models[key] = append([]string{}, models...)
}

// Fail makes lookups with key return err.
func (c *LLMCatalogs) Fail(key string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.errs[key] = err
}

// Lookups counts the requests made with key.
func (c *LLMCatalogs) Lookups(key string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lookups[key]
}

// SaveLLMKey validates key and saves it as connection id, as connecting a
// provider does. With replace it changes the key of an existing connection.
func (a *App) SaveLLMKey(t *testing.T, owner uuid.UUID, provider, id, key string, replace bool) llm.ConnectionSaveResult {
	t.Helper()
	res, err := a.LLM.SaveAPIKey(t.Context(), owner, llm.APIKeyInput{
		ID: id, Name: "Connection " + id, Provider: provider, Key: key, Replace: replace,
	})
	if err != nil {
		t.Fatalf("save LLM connection %q: %v", id, err)
	}
	return res
}

// OpenLLMStore opens the server's encrypted LLM store file a second time. Use it
// to check what is on disk, or to save connections that need a browser sign-in.
func (a *App) OpenLLMStore(t *testing.T) *filestore.Store {
	t.Helper()
	store, err := filestore.New(a.DataDir.LLMStorePath(), a.Config.Secret)
	if err != nil {
		t.Fatalf("open LLM store: %v", err)
	}
	return store
}
