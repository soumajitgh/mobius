package gitea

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
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
)

const giteaDefaultHost = "gitea.com"

// GiteaProvider supports gitea.com and self-hosted Gitea or Forgejo instances
// using personal access tokens.
type Provider struct {
	client *http.Client
	host   string
	// APIBase is the Gitea REST v1 API root. Tests replace it.
	APIBase  string
	listings *gitprovider.RepoListings
}

func New(client *http.Client) *Provider {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &Provider{
		client:   client,
		host:     giteaDefaultHost,
		APIBase:  "https://" + giteaDefaultHost + "/api/v1",
		listings: &gitprovider.RepoListings{},
	}
}

func (*Provider) Kind() gitprovider.Kind { return gitprovider.Gitea }
func (*Provider) Name() string           { return "Gitea" }

func (g *Provider) Host() string {
	if g.host != "" {
		return g.host
	}
	return giteaDefaultHost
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
		APIBase:  "https://" + normalized + "/api/v1",
		listings: listings,
	}, nil
}

var giteaSegment = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

func (*Provider) ParseRepository(remote *url.URL) (gitprovider.Repository, error) {
	parts := strings.Split(strings.Trim(remote.Path, "/"), "/")
	if len(parts) != 2 {
		return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
	}
	repo := gitprovider.Repository{Owner: parts[0], Name: strings.TrimSuffix(parts[1], ".git")}
	for _, part := range []string{repo.Owner, repo.Name} {
		if !giteaSegment.MatchString(part) || part == "." || part == ".." {
			return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
		}
	}
	return repo, nil
}

func (g *Provider) Verify(ctx context.Context, token string) (gitprovider.Account, error) {
	var user struct {
		ID       json.Number `json:"id"`
		Login    string      `json:"login"`
		Username string      `json:"username"`
	}
	header, err := g.get(ctx, token, "/user", &user)
	if errors.Is(err, gitprovider.ErrRepositoryAccess) {
		return gitprovider.Account{}, gitprovider.ErrRejected
	}
	if err != nil {
		return gitprovider.Account{}, err
	}
	login := user.Login
	if login == "" {
		login = user.Username
	}
	if login == "" {
		return gitprovider.Account{}, gitprovider.ErrUnavailable
	}
	account := gitprovider.Account{ID: user.ID.String(), Login: login}
	for _, scope := range strings.Split(strings.Join(header.Values("X-OAuth-Scopes"), ","), ",") {
		if scope = strings.TrimSpace(scope); scope != "" {
			account.Scopes = append(account.Scopes, scope)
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
	if body.Private && !body.Permissions.Pull {
		return gitprovider.RepositoryInfo{}, gitprovider.ErrRepositoryAccess
	}
	return gitprovider.RepositoryInfo{
		DefaultBranch: body.DefaultBranch,
		Private:       body.Private,
		CanPush:       body.Permissions.Push,
	}, nil
}

// AuthHeader uses Basic authentication with x-access-token as username and the
// personal access token as password, which Gitea accepts over HTTPS Git.
func (*Provider) AuthHeader(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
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
			Name:        "GITEA_TOKEN",
			Value:       token,
			Description: "Gitea access token for git and API operations",
			Origin:      "gitprovider",
			Redact:      true,
		},
	}
}

func (*Provider) GitAuth() gitprovider.GitAuthSpec {
	return gitprovider.GitAuthSpec{Username: "x-access-token", TokenEnv: "GITEA_TOKEN"}
}

func (g *Provider) GitIdentity(login string) (name, email string) {
	if login == "" {
		return "", ""
	}
	return login, login + "@noreply." + gitprovider.HostWithoutPort(g.Host())
}

func (g *Provider) apiBase() string {
	if g.APIBase != "" {
		return strings.TrimRight(g.APIBase, "/")
	}
	return "https://" + g.Host() + "/api/v1"
}

func (g *Provider) get(ctx context.Context, token, path string, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.apiBase()+path, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", gitprovider.ErrUnavailable, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "token "+token)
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
