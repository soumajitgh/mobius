package gitapi

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

type GitSource struct {
	Connected bool    `json:"connected" doc:"Whether the account has a usable token for this provider."`
	Default   *bool   `json:"default,omitempty" doc:"Whether this connected provider is the account's default Git source."`
	Host      *string `json:"host,omitempty" doc:"Git host served by this provider, including any configured self-hosted hostname."`
	Login     *string `json:"login,omitempty" doc:"Account the token belongs to, when connected."`
	Name      string  `json:"name" doc:"Display name, such as GitHub, GitLab or Gitea."`
	Provider  string  `json:"provider" doc:"Provider ID used in repository search paths, such as github, gitlab or gitea."`
}

type GitSourceList struct {
	Sources []GitSource `json:"sources"`
}

type GitRepository struct {
	Archived      bool       `json:"archived"`
	CloneUrl      string     `json:"clone_url" doc:"Credential-free HTTPS remote to pass as repository_url."`
	DefaultBranch string     `json:"default_branch"`
	Description   string     `json:"description"`
	Fork          bool       `json:"fork"`
	FullName      string     `json:"full_name" doc:"Provider path, such as owner/name."`
	Name          string     `json:"name"`
	Owner         string     `json:"owner"`
	Private       bool       `json:"private"`
	PushedAt      *time.Time `json:"pushed_at" doc:"When the repository was last pushed to; null when the provider does not say."`
}

type GitRepositoryList struct {
	Repositories []GitRepository `json:"repositories"`
}

type GitProviderCatalogItem struct {
	Available          bool    `json:"available"`
	Connected          bool    `json:"connected"`
	DefaultHost        *string `json:"default_host,omitempty"`
	HostPlaceholder    *string `json:"host_placeholder,omitempty"`
	Id                 string  `json:"id"`
	Login              *string `json:"login,omitempty"`
	Managed            *bool   `json:"managed,omitempty"`
	Name               string  `json:"name"`
	Status             *string `json:"status,omitempty"`
	SupportsCustomHost bool    `json:"supports_custom_host"`
	TokenLabel         string  `json:"token_label"`
	TokenPlaceholder   *string `json:"token_placeholder,omitempty"`
	TokenUrl           *string `json:"token_url,omitempty"`
	Warning            *bool   `json:"warning,omitempty"`
}

type GitConnectionStatus string

const (
	Connected    GitConnectionStatus = "connected"
	ExpiringSoon GitConnectionStatus = "expiring_soon"
	Expired      GitConnectionStatus = "expired"
	Invalid      GitConnectionStatus = "invalid"
	Unverified   GitConnectionStatus = "unverified"
	Managed      GitConnectionStatus = "managed"
)

var gitConnectionStatusValues = []GitConnectionStatus{Connected, ExpiringSoon, Expired, Invalid, Unverified, Managed}

// Valid reports whether the value is a known GitConnectionStatus.
func (v GitConnectionStatus) Valid() bool { return slices.Contains(gitConnectionStatusValues, v) }

func (GitConnectionStatus) Schema(r huma.Registry) *huma.Schema {
	s := rest.EnumSchema(gitConnectionStatusValues)
	return rest.NamedSchema(r, "GitConnectionStatus", s)
}

type GitConnection struct {
	Default             bool                `json:"default"`
	EnvironmentVariable *string             `json:"environment_variable,omitempty"`
	ExpiresAt           *time.Time          `json:"expires_at,omitempty"`
	Host                *string             `json:"host,omitempty"`
	Login               *string             `json:"login,omitempty"`
	Managed             bool                `json:"managed"`
	Name                string              `json:"name"`
	Problem             *string             `json:"problem,omitempty"`
	Provider            string              `json:"provider"`
	Scopes              *[]string           `json:"scopes,omitempty"`
	Status              GitConnectionStatus `json:"status"`
	StatusLabel         *string             `json:"status_label,omitempty"`
	TokenHint           *string             `json:"token_hint,omitempty"`
	UpdatedAt           time.Time           `json:"updated_at"`
	Warning             bool                `json:"warning"`
}

type GitConnectionList struct {
	Connections []GitConnection          `json:"connections"`
	Providers   []GitProviderCatalogItem `json:"providers"`
}

type UpsertGitConnectionInput struct {
	Host  *string `json:"host,omitempty" example:"github.com"`
	Token string  `json:"token" minLength:"1" example:"YOUR_ACCESS_TOKEN"`
}

type UpdateGitConnectionInput struct {
	Default bool `json:"default" example:"true"`
}
