package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

// Browsable reports whether a provider can list repositories for the picker.
func (s *Service) Browsable(kind Kind) bool {
	provider, err := s.registry.Get(kind)
	if err != nil {
		return false
	}
	_, ok := provider.(RepositoryBrowser)
	return ok
}

// browser returns a host-scoped browsable provider and the owner's usable token for it.
func (s *Service) browser(ctx context.Context, owner uuid.UUID, kind Kind) (Provider, RepositoryBrowser, string, error) {
	provider, err := s.registry.Get(kind)
	if err != nil {
		return nil, nil, "", err
	}
	if _, ok := provider.(RepositoryBrowser); !ok {
		return nil, nil, "", ErrUnsupported
	}
	scoped, token, _, err := s.tokenFor(ctx, owner, provider)
	if err != nil {
		return nil, nil, "", err
	}
	browser, ok := scoped.(RepositoryBrowser)
	if !ok {
		return nil, nil, "", ErrUnsupported
	}
	return scoped, browser, token, nil
}

// Repositories lists repositories the owner's token for a provider can read,
// best match first. It returns ErrNotConnected without a usable token and
// ErrUnsupported for a provider that cannot list repositories.
func (s *Service) Repositories(ctx context.Context, owner uuid.UUID, kind Kind, query string, limit int) ([]RepositorySummary, error) {
	_, browser, token, err := s.browser(ctx, owner, kind)
	if err != nil {
		return nil, err
	}
	return browser.Repositories(ctx, token, query, limit)
}

// LookupRepository resolves a provider path such as owner/name and checks
// that the owner's token can read it.
func (s *Service) LookupRepository(ctx context.Context, owner uuid.UUID, kind Kind, path string) (RepositorySummary, error) {
	provider, browser, token, err := s.browser(ctx, owner, kind)
	if err != nil {
		return RepositorySummary{}, err
	}
	repo, err := provider.ParseRepository(&url.URL{Path: "/" + strings.Trim(path, "/")})
	if err != nil {
		return RepositorySummary{}, err
	}
	info, err := provider.Repository(ctx, token, repo)
	if err != nil {
		return RepositorySummary{}, err
	}
	return RepositorySummary{Repository: repo, CloneURL: browser.CloneURL(repo), DefaultBranch: info.DefaultBranch, Private: info.Private}, nil
}

// RepositoryAuth returns Git credentials for an HTTPS remote on a connected
// provider's host, after checking that the token can read the repository. It
// returns nil without error when no connection matches, so public repositories
// on any host clone anonymously.
func (s *Service) RepositoryAuth(ctx context.Context, owner uuid.UUID, remote string) (*HTTPAuth, error) {
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, nil
	}
	provider, token, managed, err := s.token(ctx, owner, strings.ToLower(u.Host))
	if errors.Is(err, ErrNotConnected) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	repo, err := provider.ParseRepository(u)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", provider.Name(), err)
	}
	if _, err := provider.Repository(ctx, token, repo); err != nil {
		switch {
		case errors.Is(err, ErrRejected):
			fix := "replace it under Settings > Git providers"
			if managed {
				fix = "update " + EnvironmentVariable(provider.Kind()) + " and restart the server"
			}
			return nil, fmt.Errorf("%s rejected the saved token; %s: %w", provider.Name(), fix, err)
		case errors.Is(err, ErrRepositoryAccess):
			return nil, fmt.Errorf("the saved %s token cannot read %s: %w", provider.Name(), repo, err)
		default:
			return nil, fmt.Errorf("check %s access to %s: %w", provider.Name(), repo, err)
		}
	}
	return &HTTPAuth{URL: remote, Header: provider.AuthHeader(token)}, nil
}
