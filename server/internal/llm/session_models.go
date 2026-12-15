package llm

import (
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"
)

type modelCacheKey struct {
	owner      uuid.UUID
	connection string
}

type modelCacheEntry struct {
	mu          sync.Mutex
	fingerprint [32]byte
	expires     time.Time
	models      []string
}

// SessionProfiles adds provider models without writing the entire catalog to
// the credential store. Existing presets keep their IDs and generation options.
func (s *Service) SessionProfiles(ctx context.Context, owner uuid.UUID, connections []ConnectionMetadata) ([]Profile, error) {
	saved, err := s.store.ListProfiles(ctx, owner)
	if err != nil || s.validator == nil {
		return saved, err
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	catalogs := make([][]string, len(connections))
	var group errgroup.Group
	group.SetLimit(4)
	for i, c := range connections {
		if c.Disabled || c.NeedsSignIn || c.AuthType != AuthAPIKey {
			continue
		}
		group.Go(func() error {
			conn, err := s.store.GetConnection(probe, owner, c.ID)
			if err != nil || conn.Metadata.Disabled || conn.Metadata.Provider != c.Provider {
				return nil
			}
			catalogs[i] = s.sessionModels(probe, owner, conn)
			return nil
		})
	}
	_ = group.Wait()
	// Only complete catalogs can confirm removal. A failed lookup leaves
	// the saved choices intact, including during a cold start.
	available := make(map[string][]string)
	for i, c := range connections {
		if c.Disabled {
			available[c.ID] = []string{}
		} else if catalogs[i] != nil {
			available[c.ID] = catalogs[i]
		}
	}
	kept := saved[:0]
	for _, p := range saved {
		if models, known := available[p.ConnectionID]; known {
			if _, ok := slices.BinarySearch(models, p.Model); !ok {
				if s.ClearSessionModel != nil {
					if err := s.ClearSessionModel(ctx, owner, p.ID); err != nil {
						return nil, err
					}
				}
				continue
			}
		}
		kept = append(kept, p)
	}
	saved = kept
	type pair struct{ connection, model string }
	seen := make(map[pair]bool)
	used := make(map[string]bool, len(saved))
	for _, p := range saved {
		used[p.ID] = true
		if p.Temperature == nil && p.MaxOutputTokens == 0 {
			seen[pair{p.ConnectionID, p.Model}] = true
		}
	}
	for i, models := range catalogs {
		id := connections[i].ID
		for _, model := range models {
			if isNonChatModel(model) || seen[pair{id, model}] {
				continue
			}
			// A previously selected model may have been edited into another preset.
			choiceID := modelProfileID(id, model)
			for used[choiceID] {
				choiceID = modelProfileID(choiceID, model)
			}
			saved = append(saved, Profile{ID: choiceID, Name: model, Model: model, ConnectionID: id})
		}
	}
	return saved, nil
}

func modelProfileID(connection, model string) string {
	return fmt.Sprintf("model-%x", sha256.Sum256([]byte(connection+"\x00"+model)))
}

func connectionFingerprint(c Connection) [32]byte {
	return sha256.Sum256([]byte(c.Metadata.Provider + "\x00" + c.BaseURL + "\x00" + c.APIKey))
}

func (s *Service) sessionModels(ctx context.Context, owner uuid.UUID, c Connection) []string {
	key := modelCacheKey{owner, c.Metadata.ID}
	value, _ := s.catalogs.LoadOrStore(key, &modelCacheEntry{})
	entry := value.(*modelCacheEntry)
	entry.mu.Lock()
	defer entry.mu.Unlock()
	fingerprint := connectionFingerprint(c)
	if entry.fingerprint != fingerprint {
		entry.models = nil
		entry.fingerprint = fingerprint
		entry.expires = time.Time{}
	}
	if time.Now().Before(entry.expires) || ctx.Err() != nil {
		return entry.models
	}
	models, err := s.listModels(ctx, c)
	if err != nil || models == nil {
		if ctx.Err() == nil {
			entry.expires = time.Now().Add(15 * time.Second)
		}
		return entry.models
	}
	entry.setModels(models)
	return entry.models
}

func (entry *modelCacheEntry) setModels(models []string) {
	valid := make([]string, 0, len(models))
	for _, model := range models {
		if ValidModelID(model) {
			valid = append(valid, model)
		}
	}
	slices.Sort(valid)
	entry.models = slices.Compact(valid)
	entry.expires = time.Now().Add(time.Minute)
}

// Save only a chosen model so a running session can resume after a restart
// or provider outage. Never accept a client-supplied model or connection.
func (s *Service) saveSelectedModel(ctx context.Context, owner uuid.UUID, id string) error {
	if !strings.HasPrefix(id, "model-") {
		return ErrNotFound
	}
	connections, err := s.ListConnections(ctx, owner)
	if err != nil {
		return err
	}
	profiles, err := s.SessionProfiles(ctx, owner, connections)
	if err != nil {
		return err
	}
	for _, p := range profiles {
		if p.ID == id {
			return s.store.SaveSelectedModel(ctx, owner, p)
		}
	}
	return ErrNotFound
}
