package gitlab

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
)

const gitlabDefaultHost = "gitlab.com"

// GitLabRequiredScopes are the personal access token scopes Mobius requires on
// GitLab. The api scope covers browsing repositories, cloning, pushing
// branches, and reading or opening merge requests.
var RequiredScopes = []string{"api"}

// GitLabProvider supports gitlab.com and self-hosted GitLab instances using
// personal access tokens.
type Provider struct {
	client *http.Client
	host   string
	// APIBase is the GitLab REST v4 API root. Tests replace it.
	APIBase  string
	listings *gitprovider.RepoListings
}

func New(client *http.Client) *Provider {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &Provider{
		client:   client,
		host:     gitlabDefaultHost,
		APIBase:  "https://" + gitlabDefaultHost + "/api/v4",
		listings: &gitprovider.RepoListings{},
	}
}

func (*Provider) Kind() gitprovider.Kind { return gitprovider.GitLab }
func (*Provider) Name() string           { return "GitLab" }

func (g *Provider) Host() string {
	if g.host != "" {
		return g.host
	}
	return gitlabDefaultHost
}

func (g *Provider) WithHost(rawHost string) (gitprovider.Provider, error) {
	normalized, err := gitprovider.NormalizeHost(rawHost)
	if err != nil {
		return nil, err
	}
	if normalized == "" || strings.EqualFold(normalized, g.Host()) {
		return g, nil
	}
	listings := g.listings
	if listings == nil {
		listings = &gitprovider.RepoListings{}
	}
	return &Provider{
		client:   g.client,
		host:     normalized,
		APIBase:  "https://" + normalized + "/api/v4",
		listings: listings,
	}, nil
}

// GitLab allows nested groups/subgroups (up to 20 levels) followed by the
// project slug. Each segment uses letters, digits, dots, underscores, or
// hyphens and cannot start or end with a dot.
var gitlabSegment = regexp.MustCompile(`^[A-Za-z0-9._-]{1,255}$`)

func (*Provider) ParseRepository(remote *url.URL) (gitprovider.Repository, error) {
	trimmed := strings.Trim(remote.Path, "/")
	if trimmed == "" {
		return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) < 2 || len(parts) > 21 {
		return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
	}
	name := strings.TrimSuffix(parts[len(parts)-1], ".git")
	parts[len(parts)-1] = name
	for _, part := range parts {
		if !gitlabSegment.MatchString(part) || part == "." || part == ".." ||
			strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") ||
			strings.HasSuffix(part, ".git") || strings.HasSuffix(part, ".atom") {
			return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
		}
	}
	return gitprovider.Repository{
		Owner: strings.Join(parts[:len(parts)-1], "/"),
		Name:  name,
	}, nil
}

func (g *Provider) Verify(ctx context.Context, token string) (gitprovider.Account, error) {
	var user struct {
		ID       json.Number `json:"id"`
		Username string      `json:"username"`
	}
	_, err := g.get(ctx, token, "/user", &user)
	if errors.Is(err, gitprovider.ErrRepositoryAccess) {
		return gitprovider.Account{}, gitprovider.ErrRejected
	}
	if err != nil {
		return gitprovider.Account{}, err
	}
	if user.Username == "" {
		return gitprovider.Account{}, gitprovider.ErrUnavailable
	}
	account := gitprovider.Account{ID: user.ID.String(), Login: user.Username}

	// Inspect scopes and expiry when the GitLab instance supports the
	// personal_access_tokens/self endpoint (GitLab 15.6+). Older instances
	// return 404; treat that as verified without scope metadata.
	var pat struct {
		Scopes    []string `json:"scopes"`
		ExpiresAt string   `json:"expires_at"`
		Revoked   bool     `json:"revoked"`
	}
	_, patErr := g.get(ctx, token, "/personal_access_tokens/self", &pat)
	switch {
	case patErr == nil:
		if pat.Revoked {
			return gitprovider.Account{}, gitprovider.ErrRejected
		}
		for _, scope := range pat.Scopes {
			if scope = strings.TrimSpace(scope); scope != "" {
				account.Scopes = append(account.Scopes, scope)
			}
		}
		if len(account.Scopes) > 0 {
			var missing []string
			for _, req := range RequiredScopes {
				if !slices.Contains(account.Scopes, req) {
					missing = append(missing, req)
				}
			}
			if len(missing) > 0 {
				return gitprovider.Account{}, &gitprovider.MissingScopesError{Scopes: missing}
			}
		}
		if pat.ExpiresAt != "" {
			for _, layout := range []string{time.RFC3339, "2006-01-02"} {
				if at, err := time.Parse(layout, pat.ExpiresAt); err == nil {
					at = at.UTC()
					account.ExpiresAt = &at
					break
				}
			}
		}
	case errors.Is(patErr, gitprovider.ErrRejected):
		return gitprovider.Account{}, gitprovider.ErrRejected
	case errors.Is(patErr, gitprovider.ErrRepositoryAccess):
		// Endpoint not present or token is not a PAT (e.g. older GitLab).
	}
	return account, nil
}

