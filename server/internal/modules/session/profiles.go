package session

import (
	"context"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
)

// UsableProfile describes a session-ready LLM profile paired with its active
// API-key connection and compatible coding harnesses.
type UsableProfile struct {
	ID             string
	Name           string
	Model          string
	Provider       string
	ConnectionID   string
	ConnectionName string
	Thinking       string
	Starred        bool
	IsDefault      bool
	Harnesses      []string
}

// UsableProfiles returns the signed-in account's LLM profiles backed by an
// active API-key provider connection, sorted deterministically by display label.
func UsableProfiles(ctx context.Context, service *llm.Service, owner uuid.UUID) ([]UsableProfile, error) {
	if service == nil {
		return []UsableProfile{}, nil
	}
	connections, err := service.ListConnections(ctx, owner)
	if err != nil {
		return nil, err
	}
	profiles, err := service.SessionProfiles(ctx, owner, connections)
	if err != nil {
		return nil, err
	}
	defaultID, _ := service.DefaultProfile(ctx, owner)
	out := make([]UsableProfile, 0, len(profiles))
	for _, p := range profiles {
		i := slices.IndexFunc(connections, func(c llm.ConnectionMetadata) bool { return c.ID == p.ConnectionID })
		if i < 0 {
			continue
		}
		c := connections[i]
		if c.AuthType != llm.AuthAPIKey || c.Disabled || c.NeedsSignIn {
			continue
		}
		kinds := ProfileHarnesses(c, p)
		if len(kinds) == 0 {
			continue
		}
		out = append(out, UsableProfile{
			ID:             p.ID,
			Name:           p.Name,
			Model:          p.Model,
			Provider:       c.Provider,
			ConnectionID:   p.ConnectionID,
			ConnectionName: c.Name,
			Thinking:       p.Thinking,
			Starred:        p.Starred,
			IsDefault:      p.ID == defaultID,
			Harnesses:      kinds,
		})
	}
	slices.SortStableFunc(out, func(x, y UsableProfile) int {
		lx := x.Name + " · " + x.Model
		ly := y.Name + " · " + y.Model
		return strings.Compare(lx, ly)
	})
	return out, nil
}

// ResolveProfile picks the requested profile if the harness can run it, else
// the account's default profile when compatible, else the first compatible one.
func ResolveProfile(ctx context.Context, service *llm.Service, owner uuid.UUID, requested, harness string) (string, bool, error) {
	profiles, err := UsableProfiles(ctx, service, owner)
	if err != nil {
		return "", false, err
	}
	profiles = slices.DeleteFunc(profiles, func(p UsableProfile) bool {
		return !slices.Contains(p.Harnesses, harness)
	})
	if requested != "" {
		if slices.ContainsFunc(profiles, func(p UsableProfile) bool { return p.ID == requested }) {
			return requested, true, nil
		}
		return "", false, nil
	}
	for _, p := range profiles {
		if p.IsDefault {
			return p.ID, true, nil
		}
	}
	if len(profiles) > 0 {
		return profiles[0].ID, true, nil
	}
	return "", false, nil
}
