package filestore

import (
	"context"
	"os"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

func (s *Store) ChatGPTHostID(ctx context.Context) (string, error) {
	var hostID string
	err := s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		if all.ChatGPTHostID != "" {
			hostID = all.ChatGPTHostID
			return nil
		}
		if all.Connections == nil {
			all.Connections = make(connections)
		}
		hostID = uuid.New().URN()
		all.ChatGPTHostID = hostID
		return s.write(dir, all, s.aead)
	})
	if err != nil {
		return "", err
	}
	return hostID, nil
}

func (s *Store) UpdateChatGPT(ctx context.Context, owner uuid.UUID, id, name string, update func(*llm.OAuthTokens) (*llm.OAuthTokens, error)) (llm.Connection, error) {
	conn, _, err := s.UpdateChatGPTWithProfiles(ctx, owner, id, name, nil, update)
	return conn, err
}

func (s *Store) UpdateChatGPTWithProfiles(ctx context.Context, owner uuid.UUID, id, name string, starters []llm.Profile, update func(*llm.OAuthTokens) (*llm.OAuthTokens, error)) (llm.Connection, int, error) {
	if owner == uuid.Nil || !llm.ValidID(id) || update == nil {
		return llm.Connection{}, 0, llm.ErrInvalidConnection
	}
	var result llm.Connection
	created := 0
	err := s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		current, exists := all.Connections[owner][id]
		if exists && (current.Provider != llm.ProviderChatGPT || current.AuthType != llm.AuthOAuth) {
			return llm.ErrConnectionConflict
		}
		next, err := update(current.OAuth)
		if err != nil {
			return err
		}
		if next == nil {
			if !exists {
				return llm.ErrNotFound
			}
			result = current.connection(id)
			return nil
		}
		if name == "" {
			name = current.Name
		}
		saved := savedConnection{Name: name, Provider: llm.ProviderChatGPT, AuthType: llm.AuthOAuth, OAuth: next}
		c := saved.connection(id)
		if all.ChatGPTHostID == "" || !llm.ValidConnection(c) {
			return llm.ErrInvalidConnection
		}
		if all.Connections[owner] == nil {
			all.Connections[owner] = make(map[string]savedConnection)
		}
		all.Connections[owner][id] = saved
		if !exists && len(starters) > 0 {
			created, err = insertStarterProfiles(&all, owner, id, starters)
			if err != nil {
				return err
			}
		}
		if err := s.write(dir, all, s.aead); err != nil {
			return err
		}
		result = c
		return nil
	})
	if err != nil {
		return llm.Connection{}, 0, err
	}
	return result, created, nil
}
