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
	"strings"
	"time"
)

const githubHost = "github.com"

// GitHubProvider supports github.com and GitHub Enterprise Server with
// classic or fine-grained personal access tokens.
type GitHubProvider struct {
	client *http.Client
	// APIBase returns the REST API root for a host. Tests replace it.
	APIBase func(host string) string
}

func NewGitHub(client *http.Client) *GitHubProvider {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &GitHubProvider{client: client, APIBase: githubAPIBase}
}

func githubAPIBase(host string) string {
	if host == githubHost {
		return "https://api.github.com"
	}
	return "https://" + host + "/api/v3"
}

func (*GitHubProvider) Kind() Kind          { return GitHub }
func (*GitHubProvider) Name() string        { return "GitHub" }
func (*GitHubProvider) DefaultHost() string { return githubHost }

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

func (g *GitHubProvider) Verify(ctx context.Context, host, token string) (Account, error) {
	var user struct {
		Login string `json:"login"`
	}
	header, err := g.get(ctx, host, token, "/user", &user)
	if errors.Is(err, ErrRepositoryAccess) {
		return Account{}, ErrRejected
	}
	if err != nil {
		return Account{}, err
	}
	if user.Login == "" {
		return Account{}, ErrUnavailable
	}
	account := Account{Login: user.Login}
	for _, scope := range strings.Split(header.Get("X-OAuth-Scopes"), ",") {
		if scope = strings.TrimSpace(scope); scope != "" {
			account.Scopes = append(account.Scopes, scope)
		}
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

func (g *GitHubProvider) Repository(ctx context.Context, host, token string, repo Repository) (RepositoryInfo, error) {
	var body struct {
		DefaultBranch string `json:"default_branch"`
		Private       bool   `json:"private"`
		Permissions   struct {
			Pull bool `json:"pull"`
			Push bool `json:"push"`
		} `json:"permissions"`
	}
	_, err := g.get(ctx, host, token, "/repos/"+url.PathEscape(repo.Owner)+"/"+url.PathEscape(repo.Name), &body)
	if err != nil {
		return RepositoryInfo{}, err
	}
	// Public repositories omit permissions for tokens without access to them.
	if body.Private && !body.Permissions.Pull {
		return RepositoryInfo{}, ErrRepositoryAccess
	}
	return RepositoryInfo{DefaultBranch: body.DefaultBranch, Private: body.Private, CanPush: body.Permissions.Push}, nil
}

// AuthHeader uses Basic authentication, which Git sends on the first request
// and GitHub accepts for both classic and fine-grained tokens.
func (*GitHubProvider) AuthHeader(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

func (g *GitHubProvider) get(ctx context.Context, host, token, path string, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.APIBase(host)+path, nil)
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
