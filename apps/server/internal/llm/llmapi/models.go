package llmapi

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/soumajitgh/mobius/apps/server/internal/harness/harnessapi"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

type AgentCredential struct {
	AuthType AgentCredentialAuthType `json:"auth_type" doc:"cli credentials are held by the provider's own command-line tool, such as a Claude or Antigravity subscription, and are connected in the dashboard."`
	Id       string                  `json:"id"`
	Provider string                  `json:"provider"`
}

type AgentCredentialAuthType string

const (
	AgentCredentialAuthTypeApiKey AgentCredentialAuthType = "api_key"
	AgentCredentialAuthTypeOauth  AgentCredentialAuthType = "oauth"
	AgentCredentialAuthTypeCli    AgentCredentialAuthType = "cli"
)

var agentCredentialAuthTypeValues = []AgentCredentialAuthType{AgentCredentialAuthTypeApiKey, AgentCredentialAuthTypeOauth, AgentCredentialAuthTypeCli}

// Valid reports whether the value is a known AgentCredentialAuthType.
func (v AgentCredentialAuthType) Valid() bool {
	return slices.Contains(agentCredentialAuthTypeValues, v)
}

func (AgentCredentialAuthType) Schema(huma.Registry) *huma.Schema {
	return rest.EnumSchema(agentCredentialAuthTypeValues)
}

type AgentCredentialList struct {
	Credentials []AgentCredential `json:"credentials"`
}

type SaveAgentCredentialInput struct {
	ApiKey   *string                          `json:"api_key" required:"true" nullable:"false" format:"password" minLength:"1" maxLength:"8192" writeOnly:"true" example:"YOUR_API_KEY"`
	Provider SaveAgentCredentialInputProvider `json:"provider" example:"openai"`
}

type SaveAgentCredentialInputProvider string

const (
	Openai     SaveAgentCredentialInputProvider = "openai"
	Anthropic  SaveAgentCredentialInputProvider = "anthropic"
	Gemini     SaveAgentCredentialInputProvider = "gemini"
	Openrouter SaveAgentCredentialInputProvider = "openrouter"
)

var saveAgentCredentialInputProviderValues = []SaveAgentCredentialInputProvider{Openai, Anthropic, Gemini, Openrouter}

// Valid reports whether the value is a known SaveAgentCredentialInputProvider.
func (v SaveAgentCredentialInputProvider) Valid() bool {
	return slices.Contains(saveAgentCredentialInputProviderValues, v)
}

func (SaveAgentCredentialInputProvider) Schema(huma.Registry) *huma.Schema {
	return rest.EnumSchema(saveAgentCredentialInputProviderValues)
}

type LLMProfile struct {
	ConnectionId   string                      `json:"connection_id"`
	ConnectionName *string                     `json:"connection_name,omitempty" doc:"Display name of the provider connection, when set."`
	Harnesses      []harnessapi.SessionHarness `json:"harnesses" doc:"Harnesses that can run this profile."`
	Id             string                      `json:"id"`
	IsDefault      bool                        `json:"is_default"`
	Model          string                      `json:"model"`
	Name           string                      `json:"name"`
	Provider       string                      `json:"provider"`
	Starred        bool                        `json:"starred"`
	Thinking       *string                     `json:"thinking,omitempty"`
}

type LLMProfileList struct {
	Profiles []LLMProfile `json:"profiles"`
}

type UpdateLLMProfileInput struct {
	Starred *bool `json:"starred" required:"true" nullable:"false" example:"true"`
}

type LLMConnection struct {
	AuthType           LLMConnectionAuthType `json:"auth_type"`
	Disabled           bool                  `json:"disabled"`
	EnvironmentManaged bool                  `json:"environment_managed"`
	Id                 string                `json:"id"`
	LocalOnly          bool                  `json:"local_only"`
	Method             LLMConnectionMethod   `json:"method"`
	Name               string                `json:"name"`
	NeedsSignIn        bool                  `json:"needs_sign_in"`
	Provider           string                `json:"provider"`
	ProviderName       string                `json:"provider_name"`
	SignInLabel        *string               `json:"sign_in_label,omitempty"`
	Status             string                `json:"status"`
	Warning            bool                  `json:"warning"`
}

type LLMConnectionAuthType string

