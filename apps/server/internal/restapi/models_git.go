package restapi

import (
	"time"
)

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
