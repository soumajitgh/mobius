// Package filestore implements encrypted local storage for agent credentials.
package filestore

import (
	"context"
	"crypto/cipher"
	"errors"
	"os"
	"path/filepath"
	"sort"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/agentcreds"
)

// Store stores all provider connections in one authenticated, encrypted file.
type Store struct {
	path string
	aead cipher.AEAD
}

var _ agentcreds.Store = (*Store)(nil)

type savedConnection struct {
	Provider string                  `json:"provider"`
	AuthType agentcreds.AuthType     `json:"auth_type"`
	APIKey   string                  `json:"api_key,omitempty"`
	OAuth    *agentcreds.OAuthTokens `json:"oauth,omitempty"`
}

type connections map[uuid.UUID]map[string]savedConnection

func New(path string, secret []byte) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("provider credentials path must be absolute")
	}
	aead, err := credentialCipher(secret)
	if err != nil {
		return nil, err
	}
	return &Store{path: filepath.Clean(path), aead: aead}, nil
}

// Check verifies that an existing store can be read with the configured key.
func (s *Store) Check(ctx context.Context) error {
	return s.locked(ctx, func(dir *os.Root) error {
		_, err := s.read(dir)
		return err
	})
}

func (s *Store) Save(ctx context.Context, owner uuid.UUID, c agentcreds.Connection) error {
	if owner == uuid.Nil || !agentcreds.ValidID(c.Metadata.ID) || !agentcreds.ValidConnection(c) {
		return agentcreds.ErrInvalid
	}
	return s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		if all == nil {
			all = make(connections)
		}
		if all[owner] == nil {
			all[owner] = make(map[string]savedConnection)
		}
		all[owner][c.Metadata.ID] = savedConnection{
			Provider: c.Metadata.Provider, AuthType: c.Metadata.AuthType,
			APIKey: c.APIKey, OAuth: c.OAuth,
		}
		return s.write(dir, all, s.aead)
	})
}

func (s *Store) List(ctx context.Context, owner uuid.UUID) ([]agentcreds.Metadata, error) {
	if owner == uuid.Nil {
		return nil, agentcreds.ErrInvalid
	}
	list := make([]agentcreds.Metadata, 0)
	err := s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		for id, c := range all[owner] {
			list = append(list, agentcreds.Metadata{ID: id, Provider: c.Provider, AuthType: c.AuthType})
		}
		return nil
	})
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, err
}

func (s *Store) Get(ctx context.Context, owner uuid.UUID, id string) (agentcreds.Connection, error) {
	if owner == uuid.Nil || !agentcreds.ValidID(id) {
		return agentcreds.Connection{}, agentcreds.ErrInvalid
	}
	var result agentcreds.Connection
	err := s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		c, exists := all[owner][id]
		if !exists {
			return agentcreds.ErrNotFound
		}
		result = agentcreds.Connection{Metadata: agentcreds.Metadata{ID: id, Provider: c.Provider, AuthType: c.AuthType}, APIKey: c.APIKey, OAuth: c.OAuth}
		return nil
	})
	return result, err
}

func (s *Store) Delete(ctx context.Context, owner uuid.UUID, id string) error {
	if owner == uuid.Nil || !agentcreds.ValidID(id) {
		return agentcreds.ErrInvalid
	}
	return s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		if _, exists := all[owner][id]; !exists {
			return agentcreds.ErrNotFound
		}
		delete(all[owner], id)
		if len(all[owner]) == 0 {
			delete(all, owner)
		}
		return s.write(dir, all, s.aead)
	})
}

// Rekey rewrites an existing file with a new root secret while holding the store lock.
func (s *Store) Rekey(ctx context.Context, secret []byte) error {
	next, err := credentialCipher(secret)
	if err != nil {
		return err
	}
	return s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil || all == nil {
			return err
		}
		return s.write(dir, all, next)
	})
}
