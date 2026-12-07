package llm

import (
	"context"

	"github.com/google/uuid"
)

// ResolveProfile reads and validates the saved model settings and resolves the
// current credential for a run. The store handles decryption.
func (s *Service) ResolveProfile(ctx context.Context, owner uuid.UUID, id string) (ResolvedProfile, error) {
	if owner == uuid.Nil || !ValidID(id) {
		return ResolvedProfile{}, ErrInvalidProfile
	}
	resolved, err := s.store.ResolveProfile(ctx, owner, id)
	if err != nil {
		return ResolvedProfile{}, err
	}
	if resolved.Profile.ID != id || !resolved.Profile.Valid() {
		return ResolvedProfile{}, ErrInvalidProfile
	}
	connection := resolved.Connection
	if connection.Metadata.Disabled {
		return ResolvedProfile{}, ErrProviderUnavailable
	}
	if connection.Metadata.ID != resolved.Profile.ConnectionID || !ValidConnection(connection) {
		return ResolvedProfile{}, ErrInvalidConnection
	}
	if connection.Metadata.Provider == ProviderChatGPT {
		resolved.Connection, err = s.ChatGPTConnection(ctx, owner, connection.Metadata.ID)
		if err != nil {
			return ResolvedProfile{}, err
		}
	}
	return resolved, nil
}