const (
	LLMConnectionAuthTypeApiKey LLMConnectionAuthType = "api_key"
	LLMConnectionAuthTypeOauth  LLMConnectionAuthType = "oauth"
	LLMConnectionAuthTypeCli    LLMConnectionAuthType = "cli"
)

var llmConnectionAuthTypeValues = []LLMConnectionAuthType{LLMConnectionAuthTypeApiKey, LLMConnectionAuthTypeOauth, LLMConnectionAuthTypeCli}

// Valid reports whether the value is a known LLMConnectionAuthType.
func (v LLMConnectionAuthType) Valid() bool { return slices.Contains(llmConnectionAuthTypeValues, v) }

func (LLMConnectionAuthType) Schema(huma.Registry) *huma.Schema {
	return rest.EnumSchema(llmConnectionAuthTypeValues)
}

type LLMConnectionMethod string

const (
	LLMConnectionMethodSubscription LLMConnectionMethod = "subscription"
	LLMConnectionMethodApiKey       LLMConnectionMethod = "api_key"
)

var llmConnectionMethodValues = []LLMConnectionMethod{LLMConnectionMethodSubscription, LLMConnectionMethodApiKey}

// Valid reports whether the value is a known LLMConnectionMethod.
func (v LLMConnectionMethod) Valid() bool { return slices.Contains(llmConnectionMethodValues, v) }

func (LLMConnectionMethod) Schema(huma.Registry) *huma.Schema {
	return rest.EnumSchema(llmConnectionMethodValues)
}

type LLMConnectionList struct {
	Connections []LLMConnection          `json:"connections"`
	Providers   []LLMProviderCatalogItem `json:"providers"`
}

type CreateLLMConnectionInput struct {
	ApiKey string  `json:"api_key" minLength:"1" example:"YOUR_API_KEY"`
	Name   *string `json:"name,omitempty" maxLength:"100" example:"Work key"`
}

type UpdateLLMConnectionInput struct {
	ApiKey string  `json:"api_key" minLength:"1" example:"YOUR_API_KEY"`
	Name   *string `json:"name,omitempty" maxLength:"100" example:"Work key"`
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
	s := rest.EnumSchema(llmAuthSessionStatusValues)
	return rest.NamedSchema(r, "LLMAuthSessionStatus", s)
}

type LLMAuthSession struct {
	AuthorizeUrl  *string              `json:"authorize_url,omitempty"`
	CodeSubmitted bool                 `json:"code_submitted"`
	ConnectionId  string               `json:"connection_id"`
	ErrorCode     *string              `json:"error_code,omitempty"`
	ErrorMessage  *string              `json:"error_message,omitempty"`
	ExpiresAt     time.Time            `json:"expires_at"`
	Id            string               `json:"id"`
	Provider      string               `json:"provider"`
	Revision      int                  `json:"revision"`
	Status        LLMAuthSessionStatus `json:"status"`
	WantsCode     bool                 `json:"wants_code"`
}

type LLMProviderCatalogItem struct {
	Available         bool                         `json:"available"`
	Connected         bool                         `json:"connected"`
	Id                string                       `json:"id"`
	KeyUrl            *string                      `json:"key_url,omitempty"`
	LocalOnly         bool                         `json:"local_only"`
	Method            LLMProviderCatalogItemMethod `json:"method"`
	Name              string                       `json:"name"`
	SignInLabel       *string                      `json:"sign_in_label,omitempty"`
	Status            *string                      `json:"status,omitempty"`
	Subscription      bool                         `json:"subscription"`
	UnavailableReason *string                      `json:"unavailable_reason,omitempty"`
	Warning           *bool                        `json:"warning,omitempty"`
}

type LLMProviderCatalogItemMethod string

const (
	LLMProviderCatalogItemMethodSubscription LLMProviderCatalogItemMethod = "subscription"
	LLMProviderCatalogItemMethodApiKey       LLMProviderCatalogItemMethod = "api_key"
)

var llmProviderCatalogItemMethodValues = []LLMProviderCatalogItemMethod{LLMProviderCatalogItemMethodSubscription, LLMProviderCatalogItemMethodApiKey}

// Valid reports whether the value is a known LLMProviderCatalogItemMethod.
func (v LLMProviderCatalogItemMethod) Valid() bool {
	return slices.Contains(llmProviderCatalogItemMethodValues, v)
}

func (LLMProviderCatalogItemMethod) Schema(huma.Registry) *huma.Schema {
	return rest.EnumSchema(llmProviderCatalogItemMethodValues)
}
