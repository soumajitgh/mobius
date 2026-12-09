package llm

import (
	"context"
	"slices"

	"github.com/google/uuid"
)

// ConnectionModels returns model IDs only. Credentials stay in the service.
func (s *Service) ConnectionModels(ctx context.Context, owner uuid.UUID, id string) (string, []string, error) {
	c, err := s.store.GetConnection(ctx, owner, id)
	if err != nil {
		return "", nil, err
	}
	provider := c.Metadata.Provider
	var models []string
	if !c.Metadata.Disabled {
		if catalog, ok := s.validator.(interface {
			ListConnectionModels(context.Context, Connection) ([]string, error)
		}); ok {
			models, err = catalog.ListConnectionModels(ctx, c)
		} else if s.validator != nil && c.Metadata.AuthType == AuthAPIKey {
			models, err = s.validator.ValidateAPIKey(ctx, provider, c.APIKey)
		}
	}
	profiles, listErr := s.store.ListProfiles(ctx, owner)
	if listErr != nil {
		return "", nil, listErr
	}
	for _, p := range profiles {
		if p.ConnectionID == id {
			models = append(models, p.Model)
		}
	}
	if provider == ProviderChatGPT && !c.Metadata.NeedsSignIn {
		models = append(models, "gpt-5.4", "gpt-5.5")
	}
	models = slices.DeleteFunc(models, func(id string) bool { return !ValidModelID(id) })
	slices.Sort(models)
	return provider, slices.Compact(models), err
}
