package filestore

import (
	"context"
	"fmt"
	"os"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
)

// SyncEnvironmentKeys atomically reconciles the server-managed connections.
// Disabled connections retain their IDs only while profiles refer to them.
func (s *Store) SyncEnvironmentKeys(ctx context.Context, owner uuid.UUID, desired []llm.Connection) error {
	return s.SyncEnvironmentKeysWithProfiles(ctx, owner, desired, nil)
}

// SyncEnvironmentKeysWithProfiles atomically reconciles the server-managed connections
// and inserts starter profiles for newly created connections.
func (s *Store) SyncEnvironmentKeysWithProfiles(ctx context.Context, owner uuid.UUID, desired []llm.Connection, starters map[string][]llm.Profile) error {
	next := make(map[string]savedConnection, len(desired))
	for _, c := range desired {
		id := c.Metadata.ID
		if owner == uuid.Nil || !llm.ValidID(id) || id != "env-"+c.Metadata.Provider ||
			c.Metadata.AuthType != llm.AuthAPIKey || !llm.ValidConnection(c) {
			return llm.ErrInvalidConnection
		}
		next[id] = savedConnection{
			Name: c.Metadata.Name, Provider: c.Metadata.Provider, AuthType: c.Metadata.AuthType,
			BaseURL: c.BaseURL, APIKey: c.APIKey, EnvironmentManaged: true,
		}
	}
	return s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		changed := false
		for id, c := range next {
			old, exists := all.Connections[owner][id]
			if exists && !old.EnvironmentManaged {
				return fmt.Errorf("%w: connection ID %q is already in use", llm.ErrConnectionConflict, id)
			}
			if old == c {
				continue
			}
			if all.Connections == nil {
				all.Connections = make(connections)
			}
			if all.Connections[owner] == nil {
				all.Connections[owner] = make(map[string]savedConnection)
			}
			all.Connections[owner][id] = c
			if !exists && len(starters[id]) > 0 {
				if _, err := insertStarterProfiles(&all, owner, id, starters[id]); err != nil {
					return err
				}
			}
			changed = true
		}
		for account, entries := range all.Connections {
			for id, c := range entries {
				_, retained := next[id]
				if !c.EnvironmentManaged || (account == owner && retained) {
					continue
				}
				if !all.usesConnection(account, id) {
					delete(entries, id)
					changed = true
				} else if c.APIKey != "" {
					c.APIKey = ""
					entries[id] = c
					changed = true
				}
			}
		}
		if !changed {
			return nil
		}
		return s.write(dir, all, s.aead)
	})
}
