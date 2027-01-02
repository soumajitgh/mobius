package httpapi

import (
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"slices"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
)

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

func (AccountRole) Schema(huma.Registry) *huma.Schema { return httpkit.EnumSchema(accountRoleValues) }

type UpdateAccountInput struct {
	Email          *string `json:"email,omitempty" format:"email" maxLength:"254" example:"ada@example.com"`
	GitAuthorEmail *string `json:"git_author_email,omitempty" maxLength:"254" example:"ada@example.com" doc:"Optional Git commit author email override. Pass an empty string to revert to the account email."`
	GitAuthorName  *string `json:"git_author_name,omitempty" maxLength:"100" example:"Ada Lovelace" doc:"Optional Git commit author name override. Pass an empty string to revert to the account name."`
	Name           *string `json:"name,omitempty" minLength:"2" maxLength:"100" example:"Ada Lovelace"`
}

type AccountPreferences struct {
	DefaultGitConnectionID *string                `json:"default_git_connection_id" doc:"Default Git connection ID, or null when no default is available."`
	DefaultHarness         httpkit.SessionHarness `json:"default_harness"`
	DefaultProfileId       *string                `json:"default_profile_id" doc:"Account's default LLM profile ID, or null when none is selected."`
	TaskMode               httpkit.TaskMode       `json:"task_mode"`
}

type UpdateAccountPreferencesInput struct {
	DefaultGitConnectionID *string                 `json:"default_git_connection_id,omitempty" pattern:"^[a-z0-9_-]{1,36}$" example:"d5fc5d06-c8f8-433f-8447-d77949d15fc6"`
	DefaultHarness         *httpkit.SessionHarness `json:"default_harness,omitempty"`
	DefaultProfileId       *string                 `json:"default_profile_id,omitempty" pattern:"^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$" example:"my-model"`
	TaskMode               *httpkit.TaskMode       `json:"task_mode,omitempty"`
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
	Completed   bool                       `json:"completed"`
	CurrentStep OnboardingStateCurrentStep `json:"current_step"`
	Initialized bool                       `json:"initialized"`
	Steps       OnboardingStepsSummary     `json:"steps"`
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
	return httpkit.EnumSchema(onboardingStateCurrentStepValues)
}
