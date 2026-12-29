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
	if cli, ok := cliProviders[provider]; ok {
		models = slices.Clone(cli.models)
	} else if !c.Metadata.Disabled {
		models, err = s.listModels(ctx, c)
		models = slices.Clone(models)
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
		models = append(models, chatGPTModels...)
	}
	models = slices.DeleteFunc(models, func(id string) bool { return !ValidModelID(id) })
	slices.Sort(models)
	return provider, slices.Compact(models), err
}

func (s *Service) listModels(ctx context.Context, c Connection) ([]string, error) {
	if catalog, ok := s.validator.(interface {
		ListConnectionModels(context.Context, Connection) ([]string, error)
	}); ok {
		return catalog.ListConnectionModels(ctx, c)
	}
	if s.validator != nil && c.Metadata.AuthType == AuthAPIKey {
		return s.validator.ValidateAPIKey(ctx, c.Metadata.Provider, c.APIKey)
	}
	return nil, nil
}
