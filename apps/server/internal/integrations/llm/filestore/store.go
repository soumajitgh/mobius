// Package filestore implements the encrypted local store for LLM profiles and connections.
package filestore

import (
	"context"
	"crypto/cipher"
	"errors"
	"os"
	"path/filepath"
	"sort"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

// Store keeps LLM profiles and provider connections in one authenticated, encrypted file.
type Store struct {
	path string
	aead cipher.AEAD
}

var _ llm.Store = (*Store)(nil)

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

func (s *Store) SaveConnection(ctx context.Context, owner uuid.UUID, c llm.Connection) error {
	_, err := s.saveConnection(ctx, owner, c, false, nil)
	return err
}

func (s *Store) ReplaceConnection(ctx context.Context, owner uuid.UUID, c llm.Connection) error {
	_, err := s.saveConnection(ctx, owner, c, true, nil)
	return err
}

func (s *Store) SaveConnectionWithProfiles(ctx context.Context, owner uuid.UUID, c llm.Connection, starters []llm.Profile) (int, error) {
	return s.saveConnection(ctx, owner, c, false, starters)
}

func (s *Store) saveConnection(ctx context.Context, owner uuid.UUID, c llm.Connection, replace bool, starters []llm.Profile) (int, error) {
	if owner == uuid.Nil || !llm.ValidID(c.Metadata.ID) || c.Metadata.Provider == llm.ProviderChatGPT || !llm.ValidConnection(c) {
		return 0, llm.ErrInvalidConnection
	}
	created := 0
	err := s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		old, exists := all.Connections[owner][c.Metadata.ID]
		if old.EnvironmentManaged {
			return llm.ErrConnectionManaged
		}
		if replace && (!exists || old.Provider != c.Metadata.Provider || old.AuthType != c.Metadata.AuthType) {
			return llm.ErrNotFound
		}
		if exists && old.Provider == llm.ProviderChatGPT {
			return llm.ErrConnectionConflict
		}
		if exists && (old.Provider != c.Metadata.Provider || old.AuthType != c.Metadata.AuthType) &&
			all.usesConnection(owner, c.Metadata.ID) {
			return llm.ErrConnectionInUse
		}
		if all.Connections == nil {
			all.Connections = make(connections)
		}
		if all.Connections[owner] == nil {
			all.Connections[owner] = make(map[string]savedConnection)
		}
		name := c.Metadata.Name
		if name == "" {
			name = old.Name
		}
		all.Connections[owner][c.Metadata.ID] = savedConnection{
			Name: name, Provider: c.Metadata.Provider, AuthType: c.Metadata.AuthType,
			BaseURL: c.BaseURL, APIKey: c.APIKey, OAuth: c.OAuth,
			SignedOut: c.Metadata.AuthType == llm.AuthCLI && c.Metadata.NeedsSignIn,
		}
		if !exists && len(starters) > 0 {
			created, err = insertStarterProfiles(&all, owner, c.Metadata.ID, starters)
			if err != nil {
				return err
			}
		}
		return s.write(dir, all, s.aead)
	})
	if err != nil {
		return 0, err
	}
	return created, nil
}

func insertStarterProfiles(all *catalog, owner uuid.UUID, connectionID string, starters []llm.Profile) (int, error) {
	if len(starters) == 0 {
		return 0, nil
	}
	if all.Profiles == nil {
		all.Profiles = make(profiles)
	}
	if all.Profiles[owner] == nil {
		all.Profiles[owner] = make(map[string]llm.Profile)
	}
	created := 0
	for _, p := range starters {
		if !p.Valid() || p.ConnectionID != connectionID {
			return 0, llm.ErrInvalidProfile
		}
		if _, used := all.Profiles[owner][p.ID]; used {
			return 0, llm.ErrConnectionConflict
		}
		first := len(all.Profiles[owner]) == 0
		all.Profiles[owner][p.ID] = p
		// The first starter follows the provider's curated preference order.
		if first {
			all.ensureDefault(owner)
		}
		created++
	}
	all.ensureDefault(owner)
	return created, nil
}

func (s *Store) ListConnections(ctx context.Context, owner uuid.UUID) ([]llm.ConnectionMetadata, error) {
	if owner == uuid.Nil {
		return nil, llm.ErrInvalidConnection
	}
	list := make([]llm.ConnectionMetadata, 0)
	err := s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		for id, c := range all.Connections[owner] {
			list = append(list, c.metadata(id))
		}
		return nil
	})
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, err
}

func (s *Store) GetConnection(ctx context.Context, owner uuid.UUID, id string) (llm.Connection, error) {
	if owner == uuid.Nil || !llm.ValidID(id) {
		return llm.Connection{}, llm.ErrInvalidConnection
	}
	var result llm.Connection
	err := s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		c, exists := all.Connections[owner][id]
		if !exists {
			return llm.ErrNotFound
		}
		result = c.connection(id)
		return nil
	})
	return result, err
}

func (s *Store) DeleteConnection(ctx context.Context, owner uuid.UUID, id string) error {
	if owner == uuid.Nil || !llm.ValidID(id) {
		return llm.ErrInvalidConnection
	}
	return s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		c, exists := all.Connections[owner][id]
		if !exists {
			return llm.ErrNotFound
		}
		if c.EnvironmentManaged {
			return llm.ErrConnectionManaged
		}
		if all.usesConnection(owner, id) {
			return llm.ErrConnectionInUse
		}
		if c.Provider == llm.ProviderChatGPT && c.OAuth != nil && c.OAuth.RefreshToken != "" ||
			c.AuthType == llm.AuthCLI && !c.SignedOut {
			return llm.ErrConnectionActive
		}
		delete(all.Connections[owner], id)
		if len(all.Connections[owner]) == 0 {
			delete(all.Connections, owner)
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
		if err != nil || all.Connections == nil {
			return err
		}
		return s.write(dir, all, next)
	})
}
