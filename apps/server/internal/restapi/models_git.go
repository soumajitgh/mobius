package restapi

import (
	"time"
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
