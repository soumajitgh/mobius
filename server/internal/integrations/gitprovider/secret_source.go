package gitprovider

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/platform/secretstore"
)

// SecretSource returns a secretstore.Source that dynamically resolves the
// owner's connected Git provider token for a session's repository (delegating
// variable names to providers implementing SandboxCredentials). When no
// provider matches or none is connected, it returns no secrets without error.
func (s *Service) SecretSource() secretstore.Source {
	return secretstore.SourceFunc(func(ctx context.Context, req secretstore.ResolveRequest) ([]secretstore.ResolvedSecret, error) {
		if req.OwnerID == uuid.Nil {
			return nil, nil
		}
		provider, token, err := s.resolveProviderToken(ctx, req.OwnerID, req.RepositoryURL)
		if err != nil || provider == nil || token == "" {
			return nil, err
		}
		creds, ok := provider.(SandboxCredentials)
		if !ok {
			return nil, nil
		}
		return creds.SandboxSecrets(token), nil
	})
}

// SandboxGitAuth returns the GIT_ASKPASS username and token variable for the
// connected provider matching remote (or the owner's default provider when
// remote is empty). Returns (nil, nil) when no matching provider has sandbox
// credentials connected.
func (s *Service) SandboxGitAuth(ctx context.Context, owner uuid.UUID, remote string) (*GitAuthSpec, error) {
	if owner == uuid.Nil {
		return nil, nil
	}
	provider, token, err := s.resolveProviderToken(ctx, owner, remote)
	if err != nil || provider == nil || token == "" {
		return nil, err
	}
	creds, ok := provider.(SandboxCredentials)
	if !ok {
		return nil, nil
	}
	spec := creds.GitAuth()
	if spec.TokenEnv == "" {
		return nil, nil
	}
	return &spec, nil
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
	def, err := s.DefaultProvider(ctx, owner)
	if err != nil || def == "" {
		return nil, "", err
	}
	provider, err := s.registry.Get(def)
	if err != nil {
		return nil, "", nil
	}
	scoped, token, _, err := s.tokenFor(ctx, owner, provider)
	if errors.Is(err, ErrNotConnected) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return scoped, token, nil
}

// GitIdentity returns a fallback commit author name and email for the owner's
// connected Git provider matching remote (including custom self-hosted hosts),
// or empty strings when unavailable.
func (s *Service) GitIdentity(ctx context.Context, owner uuid.UUID, remote string) (name, email string) {
	if owner == uuid.Nil || remote == "" {
		return "", ""
	}
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", ""
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT provider, host, account_login FROM git_provider_tokens WHERE owner_id=? AND status!=?",
		owner.String(), StatusInvalid,
	)
	if err != nil {
		return "", ""
	}
	defer rows.Close()
	for rows.Next() {
		var kind, storedHost, login string
		if err := rows.Scan(&kind, &storedHost, &login); err != nil {
			return "", ""
		}
		if login == "" {
			continue
		}
		p, err := s.registry.Get(Kind(kind))
		if err != nil {
			continue
		}
		effectiveHost := p.Host()
		if storedHost != "" {
			effectiveHost = storedHost
		}
		if !strings.EqualFold(effectiveHost, u.Host) {
			continue
		}
		scoped, _, err := scopeProvider(p, storedHost)
		if err != nil {
			continue
		}
		if formatter, ok := scoped.(IdentityFormatter); ok {
			return formatter.GitIdentity(login)
		}
		return login, ""
	}
	return "", ""
}