func (g *Provider) Repository(ctx context.Context, token string, repo gitprovider.Repository) (gitprovider.RepositoryInfo, error) {
	var body struct {
		DefaultBranch string `json:"default_branch"`
		Visibility    string `json:"visibility"`
		Permissions   struct {
			ProjectAccess *struct {
				AccessLevel int `json:"access_level"`
			} `json:"project_access"`
			GroupAccess *struct {
				AccessLevel int `json:"access_level"`
			} `json:"group_access"`
		} `json:"permissions"`
	}
	_, err := g.get(ctx, token, "/projects/"+url.PathEscape(repo.String()), &body)
	if err != nil {
		return gitprovider.RepositoryInfo{}, err
	}
	accessLevel := 0
	if body.Permissions.ProjectAccess != nil && body.Permissions.ProjectAccess.AccessLevel > accessLevel {
		accessLevel = body.Permissions.ProjectAccess.AccessLevel
	}
	if body.Permissions.GroupAccess != nil && body.Permissions.GroupAccess.AccessLevel > accessLevel {
		accessLevel = body.Permissions.GroupAccess.AccessLevel
	}
	// GitLab access levels: 10 Guest, 20 Reporter, 30 Developer (push), 40 Maintainer, 50 Owner.
	return gitprovider.RepositoryInfo{
		DefaultBranch: body.DefaultBranch,
		Private:       body.Visibility != "public",
		CanPush:       accessLevel >= 30,
	}, nil
}

// AuthHeader uses Basic authentication with username "oauth2", which GitLab
// accepts for personal access tokens over HTTPS Git.
func (*Provider) AuthHeader(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:"+token))
}

var (
	_ gitprovider.Provider           = (*Provider)(nil)
	_ gitprovider.HostConfigurable   = (*Provider)(nil)
	_ gitprovider.RepositoryBrowser  = (*Provider)(nil)
	_ gitprovider.PullRequestReader  = (*Provider)(nil)
	_ gitprovider.PullRequestPrompt  = (*Provider)(nil)
	_ gitprovider.SandboxCredentials = (*Provider)(nil)
	_ gitprovider.IdentityFormatter  = (*Provider)(nil)
)

func (*Provider) SandboxSecrets(token string) []secretstore.ResolvedSecret {
	return []secretstore.ResolvedSecret{
		{
			Name:        "GITLAB_TOKEN",
			Value:       token,
			Description: "GitLab access token for git and API operations",
			Origin:      "gitprovider",
			Redact:      true,
		},
		{
			Name:        "GL_TOKEN",
			Value:       token,
			Description: "GitLab CLI access token",
			Origin:      "gitprovider",
			Redact:      true,
		},
	}
}

func (*Provider) GitAuth() gitprovider.GitAuthSpec {
	return gitprovider.GitAuthSpec{Username: "oauth2", TokenEnv: "GITLAB_TOKEN"}
}

func (g *Provider) GitIdentity(login string) (name, email string) {
	if login == "" {
		return "", ""
	}
	return login, login + "@users.noreply." + gitprovider.HostWithoutPort(g.Host())
}

func (g *Provider) apiBase() string {
	if g.APIBase != "" {
		return strings.TrimRight(g.APIBase, "/")
	}
	return "https://" + g.Host() + "/api/v4"
}

func (g *Provider) get(ctx context.Context, token, path string, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.apiBase()+path, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", gitprovider.ErrUnavailable, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("PRIVATE-TOKEN", token)
	req.Header.Set("User-Agent", "mobius")
	client := g.client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, gitprovider.ErrUnavailable
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, gitprovider.ErrRejected
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden:
		return nil, gitprovider.ErrRepositoryAccess
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return nil, gitprovider.ErrUnavailable
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out); err != nil {
		return nil, gitprovider.ErrUnavailable
	}
	return resp.Header, nil
}
