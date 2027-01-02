package httpapi

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
)

type ProviderPath struct {
	Provider string `path:"providerId" pattern:"^[a-z0-9_-]{1,32}$" doc:"Provider ID from the catalog."`
}

type ProviderConnectionPath struct {
	Provider     string `path:"providerId" pattern:"^[a-z0-9_-]{1,32}$" doc:"Provider ID from the catalog."`
	ConnectionID string `path:"connectionId" doc:"Connection identifier."`
}

type LLMAuthSessionPath struct {
	Provider  string `path:"providerId" pattern:"^[a-z0-9_-]{1,32}$" doc:"Provider ID from the catalog."`
	SessionID string `path:"sessionId" doc:"Auth session identifier."`
}

type Provider struct {
	ID               string               `json:"id"`
	Name             string               `json:"name"`
	Category         string               `json:"category" enum:"git,llm"`
	Available        bool                 `json:"available"`
	Connected        bool                 `json:"connected" doc:"True when at least one connection is saved, even if it needs attention."`
	ConnectionCount  int                  `json:"connection_count"`
	AuthMethods      []string             `json:"auth_methods"`
	Capabilities     ProviderCapabilities `json:"capabilities"`
	DefaultHost      string               `json:"default_host,omitempty"`
	HostPlaceholder  string               `json:"host_placeholder,omitempty"`
	TokenLabel       string               `json:"token_label,omitempty"`
	TokenPlaceholder string               `json:"token_placeholder,omitempty"`
	TokenURL         string               `json:"token_url,omitempty"`
	KeyURL           string               `json:"key_url,omitempty"`
	SignInLabel      string               `json:"sign_in_label,omitempty"`
}

type ProviderCapabilities struct {
	MultipleConnections bool `json:"multiple_connections"`
	CustomHost          bool `json:"custom_host"`
	LocalOnly           bool `json:"local_only"`
}

type ProviderList struct {
	Providers []Provider `json:"items"`
}

type ProviderConnectionList struct {
	Connections []ProviderConnection `json:"items"`
}

type ProviderConnection struct {
	ID          string                `json:"id"`
	ProviderID  string                `json:"provider_id"`
	Category    string                `json:"category" enum:"git,llm"`
	Name        string                `json:"name"`
	Status      string                `json:"status" enum:"connected,expiring_soon,expired,invalid,unverified,disabled,reconnect_required"`
	StatusLabel string                `json:"status_label"`
	Warning     bool                  `json:"warning"`
	Managed     bool                  `json:"managed"`
	AuthMethod  string                `json:"auth_method" enum:"token,api_key,subscription,none"`
	Git         *GitConnectionDetails `json:"git,omitempty"`
	LLM         *LLMConnectionDetails `json:"llm,omitempty"`
}

type LLMConnectionDetails struct {
	AuthType    string `json:"auth_type"`
	NeedsSignIn bool   `json:"needs_sign_in"`
	Disabled    bool   `json:"disabled"`
}

type GitConnectionDetails struct {
	AccountID           string     `json:"account_id,omitempty" doc:"Stable upstream account ID when available."`
	Default             bool       `json:"is_default"`
	EnvironmentVariable *string    `json:"environment_variable,omitempty"`
	ExpiresAt           *time.Time `json:"expires_at,omitempty"`
	Host                *string    `json:"host,omitempty"`
	Login               *string    `json:"login,omitempty"`
	Problem             *string    `json:"problem,omitempty"`
	Scopes              *[]string  `json:"scopes,omitempty"`
	TokenHint           *string    `json:"token_hint,omitempty"`
	UpdatedAt           time.Time  `json:"updated_at"`
}

type CreateProviderConnectionInput struct {
	Token  *string `json:"token,omitempty" example:"YOUR_ACCESS_TOKEN" doc:"Required for Git."`
	Host   *string `json:"host,omitempty" example:"git.example.com" doc:"Only for Git providers supporting a custom host."`
	APIKey *string `json:"api_key,omitempty" example:"YOUR_API_KEY" doc:"Required for API key providers."`
	Name   *string `json:"name,omitempty" maxLength:"100" example:"Work" doc:"Optional connection label."`
}

type UpdateProviderConnectionInput struct {
	Token   *string `json:"token,omitempty" example:"YOUR_ACCESS_TOKEN" doc:"Replacement token for the same Git account."`
	APIKey  *string `json:"api_key,omitempty" example:"YOUR_API_KEY"`
	Name    *string `json:"name,omitempty" maxLength:"100" example:"Work"`
	Default *bool   `json:"is_default,omitempty" example:"true" doc:"Send true alone to make this Git connection the default."`
}

type StartLLMAuthSessionInput struct {
	ConnectionId *string `json:"connection_id,omitempty" doc:"Optional existing connection ID to reconnect instead of creating a new connection."`
	Name         *string `json:"name,omitempty" maxLength:"100" example:"Claude subscription"`
}

type SubmitLLMAuthCodeInput struct {
	Code string `json:"code" minLength:"1" example:"YOUR_SIGN_IN_CODE"`
}

type LLMAuthSessionStatus string

const (
	LLMAuthSessionStatusPending      LLMAuthSessionStatus = "pending"
	LLMAuthSessionStatusAwaitingCode LLMAuthSessionStatus = "awaiting_code"
	LLMAuthSessionStatusCompleting   LLMAuthSessionStatus = "completing"
	LLMAuthSessionStatusSucceeded    LLMAuthSessionStatus = "succeeded"
	LLMAuthSessionStatusFailed       LLMAuthSessionStatus = "failed"
	LLMAuthSessionStatusCancelled    LLMAuthSessionStatus = "cancelled"
)

var llmAuthSessionStatusValues = []LLMAuthSessionStatus{LLMAuthSessionStatusPending, LLMAuthSessionStatusAwaitingCode, LLMAuthSessionStatusCompleting, LLMAuthSessionStatusSucceeded, LLMAuthSessionStatusFailed, LLMAuthSessionStatusCancelled}

// Valid reports whether the value is a known LLMAuthSessionStatus.
func (v LLMAuthSessionStatus) Valid() bool { return slices.Contains(llmAuthSessionStatusValues, v) }

func (LLMAuthSessionStatus) Schema(r huma.Registry) *huma.Schema {
	s := httpkit.EnumSchema(llmAuthSessionStatusValues)
	return httpkit.NamedSchema(r, "LLMAuthSessionStatus", s)
}

type LLMAuthSession struct {
	AuthorizeUrl  *string              `json:"authorize_url,omitempty"`
	CodeSubmitted bool                 `json:"code_submitted"`
	ConnectionId  string               `json:"connection_id"`
	ErrorCode     *string              `json:"error_code,omitempty"`
	ErrorMessage  *string              `json:"error_message,omitempty"`
	ExpiresAt     time.Time            `json:"expires_at"`
	Id            string               `json:"id"`
	Provider      string               `json:"provider_id"`
	Revision      int                  `json:"revision"`
	Status        LLMAuthSessionStatus `json:"status"`
	WantsCode     bool                 `json:"wants_code"`
}
