package gitprovider

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
var GitLabRequiredScopes = []string{"api"}

// GitLabProvider supports gitlab.com and self-hosted GitLab instances using
// personal access tokens.
type GitLabProvider struct {
	client *http.Client
	host   string
	// APIBase is the GitLab REST v4 API root. Tests replace it.
	APIBase  string
	listings *repoListings
}

func NewGitLab(client *http.Client) *GitLabProvider {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &GitLabProvider{
		client:   client,
		host:     gitlabDefaultHost,
		APIBase:  "https://" + gitlabDefaultHost + "/api/v4",
		listings: &repoListings{},
	}
}

func (*GitLabProvider) Kind() Kind   { return GitLab }
func (*GitLabProvider) Name() string { return "GitLab" }

func (g *GitLabProvider) Host() string {
	if g.host != "" {
		return g.host
	}
	return gitlabDefaultHost
}

func (g *GitLabProvider) WithHost(rawHost string) (Provider, error) {
	normalized, err := NormalizeHost(rawHost)
	if err != nil {
		return nil, err
	}
	if normalized == "" || strings.EqualFold(normalized, g.Host()) {
		return g, nil
	}
	listings := g.listings
	if listings == nil {
		listings = &repoListings{}
	}
	return &GitLabProvider{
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

func (*GitLabProvider) ParseRepository(remote *url.URL) (Repository, error) {
	trimmed := strings.Trim(remote.Path, "/")
	if trimmed == "" {
		return Repository{}, ErrInvalidRemote
	}
	parts := strings.Split(trimmed, "/")
	if len(parts) < 2 || len(parts) > 21 {
		return Repository{}, ErrInvalidRemote
	}
	name := strings.TrimSuffix(parts[len(parts)-1], ".git")
	parts[len(parts)-1] = name
	for _, part := range parts {
		if !gitlabSegment.MatchString(part) || part == "." || part == ".." ||
			strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".") ||
			strings.HasSuffix(part, ".git") || strings.HasSuffix(part, ".atom") {
			return Repository{}, ErrInvalidRemote
		}
	}
	return Repository{
		Owner: strings.Join(parts[:len(parts)-1], "/"),
		Name:  name,
	}, nil
}

func (g *GitLabProvider) Verify(ctx context.Context, token string) (Account, error) {
	var user struct {
		ID       json.Number `json:"id"`
		Username string      `json:"username"`
	}
	_, err := g.get(ctx, token, "/user", &user)
	if errors.Is(err, ErrRepositoryAccess) {
		return Account{}, ErrRejected
	}
	if err != nil {
		return Account{}, err
	}
	if user.Username == "" {
		return Account{}, ErrUnavailable
	}
	account := Account{ID: user.ID.String(), Login: user.Username}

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
			return Account{}, ErrRejected
		}
		for _, scope := range pat.Scopes {
			if scope = strings.TrimSpace(scope); scope != "" {
				account.Scopes = append(account.Scopes, scope)
			}
		}
		if len(account.Scopes) > 0 {
			var missing []string
			for _, req := range GitLabRequiredScopes {
				if !slices.Contains(account.Scopes, req) {
					missing = append(missing, req)
				}
			}
			if len(missing) > 0 {
				return Account{}, &MissingScopesError{Scopes: missing}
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
	case errors.Is(patErr, ErrRejected):
		return Account{}, ErrRejected
	case errors.Is(patErr, ErrRepositoryAccess):
		// Endpoint not present or token is not a PAT (e.g. older GitLab).
	}
	return account, nil
}

func (g *GitLabProvider) Repository(ctx context.Context, token string, repo Repository) (RepositoryInfo, error) {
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
		return RepositoryInfo{}, err
	}
	accessLevel := 0
	if body.Permissions.ProjectAccess != nil && body.Permissions.ProjectAccess.AccessLevel > accessLevel {
		accessLevel = body.Permissions.ProjectAccess.AccessLevel
	}
	if body.Permissions.GroupAccess != nil && body.Permissions.GroupAccess.AccessLevel > accessLevel {
		accessLevel = body.Permissions.GroupAccess.AccessLevel
	}
	// GitLab access levels: 10 Guest, 20 Reporter, 30 Developer (push), 40 Maintainer, 50 Owner.
	return RepositoryInfo{
		DefaultBranch: body.DefaultBranch,
		Private:       body.Visibility != "public",
		CanPush:       accessLevel >= 30,
	}, nil
}

// AuthHeader uses Basic authentication with username "oauth2", which GitLab
// accepts for personal access tokens over HTTPS Git.
func (*GitLabProvider) AuthHeader(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("oauth2:"+token))
}

var (
	_ Provider           = (*GitLabProvider)(nil)
	_ HostConfigurable   = (*GitLabProvider)(nil)
	_ RepositoryBrowser  = (*GitLabProvider)(nil)
	_ PullRequestReader  = (*GitLabProvider)(nil)
	_ PullRequestPrompt  = (*GitLabProvider)(nil)
	_ SandboxCredentials = (*GitLabProvider)(nil)
	_ IdentityFormatter  = (*GitLabProvider)(nil)
)

func (*GitLabProvider) SandboxSecrets(token string) []secretstore.ResolvedSecret {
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

func (*GitLabProvider) GitAuth() GitAuthSpec {
	return GitAuthSpec{Username: "oauth2", TokenEnv: "GITLAB_TOKEN"}
}

func (g *GitLabProvider) GitIdentity(login string) (name, email string) {
	if login == "" {
		return "", ""
	}
	return login, login + "@users.noreply." + hostWithoutPort(g.Host())
}

func (g *GitLabProvider) apiBase() string {
	if g.APIBase != "" {
		return strings.TrimRight(g.APIBase, "/")
	}
	return "https://" + g.Host() + "/api/v4"
}

func (g *GitLabProvider) get(ctx context.Context, token, path string, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.apiBase()+path, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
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
		return nil, ErrUnavailable
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, ErrRejected
	case resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden:
		return nil, ErrRepositoryAccess
	case resp.StatusCode < 200 || resp.StatusCode > 299:
		return nil, ErrUnavailable
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(out); err != nil {
		return nil, ErrUnavailable
	}
	return resp.Header, nil
}
