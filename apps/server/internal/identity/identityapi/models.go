package identityapi

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider/gitapi"
	"github.com/soumajitgh/mobius/apps/server/internal/harness/harnessapi"
	"github.com/soumajitgh/mobius/apps/server/internal/llm/llmapi"
	"github.com/soumajitgh/mobius/apps/server/internal/session/sessionapi"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

type InstanceStatus struct {
	Initialized bool `json:"initialized"`
}

type SetupInput struct {
	Email                string `json:"email" format:"email" maxLength:"254" example:"ada@example.com"`
	Name                 string `json:"name" minLength:"2" maxLength:"100" example:"Ada Lovelace"`
	Password             string `json:"password" minLength:"8" maxLength:"128" example:"correct horse battery"`
	PasswordConfirmation string `json:"password_confirmation" minLength:"8" maxLength:"128" example:"correct horse battery"`
}

type LoginInput struct {
	Email    string `json:"email" format:"email" maxLength:"254" example:"ada@example.com"`
	Password string `json:"password" minLength:"8" maxLength:"128" example:"correct horse battery"`
}

type PairInput struct {
	Code string `json:"code" minLength:"1" maxLength:"32" example:"ABCD2345"`
}

type RefreshInput struct {
	RefreshToken string `json:"refresh_token" minLength:"1" example:"YOUR_REFRESH_TOKEN"`
}

type TokenPair struct {
	AccessToken  string `json:"access_token"`
	ExpiresIn    int    `json:"expires_in" minimum:"1" doc:"Lifetime of access_token in seconds."`
	RefreshToken string `json:"refresh_token"`
}

type Account struct {
	Email          string      `json:"email" format:"email" maxLength:"254"`
	GitAuthorEmail *string     `json:"git_author_email,omitempty" maxLength:"254" doc:"Optional Git commit author email override; empty means the account email is used."`
	GitAuthorName  *string     `json:"git_author_name,omitempty" maxLength:"100" doc:"Optional Git commit author name override; empty means the account name is used."`
	Id             uuid.UUID   `json:"id" format:"uuid"`
	IsActive       bool        `json:"is_active"`
	Name           string      `json:"name" minLength:"2" maxLength:"100"`
	Role           AccountRole `json:"role"`
}

type AccountRole string

const (
	Admin AccountRole = "admin"
	User  AccountRole = "user"
)

var accountRoleValues = []AccountRole{Admin, User}

// Valid reports whether the value is a known AccountRole.
func (v AccountRole) Valid() bool { return slices.Contains(accountRoleValues, v) }

func (AccountRole) Schema(huma.Registry) *huma.Schema { return rest.EnumSchema(accountRoleValues) }

type UpdateAccountInput struct {
	Email          *string `json:"email,omitempty" format:"email" maxLength:"254" example:"ada@example.com"`
	GitAuthorEmail *string `json:"git_author_email,omitempty" maxLength:"254" example:"ada@example.com" doc:"Optional Git commit author email override. Pass an empty string to revert to the account email."`
	GitAuthorName  *string `json:"git_author_name,omitempty" maxLength:"100" example:"Ada Lovelace" doc:"Optional Git commit author name override. Pass an empty string to revert to the account name."`
	Name           *string `json:"name,omitempty" minLength:"2" maxLength:"100" example:"Ada Lovelace"`
	Password       *string `json:"password,omitempty" minLength:"8" maxLength:"128" example:"correct horse battery"`
}

type AccountPreferences struct {
	DefaultGitProvider *string                   `json:"default_git_provider" doc:"Connected default Git provider ID (such as github, gitlab or gitea), or null when none is connected."`
	DefaultHarness     harnessapi.SessionHarness `json:"default_harness"`
	DefaultProfileId   *string                   `json:"default_profile_id" doc:"Account's default LLM profile ID, or null when none is selected."`
	TaskMode           sessionapi.TaskMode       `json:"task_mode"`
}

type UpdateAccountPreferencesInput struct {
	DefaultGitProvider *string                    `json:"default_git_provider,omitempty" pattern:"^[a-z0-9_-]{1,32}$" example:"github"`
	DefaultHarness     *harnessapi.SessionHarness `json:"default_harness,omitempty"`
	DefaultProfileId   *string                    `json:"default_profile_id,omitempty" pattern:"^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$" example:"my-model"`
	TaskMode           *sessionapi.TaskMode       `json:"task_mode,omitempty"`
}

type OnboardingStepStatus struct {
	Completed      bool `json:"completed"`
	ConnectedCount *int `json:"connected_count,omitempty" minimum:"0"`
}

type OnboardingStepsSummary struct {
	Account OnboardingStepStatus `json:"account"`
	Git     OnboardingStepStatus `json:"git"`
	Llm     OnboardingStepStatus `json:"llm"`
}

