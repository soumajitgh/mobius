package filestore

import (
	"context"
	"os"
	"slices"
	"sort"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
)

func (s *Store) SaveProfile(ctx context.Context, owner uuid.UUID, profile llm.Profile) error {
	return s.saveProfile(ctx, owner, profile, false, false)
}

func (s *Store) UpdateProfile(ctx context.Context, owner uuid.UUID, profile llm.Profile) error {
	return s.saveProfile(ctx, owner, profile, true, false)
}

// Concurrent selections must never overwrite an already edited preset.
func (s *Store) SaveSelectedModel(ctx context.Context, owner uuid.UUID, p llm.Profile) error {
	return s.saveProfile(ctx, owner, p, false, true)
}

func (s *Store) saveProfile(ctx context.Context, owner uuid.UUID, profile llm.Profile, existing, insertOnly bool) error {
	if owner == uuid.Nil || !profile.Valid() {
		return llm.ErrInvalidProfile
	}
	return s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		current, exists := all.Profiles[owner][profile.ID]
		if existing && !exists {
			return llm.ErrNotFound
		}
		if insertOnly && exists {
			return nil
		}
		if _, exists := all.Connections[owner][profile.ConnectionID]; !exists {
			return llm.ErrNotFound
		}
		if all.Profiles == nil {
			all.Profiles = make(profiles)
		}
		if all.Profiles[owner] == nil {
			all.Profiles[owner] = make(map[string]llm.Profile)
		}
		if exists {
			profile.Starred = current.Starred
		}
		all.Profiles[owner][profile.ID] = profile
		all.ensureDefault(owner)
		return s.write(dir, all, s.aead)
	})
}

func (s *Store) ListProfiles(ctx context.Context, owner uuid.UUID) ([]llm.Profile, error) {
	if owner == uuid.Nil {
		return nil, llm.ErrInvalidProfile
	}
	list := make([]llm.Profile, 0)
	err := s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		for _, profile := range all.Profiles[owner] {
			list = append(list, profile)
		}
		return nil
	})
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	return list, err
}

func (s *Store) GetProfile(ctx context.Context, owner uuid.UUID, id string) (llm.Profile, error) {
	var profile llm.Profile
	err := s.withProfile(ctx, owner, id, func(_ *os.Root, _ catalog, stored llm.Profile) error {
		profile = stored
		return nil
	})
	return profile, err
}

func (s *Store) DeleteProfile(ctx context.Context, owner uuid.UUID, id string) error {
	return s.withProfile(ctx, owner, id, func(dir *os.Root, all catalog, _ llm.Profile) error {
		delete(all.Profiles[owner], id)
		if len(all.Profiles[owner]) == 0 {
			delete(all.Profiles, owner)
		}
		all.ensureDefault(owner)
		return s.write(dir, all, s.aead)
	})
}

func (s *Store) DefaultProfile(ctx context.Context, owner uuid.UUID) (string, error) {
	if owner == uuid.Nil {
		return "", llm.ErrInvalidProfile
	}
	var id string
	err := s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		var changed bool
		id, changed = all.ensureDefault(owner)
		if changed {
			return s.write(dir, all, s.aead)
		}
		return nil
	})
	return id, err
}

func (s *Store) SetDefaultProfile(ctx context.Context, owner uuid.UUID, id string) error {
	return s.withProfile(ctx, owner, id, func(dir *os.Root, all catalog, _ llm.Profile) error {
		if all.DefaultProfiles == nil {
			all.DefaultProfiles = make(defaultProfiles)
		}
		all.DefaultProfiles[owner] = id
		return s.write(dir, all, s.aead)
	})
}

func (s *Store) ResolveProfile(ctx context.Context, owner uuid.UUID, id string) (llm.ResolvedProfile, error) {
	var resolved llm.ResolvedProfile
	err := s.withProfile(ctx, owner, id, func(_ *os.Root, all catalog, profile llm.Profile) error {
		connection, exists := all.Connections[owner][profile.ConnectionID]
		if !exists {
			return llm.ErrNotFound
		}
		resolved = llm.ResolvedProfile{Profile: profile, Connection: connection.connection(profile.ConnectionID)}
		return nil
	})
	return resolved, err
}

func (s *Store) withProfile(ctx context.Context, owner uuid.UUID, id string, action func(*os.Root, catalog, llm.Profile) error) error {
	if owner == uuid.Nil || !llm.ValidID(id) {
		return llm.ErrInvalidProfile
	}
	return s.locked(ctx, func(dir *os.Root) error {
		all, err := s.read(dir)
		if err != nil {
			return err
		}
		profile, exists := all.Profiles[owner][id]
		if !exists {
			return llm.ErrNotFound
		}
		return action(dir, all, profile)
	})
}

// SetThinking applies a slider position to the current model under the catalog lock.
func (s *Store) SetThinking(ctx context.Context, owner uuid.UUID, id, model string, index int) error {
	return s.withProfile(ctx, owner, id, func(dir *os.Root, all catalog, p llm.Profile) error {
		if p.Model != model {
			return llm.ErrConnectionConflict
		}
		levels := append([]string{""}, llm.ThinkingLevels(all.Connections[owner][p.ConnectionID].Provider, p.Model)...)
		if index < 0 || index >= len(levels) {
			return llm.ErrInvalidProfile
		}
		p.Thinking = levels[index]
		if p.Thinking != "" {
			p.Temperature = nil
		}
		all.Profiles[owner][id] = p
		return s.write(dir, all, s.aead)
	})
}

func (s *Store) SetModelStar(ctx context.Context, owner uuid.UUID, id string, starred bool) error {
	return s.withProfile(ctx, owner, id, func(dir *os.Root, all catalog, p llm.Profile) error {
		if p.Starred == starred {
			return nil
		}
		p.Starred = starred
		all.Profiles[owner][id] = p
		return s.write(dir, all, s.aead)
	})
}

// PatchProfile applies the partial update while holding the catalog lock.
func (s *Store) PatchProfile(ctx context.Context, owner uuid.UUID, id string, p llm.ProfilePatch) error {
	return s.withProfile(ctx, owner, id, func(dir *os.Root, all catalog, current llm.Profile) error {
		if p.Name != nil {
			current.Name = *p.Name
		}
		if p.Starred != nil {
			current.Starred = *p.Starred
		}
		if p.Thinking != nil {
			current.Thinking = *p.Thinking
			if current.Thinking != "" {
				if !slices.Contains(llm.ThinkingLevels(all.Connections[owner][current.ConnectionID].Provider, current.Model), current.Thinking) {
					return llm.ErrInvalidProfile
				}
				current.Temperature = nil
			}
		}
		if !current.Valid() {
			return llm.ErrInvalidProfile
		}
		all.Profiles[owner][id] = current
		return s.write(dir, all, s.aead)
	})
}
