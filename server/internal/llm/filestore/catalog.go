package filestore

import (
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
)

type savedConnection struct {
	Provider string           `json:"provider"`
	AuthType llm.AuthType     `json:"auth_type"`
	APIKey   string           `json:"api_key,omitempty"`
	OAuth    *llm.OAuthTokens `json:"oauth,omitempty"`
}

func (c savedConnection) connection(id string) llm.Connection {
	return llm.Connection{
		Metadata: llm.ConnectionMetadata{ID: id, Provider: c.Provider, AuthType: c.AuthType},
		APIKey:   c.APIKey,
		OAuth:    c.OAuth,
	}
}

type connections map[uuid.UUID]map[string]savedConnection
type profiles map[uuid.UUID]map[string]llm.Profile

type catalog struct {
	Connections   connections `json:"connections"`
	Profiles      profiles    `json:"profiles,omitempty"`
	ChatGPTHostID string      `json:"chatgpt_host_id,omitempty"`
}

func (c catalog) usesConnection(owner uuid.UUID, connectionID string) bool {
	for _, profile := range c.Profiles[owner] {
		if profile.ConnectionID == connectionID {
			return true
		}
	}
	return false
}