type OnboardingState struct {
	Completed    bool                            `json:"completed"`
	CurrentStep  OnboardingStateCurrentStep      `json:"current_step"`
	GitProviders []gitapi.GitProviderCatalogItem `json:"git_providers"`
	Initialized  bool                            `json:"initialized"`
	LlmProviders []llmapi.LLMProviderCatalogItem `json:"llm_providers"`
	Steps        OnboardingStepsSummary          `json:"steps"`
}

type OnboardingStateCurrentStep string

const (
	OnboardingStateCurrentStepAccount OnboardingStateCurrentStep = "account"
	OnboardingStateCurrentStepGit     OnboardingStateCurrentStep = "git"
	OnboardingStateCurrentStepLlm     OnboardingStateCurrentStep = "llm"
	OnboardingStateCurrentStepDone    OnboardingStateCurrentStep = "done"
)

var onboardingStateCurrentStepValues = []OnboardingStateCurrentStep{OnboardingStateCurrentStepAccount, OnboardingStateCurrentStepGit, OnboardingStateCurrentStepLlm, OnboardingStateCurrentStepDone}

// Valid reports whether the value is a known OnboardingStateCurrentStep.
func (v OnboardingStateCurrentStep) Valid() bool {
	return slices.Contains(onboardingStateCurrentStepValues, v)
}

func (OnboardingStateCurrentStep) Schema(huma.Registry) *huma.Schema {
	return rest.EnumSchema(onboardingStateCurrentStepValues)
}

type RecoveryVerifyInput struct {
	SecretToken string `json:"secret_token" minLength:"1" example:"YOUR_SERVER_SECRET"`
}

type RecoveryTicket struct {
	ExpiresIn     int    `json:"expires_in" doc:"Lifetime of the recovery token in seconds."`
	RecoveryToken string `json:"recovery_token"`
}

type RecoveryResetInput struct {
	Password             string `json:"password" minLength:"8" maxLength:"128" example:"correct horse battery"`
	PasswordConfirmation string `json:"password_confirmation" minLength:"8" maxLength:"128" example:"correct horse battery"`
	RecoveryToken        string `json:"recovery_token" minLength:"1" example:"YOUR_RECOVERY_TOKEN"`
}

type PairingCodeInput struct {
	Rotate *bool `json:"rotate,omitempty" example:"true" doc:"When true, invalidates any prior code for this session and issues a fresh one."`
}

type PairingCodeResponse struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
	PairUri   string    `json:"pair_uri"`
	ServerUrl string    `json:"server_url"`
}

type DeviceKind string

const (
	DeviceKindMobile DeviceKind = "mobile"
	DeviceKindWeb    DeviceKind = "web"
	DeviceKindApi    DeviceKind = "api"
)

var deviceKindValues = []DeviceKind{DeviceKindMobile, DeviceKindWeb, DeviceKindApi}

// Valid reports whether the value is a known DeviceKind.
func (v DeviceKind) Valid() bool { return slices.Contains(deviceKindValues, v) }

func (DeviceKind) Schema(r huma.Registry) *huma.Schema {
	s := rest.EnumSchema(deviceKindValues)
	return rest.NamedSchema(r, "DeviceKind", s)
}

type DeviceStatus string

const (
	DeviceStatusActive DeviceStatus = "active"
	DeviceStatusRecent DeviceStatus = "recent"
	DeviceStatusIdle   DeviceStatus = "idle"
)

var deviceStatusValues = []DeviceStatus{DeviceStatusActive, DeviceStatusRecent, DeviceStatusIdle}

// Valid reports whether the value is a known DeviceStatus.
func (v DeviceStatus) Valid() bool { return slices.Contains(deviceStatusValues, v) }

func (DeviceStatus) Schema(r huma.Registry) *huma.Schema {
	s := rest.EnumSchema(deviceStatusValues)
	return rest.NamedSchema(r, "DeviceStatus", s)
}

type Device struct {
	ActiveStreams int          `json:"active_streams" minimum:"0"`
	ClientSummary string       `json:"client_summary"`
	CreatedAt     time.Time    `json:"created_at"`
	Current       bool         `json:"current"`
	CustomName    bool         `json:"custom_name"`
	ExpiresAt     time.Time    `json:"expires_at"`
	Id            uuid.UUID    `json:"id" format:"uuid"`
	IpAddress     string       `json:"ip_address"`
	Kind          DeviceKind   `json:"kind"`
	LastAction    string       `json:"last_action"`
	LastSeenAt    time.Time    `json:"last_seen_at"`
	Model         *string      `json:"model,omitempty"`
	Name          string       `json:"name"`
	RawName       string       `json:"raw_name"`
	RequestCount  int64        `json:"request_count" minimum:"0"`
	Status        DeviceStatus `json:"status"`
	UserAgent     string       `json:"user_agent"`
}

type DeviceList struct {
	Devices []Device `json:"devices"`
}

type RenameDeviceInput struct {
	Name string `json:"name" maxLength:"80" example:"Work laptop"`
}
