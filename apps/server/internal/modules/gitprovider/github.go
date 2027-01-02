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

const githubHost = "github.com"

// GitHubRequiredScopes are the classic token scopes Mobius requires. The repo
// scope covers cloning today and pushing branches and opening pull requests
// later, so a saved token does not need replacing when those arrive.
var GitHubRequiredScopes = []string{"repo"}

// Prefixes of GitHub tokens that are not classic personal access tokens.
var githubOtherTokens = []string{"github_pat_", "gho_", "ghu_", "ghs_", "ghr_"}

// GitHubProvider supports github.com with classic personal access tokens.
// Fine-grained tokens are refused because their permissions cannot be read
// back from the API, so Mobius could not confirm they allow pushing.
type GitHubProvider struct {
	client *http.Client
	// APIBase is the REST API root. Tests replace it.
	APIBase  string
	listings *repoListings
}

func NewGitHub(client *http.Client) *GitHubProvider {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &GitHubProvider{client: client, APIBase: "https://api.github.com", listings: &repoListings{}}
}

func (*GitHubProvider) Kind() Kind   { return GitHub }
func (*GitHubProvider) Name() string { return "GitHub" }
func (*GitHubProvider) Host() string { return githubHost }

var githubSegment = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

func (*GitHubProvider) ParseRepository(remote *url.URL) (Repository, error) {
	parts := strings.Split(strings.Trim(remote.Path, "/"), "/")
	if len(parts) != 2 {
		return Repository{}, ErrInvalidRemote
	}
	repo := Repository{Owner: parts[0], Name: strings.TrimSuffix(parts[1], ".git")}
	for _, part := range []string{repo.Owner, repo.Name} {
		if !githubSegment.MatchString(part) || part == "." || part == ".." {
			return Repository{}, ErrInvalidRemote
		}
	}
	return repo, nil
}

func (g *GitHubProvider) Verify(ctx context.Context, token string) (Account, error) {
	for _, prefix := range githubOtherTokens {
		if strings.HasPrefix(token, prefix) {
			return Account{}, ErrTokenType
		}
	}
	var user struct {
		ID    json.Number `json:"id"`
		Login string      `json:"login"`
	}
	header, err := g.get(ctx, token, "/user", &user)
	if errors.Is(err, ErrRepositoryAccess) {
		return Account{}, ErrRejected
	}
	if err != nil {
		return Account{}, err
	}
	if user.Login == "" {
		return Account{}, ErrUnavailable
	}
	// GitHub sends X-OAuth-Scopes, possibly empty, only for classic tokens.
	granted := header.Values("X-OAuth-Scopes")
	if granted == nil {
		return Account{}, ErrTokenType
	}
	account := Account{ID: user.ID.String(), Login: user.Login}
	for _, scope := range strings.Split(strings.Join(granted, ","), ",") {
		if scope = strings.TrimSpace(scope); scope != "" {
			account.Scopes = append(account.Scopes, scope)
		}
	}
	var missing []string
	for _, scope := range GitHubRequiredScopes {
		if !slices.Contains(account.Scopes, scope) {
			missing = append(missing, scope)
		}
	}
	if len(missing) > 0 {
		return Account{}, &MissingScopesError{Scopes: missing}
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

func (g *GitHubProvider) Repository(ctx context.Context, token string, repo Repository) (RepositoryInfo, error) {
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
		return RepositoryInfo{}, err
	}
	// Public repositories omit permissions for tokens without access to them.
	if body.Private && !body.Permissions.Pull {
		return RepositoryInfo{}, ErrRepositoryAccess
	}
	return RepositoryInfo{DefaultBranch: body.DefaultBranch, Private: body.Private, CanPush: body.Permissions.Push}, nil
}

// AuthHeader uses Basic authentication, which Git sends on the first request.
func (*GitHubProvider) AuthHeader(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

var (
	_ SandboxCredentials = (*GitHubProvider)(nil)
	_ IdentityFormatter  = (*GitHubProvider)(nil)
	_ PullRequestPrompt  = (*GitHubProvider)(nil)
)

func (*GitHubProvider) SandboxSecrets(token string) []secretstore.ResolvedSecret {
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

func (*GitHubProvider) GitAuth() GitAuthSpec {
	return GitAuthSpec{Username: "x-access-token", TokenEnv: "GITHUB_TOKEN"}
}

func (*GitHubProvider) GitIdentity(login string) (name, email string) {
	if login == "" {
		return "", ""
	}
	return login, login + "@users.noreply.github.com"
}

func (g *GitHubProvider) get(ctx context.Context, token, path string, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.APIBase+path, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "mobius")
	resp, err := g.client.Do(req)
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
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out); err != nil {
		return nil, ErrUnavailable
	}
	return resp.Header, nil
}
