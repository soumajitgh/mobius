package llm

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
)

func (s *Service) connectionModels(ctx context.Context, owner uuid.UUID, c ConnectionMetadata) ([]string, error) {
	if cli, ok := cliProviders[c.Provider]; ok {
		return cli.models, nil
	}
	conn, err := s.store.GetConnection(ctx, owner, c.ID)
	if err != nil {
		return nil, err
	}
	if !conn.Metadata.RunsSessions() || conn.Metadata.Provider != c.Provider {
		return nil, ErrNotFound
	}
	if models := s.sessionModels(ctx, owner, conn); models != nil {
		return models, nil
	}
	// As in SessionProfiles, only fall back to presets when discovery failed.
	// A successful empty catalog confirms that all models were removed.
	profiles, err := s.store.ListProfiles(ctx, owner)
	if err != nil {
		return nil, err
	}
	var models []string
	for _, p := range profiles {
		if p.ConnectionID == c.ID && ValidModelID(p.Model) {
			models = append(models, p.Model)
		}
	}
	if len(models) == 0 {
		return nil, ErrProviderUnavailable
	}
	slices.Sort(models)
	return slices.Compact(models), nil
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
			models, err := s.connectionModels(probe, owner, c)
			if err != nil && connection != "" {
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
