package filestore

import (
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/llm"
)

type savedConnection struct {
	EnvironmentManaged bool             `json:"environment_managed,omitempty"`
	Name               string           `json:"name,omitempty"`
	Provider           string           `json:"provider"`
	AuthType           llm.AuthType     `json:"auth_type"`
	BaseURL            string           `json:"base_url,omitempty"`
	APIKey             string           `json:"api_key,omitempty"`
	OAuth              *llm.OAuthTokens `json:"oauth,omitempty"`
}

func (c savedConnection) connection(id string) llm.Connection {
	return llm.Connection{
		Metadata: c.metadata(id),
		BaseURL:  c.BaseURL,
		APIKey:   c.APIKey,
		OAuth:    c.OAuth,
	}
}

func (c savedConnection) metadata(id string) llm.ConnectionMetadata {
	return llm.ConnectionMetadata{
		ID: id, Name: c.Name, Provider: c.Provider, AuthType: c.AuthType,
		EnvironmentManaged: c.EnvironmentManaged, Disabled: c.EnvironmentManaged && c.APIKey == "",
		NeedsSignIn: c.Provider == llm.ProviderChatGPT && (c.OAuth == nil || c.OAuth.RefreshToken == ""),
	}
}

type connections map[uuid.UUID]map[string]savedConnection
type profiles map[uuid.UUID]map[string]llm.Profile
type defaultProfiles map[uuid.UUID]string

type catalog struct {
	Connections     connections     `json:"connections"`
	Profiles        profiles        `json:"profiles,omitempty"`
	DefaultProfiles defaultProfiles `json:"default_profiles,omitempty"`
	ChatGPTHostID   string          `json:"chatgpt_host_id,omitempty"`
}

func (c catalog) usesConnection(owner uuid.UUID, connectionID string) bool {
	for _, profile := range c.Profiles[owner] {
		if profile.ConnectionID == connectionID {
			return true
		}
	}
	return false
}
