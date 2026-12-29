package llm

import (
	"context"

	"github.com/google/uuid"
)

// WorkflowDefaults keeps titles and PR drafts on the owner's chosen connection.
// Prefer the provider's lightweight models; private endpoints and catalogs
// without a recognized model retain the owner's default. A CLI sign-in cannot
// generate them, so a default on one gives way to another usable connection.
func (s *Service) WorkflowDefaults() DefaultProfileResolver { return workflowDefaults{s} }

type workflowDefaults struct{ service *Service }

func (w workflowDefaults) DefaultProfile(ctx context.Context, owner uuid.UUID) (string, error) {
	s := w.service
	id, err := s.DefaultProfile(ctx, owner)
	if err != nil || id == "" {
		return id, err
	}
	current, err := s.GetProfile(ctx, owner, id)
	if err != nil {
		return "", err
	}
	conn, err := s.store.GetConnection(ctx, owner, current.ConnectionID)
	if err != nil {
		return "", err
	}
	if conn.Metadata.Disabled || conn.Metadata.NeedsSignIn {
		return "", nil
	}
	if conn.Metadata.AuthType == AuthCLI {
		if current, conn.Metadata, err = w.generating(ctx, owner); err != nil || current.ID == "" {
			return "", err
		}
		id = current.ID
	}
	choices, err := s.SessionProfiles(ctx, owner, []ConnectionMetadata{conn.Metadata})
	if err != nil {
		return "", err
	}
	byModel := make(map[string]string)
	fallback := ""
	for _, p := range choices {
		if p.ConnectionID != current.ConnectionID {
			continue
		}
		if p.ID == id {
			fallback = id
		}
		if p.Temperature == nil && p.MaxOutputTokens == 0 {
			byModel[p.Model] = p.ID
		}
	}
	roles := starterRoles[conn.Metadata.Provider]
	// The second curated role is the economical tier (nano, Haiku or Flash).
	if len(roles) == 3 {
		roles = []starterRole{roles[1], roles[0], roles[2]}
	}
	for _, role := range roles {
		for _, model := range role.candidates {
			if choice := byModel[model]; choice != "" {
				return choice, nil
			}
		}
	}
	return fallback, nil
}

// generating returns the owner's first profile on a connection the server can
// call itself, or a zero profile when there is none.
func (w workflowDefaults) generating(ctx context.Context, owner uuid.UUID) (Profile, ConnectionMetadata, error) {
	connections, err := w.service.ListConnections(ctx, owner)
	if err != nil {
		return Profile{}, ConnectionMetadata{}, err
	}
	profiles, err := w.service.ListProfiles(ctx, owner)
	if err != nil {
		return Profile{}, ConnectionMetadata{}, err
	}
	for _, c := range connections {
		if c.AuthType == AuthCLI || c.Disabled || c.NeedsSignIn {
			continue
		}
		for _, p := range profiles {
			if p.ConnectionID == c.ID {
				return p, c, nil
			}
		}
	}
	return Profile{}, ConnectionMetadata{}, nil
}
