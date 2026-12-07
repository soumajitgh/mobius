// Package providers validates agent credentials with their issuing services.
package providers

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/agentcreds"
)

var (
	ErrUnsupported = errors.New("unsupported API key provider")
	ErrRejected    = errors.New("provider rejected the API key")
	ErrUnavailable = errors.New("provider credential validation unavailable")
)

type Manager struct {
	store  agentcreds.Store
	client *http.Client
}

func New(store agentcreds.Store, transport http.RoundTripper) *Manager {
	return &Manager{store: store, client: &http.Client{
		Transport: transport,
		Timeout:   5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// SaveAPIKey upserts a connection after the issuing provider accepts the submitted key.
func (m *Manager) SaveAPIKey(ctx context.Context, owner uuid.UUID, id, provider, key string) (agentcreds.Metadata, error) {
	if owner == uuid.Nil || !agentcreds.ValidID(id) || !agentcreds.ValidToken(key) {
		return agentcreds.Metadata{}, agentcreds.ErrInvalid
	}
	if err := m.validateAPIKey(ctx, provider, key); err != nil {
		return agentcreds.Metadata{}, err
	}
	metadata := agentcreds.Metadata{ID: id, Provider: provider, AuthType: agentcreds.AuthAPIKey}
	if err := m.store.Save(ctx, owner, agentcreds.Connection{Metadata: metadata, APIKey: key}); err != nil {
		return agentcreds.Metadata{}, err
	}
	return metadata, nil
}

func (m *Manager) List(ctx context.Context, owner uuid.UUID) ([]agentcreds.Metadata, error) {
	return m.store.List(ctx, owner)
}

func (m *Manager) Delete(ctx context.Context, owner uuid.UUID, id string) error {
	return m.store.Delete(ctx, owner, id)
}
