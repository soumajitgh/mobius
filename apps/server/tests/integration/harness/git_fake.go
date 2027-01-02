package harness

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
)

// fakeGitTokenPrefix starts every token FakeGitProvider accepts. The rest of
// the token is the login of the account it belongs to.
const fakeGitTokenPrefix = "fake-git-token-"

// FakeGitProvider implements gitprovider.Provider for github.com without
// calling the GitHub API. Every App uses it unless WithGitProviders replaces it.
// Connect accounts with App.SeedGitConnection or FakeGitToken.
type FakeGitProvider struct{}

var _ gitprovider.Provider = (*FakeGitProvider)(nil)

func NewFakeGitProvider() *FakeGitProvider {
	return &FakeGitProvider{}
}

// FakeGitToken returns an access token that FakeGitProvider resolves to login.
func FakeGitToken(login string) string { return fakeGitTokenPrefix + login }

// offlineClient refuses every request, so an adapter a test did not point at a
// local server fails instead of calling a real provider.
var offlineClient = &http.Client{Transport: refuseRequests{}}

type refuseRequests struct{}

func (refuseRequests) RoundTrip(r *http.Request) (*http.Response, error) {
	return nil, fmt.Errorf("integration tests must not call %s", r.URL.Host)
}

func (p *FakeGitProvider) Kind() gitprovider.Kind { return gitprovider.GitHub }

func (p *FakeGitProvider) Name() string { return "GitHub" }

func (p *FakeGitProvider) Host() string { return "github.com" }

func (p *FakeGitProvider) ParseRepository(remote *url.URL) (gitprovider.Repository, error) {
	owner, name, ok := strings.Cut(strings.Trim(remote.Path, "/"), "/")
	name = strings.TrimSuffix(name, ".git")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return gitprovider.Repository{}, gitprovider.ErrInvalidRemote
	}
	return gitprovider.Repository{Owner: owner, Name: name}, nil
}

func (p *FakeGitProvider) Verify(_ context.Context, token string) (gitprovider.Account, error) {
	login, ok := strings.CutPrefix(token, fakeGitTokenPrefix)
	if !ok || login == "" {
		return gitprovider.Account{}, gitprovider.ErrRejected
	}
	return gitprovider.Account{ID: "id-" + login, Login: login}, nil
}

func (p *FakeGitProvider) Repository(ctx context.Context, token string, _ gitprovider.Repository) (gitprovider.RepositoryInfo, error) {
	if _, err := p.Verify(ctx, token); err != nil {
		return gitprovider.RepositoryInfo{}, err
	}
	return gitprovider.RepositoryInfo{DefaultBranch: "main", CanPush: true}, nil
}

func (p *FakeGitProvider) AuthHeader(token string) string { return "Authorization: Bearer " + token }
