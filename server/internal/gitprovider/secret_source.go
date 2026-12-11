package gitprovider

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/secretstore"
)

// SecretSource returns a secretstore.Source that dynamically resolves the
// owner's connected Git provider token for a session's repository (for example,
// GITHUB_TOKEN and GH_TOKEN for GitHub remotes). When no provider matches or
// none is connected, it returns no secrets without error.
func (s *Service) SecretSource() secretstore.Source {
	return secretstore.SourceFunc(func(ctx context.Context, req secretstore.ResolveRequest) ([]secretstore.ResolvedSecret, error) {
		if req.OwnerID == uuid.Nil {
			return nil, nil
		}
		provider, token, err := s.resolveProviderToken(ctx, req.OwnerID, req.RepositoryURL)
		if err != nil || provider == nil || token == "" {
			return nil, err
		}
		switch provider.Kind() {
		case GitHub:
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
			}, nil
		default:
			return nil, nil
		}
	})
}

func (s *Service) resolveProviderToken(ctx context.Context, owner uuid.UUID, remote string) (Provider, string, error) {
	if remote != "" {
		u, err := url.Parse(remote)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return nil, "", nil
		}
		provider, token, _, err := s.token(ctx, owner, strings.ToLower(u.Host))
		if errors.Is(err, ErrNotConnected) {
			return nil, "", nil
		}
		if err != nil {
			return nil, "", err
		}
		return provider, token, nil
	}
	provider, err := s.registry.Get(GitHub)
	if err != nil {
		return nil, "", nil
	}
	token, _, err := s.tokenFor(ctx, owner, provider)
	if errors.Is(err, ErrNotConnected) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return provider, token, nil
}

// GitIdentity returns a commit author name and noreply email for the owner's
// connected Git provider matching remote, or empty strings when unavailable.
func (s *Service) GitIdentity(ctx context.Context, owner uuid.UUID, remote string) (name, email string) {
	if owner == uuid.Nil || remote == "" {
		return "", ""
	}
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", ""
	}
	host := strings.ToLower(u.Host)
	var kind Kind
	for _, p := range s.registry.Providers() {
		if p.Host() == host {
			kind = p.Kind()
			break
		}
	}
	if kind == "" {
		return "", ""
	}
	var login string
	err = s.db.QueryRowContext(ctx,
		"SELECT account_login FROM git_provider_tokens WHERE owner_id=? AND provider=? AND status!=?",
		owner.String(), string(kind), StatusInvalid,
	).Scan(&login)
	if errors.Is(err, sql.ErrNoRows) || err != nil || login == "" {
		return "", ""
	}
	if kind == GitHub {
		return login, login + "@users.noreply.github.com"
	}
	return login, ""
}
