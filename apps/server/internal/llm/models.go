package llm

import (
	"context"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"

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

// ModelChoice identifies a model on a connection independently of saved presets.
type ModelChoice struct{ ID, Provider, Connection, Model string }

func (s *Service) ModelCatalog(ctx context.Context, owner uuid.UUID, provider, connection string) ([]ModelChoice, error) {
	connections, err := s.ListConnections(ctx, owner)
	if err != nil {
		return nil, err
	}
	if connection != "" {
		index := slices.IndexFunc(connections, func(c ConnectionMetadata) bool { return c.ID == connection && c.Provider == provider })
		if index < 0 {
			return nil, ErrNotFound
		}
		connections = connections[index : index+1]
	}
	results := make([][]ModelChoice, len(connections))
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var group errgroup.Group
	group.SetLimit(4)
	for i, c := range connections {
		if !c.RunsSessions() {
			continue
		}
		group.Go(func() error {
			_, models, err := s.ConnectionModels(probe, owner, c.ID)
			if err != nil && len(models) == 0 && connection != "" {
				return err
			}
			for _, model := range models {
				if isNonChatModel(model) {
					continue
				}
				results[i] = append(results[i], ModelChoice{ID: modelProfileID(c.ID, model), Provider: c.Provider, Connection: c.ID, Model: model})
			}
			return nil
		})
	}
	if err := group.Wait(); err != nil {
		return nil, err
	}
	return slices.Concat(results...), nil
}
