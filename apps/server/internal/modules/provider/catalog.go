// Package provider coordinates the unified Git and LLM provider catalog and
// asynchronous subscription sign-in sessions.
package provider

import (
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	gitgithub "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/github"
	gitgitlab "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/gitlab"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/providers"
)

// GitCatalogEntry describes one Git hosting provider in the catalog.
type GitCatalogEntry struct {
	ID               string
	Name             string
	DefaultHost      string
	HostPlaceholder  string
	TokenLabel       string
	TokenPlaceholder string
	TokenURL         string
}

// LLMCatalogEntry describes one LLM provider in the catalog.
type LLMCatalogEntry struct {
	ID          string
	Name        string
	Method      string
	SignInLabel string
	LocalOnly   bool
	KeyURL      string
}

// GitCatalog lists the Git providers exposed in the unified catalog.
var GitCatalog = []GitCatalogEntry{
	{
		ID:               string(gitprovider.GitHub),
		Name:             "GitHub",
		DefaultHost:      "github.com",
		TokenLabel:       "Classic personal access token",
		TokenPlaceholder: "ghp_…",
		TokenURL:         "https://github.com/settings/tokens/new?description=Mobius&scopes=" + strings.Join(gitgithub.RequiredScopes, ","),
	},
	{
		ID:               string(gitprovider.GitLab),
		Name:             "GitLab",
		DefaultHost:      "gitlab.com",
		HostPlaceholder:  "gitlab.com",
		TokenLabel:       "Personal access token",
		TokenPlaceholder: "glpat-…",
		TokenURL:         "https://gitlab.com/-/user_settings/personal_access_tokens?name=Mobius&scopes=" + strings.Join(gitgitlab.RequiredScopes, ","),
	},
	{
		ID:               string(gitprovider.Gitea),
		Name:             "Gitea",
		DefaultHost:      "gitea.com",
		HostPlaceholder:  "gitea.com",
		TokenLabel:       "Personal access token",
		TokenPlaceholder: "Access token",
		TokenURL:         "https://gitea.com/user/settings/applications",
	},
	{ID: "bitbucket", Name: "Bitbucket", TokenLabel: "Personal access token"},
	{ID: "azure_devops", Name: "Azure DevOps", TokenLabel: "Personal access token"},
}

// LLMCatalog lists the LLM providers exposed in the unified catalog.
var LLMCatalog = []LLMCatalogEntry{
	{ID: llm.ProviderChatGPT, Name: "ChatGPT subscription", Method: "subscription", SignInLabel: "ChatGPT", LocalOnly: true},
	{ID: llm.ProviderClaude, Name: "Claude subscription", Method: "subscription", SignInLabel: "Claude"},
	{ID: llm.ProviderAntigravity, Name: "Antigravity subscription", Method: "subscription", SignInLabel: "Google"},
	{ID: providers.OpenAI, Name: "OpenAI API", Method: "api_key", KeyURL: "https://platform.openai.com/api-keys"},
	{ID: providers.Anthropic, Name: "Anthropic API", Method: "api_key", KeyURL: "https://console.anthropic.com/settings/keys"},
	{ID: providers.Gemini, Name: "Google Gemini API", Method: "api_key", KeyURL: "https://aistudio.google.com/apikey"},
	{ID: providers.OpenRouter, Name: "OpenRouter API", Method: "api_key", KeyURL: "https://openrouter.ai/keys"},
}

// FindLLMCatalogEntry looks up an LLM provider by catalog ID.
func FindLLMCatalogEntry(id string) (LLMCatalogEntry, bool) {
	for _, entry := range LLMCatalog {
		if entry.ID == id {
			return entry, true
		}
	}
	return LLMCatalogEntry{}, false
}

// FindGitCatalogEntry looks up a Git provider by catalog ID.
func FindGitCatalogEntry(id string) (GitCatalogEntry, bool) {
	for _, entry := range GitCatalog {
		if entry.ID == id {
			return entry, true
		}
	}
	return GitCatalogEntry{}, false
}

// Category returns "git", "llm", or "" if id is not in the static catalog.
func Category(id string) string {
	if _, ok := FindGitCatalogEntry(id); ok {
		return "git"
	}
	if _, ok := FindLLMCatalogEntry(id); ok {
		return "llm"
	}
	return ""
}
