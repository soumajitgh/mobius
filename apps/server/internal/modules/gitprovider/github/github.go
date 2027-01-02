package github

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

const githubHost = "github.com"

// GitHubRequiredScopes are the classic token scopes Mobius requires. The repo
// scope covers cloning today and pushing branches and opening pull requests
// later, so a saved token does not need replacing when those arrive.
var RequiredScopes = []string{"repo"}

// Prefixes of GitHub tokens that are not classic personal access tokens.
var githubOtherTokens = []string{"github_pat_", "gho_", "ghu_", "ghs_", "ghr_"}

// GitHubProvider supports github.com with classic personal access tokens.
// Fine-grained tokens are refused because their permissions cannot be read
// back from the API, so Mobius could not confirm they allow pushing.
type Provider struct {
	client *http.Client
	// APIBase is the REST API root. Tests replace it.
	APIBase  string
	listings *gitprovider.RepoListings
}

func New(client *http.Client) *Provider {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &Provider{client: client, APIBase: "https://api.github.com", listings: &gitprovider.RepoListings{}}
}

func (*Provider) Kind() gitprovider.Kind { return gitprovider.GitHub }
func (*Provider) Name() string           { return "GitHub" }
func (*Provider) Host() string           { return githubHost }

var githubSegment = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

func (*Provider) ParseRepository(remote *url.URL) (gitprovider.Repository, error) {
	parts := strings.Split(strings.Trim(remote.Path, "/"), "/")
	if len(parts) != 2 {
		return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
	}
	repo := gitprovider.Repository{Owner: parts[0], Name: strings.TrimSuffix(parts[1], ".git")}
	for _, part := range []string{repo.Owner, repo.Name} {
		if !githubSegment.MatchString(part) || part == "." || part == ".." {
			return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
		}
	}
	return repo, nil
}

func (g *Provider) Verify(ctx context.Context, token string) (gitprovider.Account, error) {
	for _, prefix := range githubOtherTokens {
		if strings.HasPrefix(token, prefix) {
			return gitprovider.Account{}, gitprovider.ErrTokenType
		}
	}
	var user struct {
		ID    json.Number `json:"id"`
		Login string      `json:"login"`
	}
	header, err := g.get(ctx, token, "/user", &user)
	if errors.Is(err, gitprovider.ErrRepositoryAccess) {
		return gitprovider.Account{}, gitprovider.ErrRejected
	}
	if err != nil {
		return gitprovider.Account{}, err
	}
	if user.Login == "" {
		return gitprovider.Account{}, gitprovider.ErrUnavailable
	}
	// GitHub sends X-OAuth-Scopes, possibly empty, only for classic tokens.
	granted := header.Values("X-OAuth-Scopes")
	if granted == nil {
		return gitprovider.Account{}, gitprovider.ErrTokenType
	}
	account := gitprovider.Account{ID: user.ID.String(), Login: user.Login}
	for _, scope := range strings.Split(strings.Join(granted, ","), ",") {
		if scope = strings.TrimSpace(scope); scope != "" {
			account.Scopes = append(account.Scopes, scope)
		}
	}
	var missing []string
	for _, scope := range RequiredScopes {
		if !slices.Contains(account.Scopes, scope) {
			missing = append(missing, scope)
		}
	}
	if len(missing) > 0 {
		return gitprovider.Account{}, &gitprovider.MissingScopesError{Scopes: missing}
	}
	if raw := header.Get("GitHub-Authentication-Token-Expiration"); raw != "" {
		for _, layout := range []string{"2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700"} {
			if at, err := time.Parse(layout, raw); err == nil {
				at = at.UTC()
				account.ExpiresAt = &at
				break
			}
		}
	}
	return account, nil
}

func (g *Provider) Repository(ctx context.Context, token string, repo gitprovider.Repository) (gitprovider.RepositoryInfo, error) {
	var body struct {
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
		Permissions   struct {
			Pull bool `json:"pull"`
			Push bool `json:"push"`
		} `json:"permissions"`
	}
	_, err := g.get(ctx, token, "/repos/"+url.PathEscape(repo.Owner)+"/"+url.PathEscape(repo.Name), &body)
	if err != nil {
		return gitprovider.RepositoryInfo{}, err
	}
	// Public repositories omit permissions for tokens without access to them.
	if body.Private && !body.Permissions.Pull {
		return gitprovider.RepositoryInfo{}, gitprovider.ErrRepositoryAccess
	}
	return gitprovider.RepositoryInfo{DefaultBranch: body.DefaultBranch, Private: body.Private, CanPush: body.Permissions.Push}, nil
}

// AuthHeader uses Basic authentication, which Git sends on the first request.
func (*Provider) AuthHeader(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

var (
	_ gitprovider.SandboxCredentials = (*Provider)(nil)
	_ gitprovider.IdentityFormatter  = (*Provider)(nil)
	_ gitprovider.PullRequestPrompt  = (*Provider)(nil)
)

func (*Provider) SandboxSecrets(token string) []secretstore.ResolvedSecret {
	return []secretstore.ResolvedSecret{
		{
			Name:        "GITHUB_TOKEN",
			Value:       token,
			Description: "GitHub access token for git and API operations",
			Origin:      "gitprovider",
			Redact:      true,
		},
		{
			Name:        "GH_TOKEN",
			Value:       token,
			Description: "GitHub CLI access token",
			Origin:      "gitprovider",
			Redact:      true,
		},
	}
}

func (*Provider) GitAuth() gitprovider.GitAuthSpec {
	return gitprovider.GitAuthSpec{Username: "x-access-token", TokenEnv: "GITHUB_TOKEN"}
}

func (*Provider) GitIdentity(login string) (name, email string) {
	if login == "" {
		return "", ""
	}
	return login, login + "@users.noreply.github.com"
}

func (g *Provider) get(ctx context.Context, token, path string, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.APIBase+path, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", gitprovider.ErrUnavailable, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "mobius")
	resp, err := g.client.Do(req)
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
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
		return nil, gitprovider.ErrUnavailable
	}
	return resp.Header, nil
}
