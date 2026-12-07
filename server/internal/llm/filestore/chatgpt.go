package filestore

import (
	"context"
	"os"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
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
	if owner == uuid.Nil || !llm.ValidID(id) || update == nil {
		return llm.Connection{}, llm.ErrInvalidConnection
	}
	var result llm.Connection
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
		if err := s.write(dir, all, s.aead); err != nil {
			return err
		}
		result = c
		return nil
	})
	return result, err
}
