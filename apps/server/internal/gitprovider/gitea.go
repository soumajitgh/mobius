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

	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
)

const giteaDefaultHost = "gitea.com"

// GiteaProvider supports gitea.com and self-hosted Gitea or Forgejo instances
// using personal access tokens.
type GiteaProvider struct {
	client *http.Client
	host   string
	// APIBase is the Gitea REST v1 API root. Tests replace it.
	APIBase  string
	listings *repoListings
}

func NewGitea(client *http.Client) *GiteaProvider {
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	return &GiteaProvider{
		client:   client,
		host:     giteaDefaultHost,
		APIBase:  "https://" + giteaDefaultHost + "/api/v1",
		listings: &repoListings{},
	}
}

func (*GiteaProvider) Kind() Kind   { return Gitea }
func (*GiteaProvider) Name() string { return "Gitea" }

func (g *GiteaProvider) Host() string {
	if g.host != "" {
		return g.host
	}
	return giteaDefaultHost
}

func (g *GiteaProvider) WithHost(rawHost string) (Provider, error) {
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
	return &GiteaProvider{
		client:   g.client,
		host:     normalized,
		APIBase:  "https://" + normalized + "/api/v1",
		listings: listings,
	}, nil
}

var giteaSegment = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)

func (*GiteaProvider) ParseRepository(remote *url.URL) (Repository, error) {
	parts := strings.Split(strings.Trim(remote.Path, "/"), "/")
	if len(parts) != 2 {
		return Repository{}, ErrInvalidRemote
	}
	repo := Repository{Owner: parts[0], Name: strings.TrimSuffix(parts[1], ".git")}
	for _, part := range []string{repo.Owner, repo.Name} {
		if !giteaSegment.MatchString(part) || part == "." || part == ".." {
			return Repository{}, ErrInvalidRemote
		}
	}
	return repo, nil
}

func (g *GiteaProvider) Verify(ctx context.Context, token string) (Account, error) {
	var user struct {
		ID       json.Number `json:"id"`
		Login    string      `json:"login"`
		Username string      `json:"username"`
	}
	header, err := g.get(ctx, token, "/user", &user)
	if errors.Is(err, ErrRepositoryAccess) {
		return Account{}, ErrRejected
	}
	if err != nil {
		return Account{}, err
	}
	login := user.Login
	if login == "" {
		login = user.Username
	}
	if login == "" {
		return Account{}, ErrUnavailable
	}
	account := Account{ID: user.ID.String(), Login: login}
	for _, scope := range strings.Split(strings.Join(header.Values("X-OAuth-Scopes"), ","), ",") {
		if scope = strings.TrimSpace(scope); scope != "" {
			account.Scopes = append(account.Scopes, scope)
		}
	}
	return account, nil
}

func (g *GiteaProvider) Repository(ctx context.Context, token string, repo Repository) (RepositoryInfo, error) {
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
	if body.Private && !body.Permissions.Pull {
		return RepositoryInfo{}, ErrRepositoryAccess
	}
	return RepositoryInfo{
		DefaultBranch: body.DefaultBranch,
		Private:       body.Private,
		CanPush:       body.Permissions.Push,
	}, nil
}

// AuthHeader uses Basic authentication with x-access-token as username and the
// personal access token as password, which Gitea accepts over HTTPS Git.
func (*GiteaProvider) AuthHeader(token string) string {
	return "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte("x-access-token:"+token))
}

var (
	_ Provider           = (*GiteaProvider)(nil)
	_ HostConfigurable   = (*GiteaProvider)(nil)
	_ RepositoryBrowser  = (*GiteaProvider)(nil)
	_ PullRequestReader  = (*GiteaProvider)(nil)
	_ PullRequestPrompt  = (*GiteaProvider)(nil)
	_ SandboxCredentials = (*GiteaProvider)(nil)
	_ IdentityFormatter  = (*GiteaProvider)(nil)
)

func (*GiteaProvider) SandboxSecrets(token string) []secretstore.ResolvedSecret {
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

func (*GiteaProvider) GitAuth() GitAuthSpec {
	return GitAuthSpec{Username: "x-access-token", TokenEnv: "GITEA_TOKEN"}
}

func (g *GiteaProvider) GitIdentity(login string) (name, email string) {
	if login == "" {
		return "", ""
	}
	return login, login + "@noreply." + hostWithoutPort(g.Host())
}

func (g *GiteaProvider) apiBase() string {
	if g.APIBase != "" {
		return strings.TrimRight(g.APIBase, "/")
	}
	return "https://" + g.Host() + "/api/v1"
}

func (g *GiteaProvider) get(ctx context.Context, token, path string, out any) (http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.apiBase()+path, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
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
