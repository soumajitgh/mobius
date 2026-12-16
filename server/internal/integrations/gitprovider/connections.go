package gitprovider

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Connections lists the owner's saved provider tokens for supported providers.
func (s *Service) Connections(ctx context.Context, owner uuid.UUID) ([]Connection, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT provider, host, account_login, scopes, token_hint, expires_at, managed, status, status_reason, updated_at
		FROM git_provider_tokens WHERE owner_id=? ORDER BY provider`, owner.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Connection
	for rows.Next() {
		var c Connection
		var kind, storedHost, scopes, code, updated string
		var expires sql.NullString
		if err := rows.Scan(&kind, &storedHost, &c.Login, &scopes, &c.TokenHint, &expires, &c.Managed, &c.Status, &code, &updated); err != nil {
			return nil, err
		}
		c.Problem = problemFrom(code)
		provider, err := s.registry.Get(Kind(kind))
		if err != nil {
			continue
		}
		effectiveHost := provider.Host()
		if storedHost != "" {
			effectiveHost = storedHost
		}
		c.Provider, c.ProviderName, c.Host = provider.Kind(), provider.Name(), effectiveHost
		if scopes != "" {
			c.Scopes = strings.Split(scopes, ",")
		}
		if expires.Valid {
			at, err := time.Parse(time.RFC3339Nano, expires.String)
			if err != nil {
				return nil, err
			}
			c.ExpiresAt = &at
		}
		if c.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	def, err := s.resolveDefaultProvider(ctx, owner, out)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Default = def != "" && out[i].Provider == def
	}
	return out, nil
}

// DefaultProvider returns the owner's default connected Git provider: the one
// stored in user_settings if it is connected and usable, otherwise the first
// usable connected provider in registry order, or empty when none is connected.
func (s *Service) DefaultProvider(ctx context.Context, owner uuid.UUID) (Kind, error) {
	if owner == uuid.Nil {
		return "", nil
	}
	connections, err := s.Connections(ctx, owner)
	if err != nil {
		return "", err
	}
	for _, c := range connections {
		if c.Default {
			return c.Provider, nil
		}
	}
	return "", nil
}

func (s *Service) resolveDefaultProvider(ctx context.Context, owner uuid.UUID, connections []Connection) (Kind, error) {
	if owner == uuid.Nil || len(connections) == 0 {
		return "", nil
	}
	usable := make(map[Kind]bool, len(connections))
	for _, c := range connections {
		if c.Status != StatusInvalid {
			usable[c.Provider] = true
		}
	}
	if len(usable) == 0 {
		return "", nil
	}
	var stored string
	err := s.db.QueryRowContext(ctx, "SELECT default_git_provider FROM user_settings WHERE owner_id=?", owner.String()).Scan(&stored)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if stored != "" && usable[Kind(stored)] {
		return Kind(stored), nil
	}
	for _, p := range s.registry.Providers() {
		if usable[p.Kind()] {
			return p.Kind(), nil
		}
	}
	return "", nil
}

// SetDefaultProvider stores kind as the owner's default Git provider. The
// provider must be supported and have a usable connection for owner.
func (s *Service) SetDefaultProvider(ctx context.Context, owner uuid.UUID, kind Kind) error {
	provider, err := s.registry.Get(kind)
	if err != nil {
		return err
	}
	if _, _, _, err := s.tokenFor(ctx, owner, provider); err != nil {
		return err
	}
	now := s.now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO user_settings (owner_id, default_git_provider, updated_at)
		VALUES (?, ?, ?)
		ON CONFLICT(owner_id) DO UPDATE SET
			default_git_provider=excluded.default_git_provider,
			updated_at=excluded.updated_at`,
		owner.String(), string(kind), now)
	return err
}

// ProviderForRemote returns the registered provider whose default host matches
// an HTTPS remote URL.
func (s *Service) ProviderForRemote(remote string) (Provider, bool) {
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, false
	}
	return s.registry.ForHost(u.Host)
}

// HasConnectionForRemote reports whether owner has a usable token for the
// provider matching remote (including custom self-hosted hosts), or any usable
// Git provider when remote is empty.
func (s *Service) HasConnectionForRemote(ctx context.Context, owner uuid.UUID, remote string) bool {
	if owner == uuid.Nil {
		return false
	}
	if remote != "" {
		u, err := url.Parse(remote)
		if err != nil || u.Scheme != "https" || u.Host == "" {
			return false
		}
		_, _, _, err = s.token(ctx, owner, strings.ToLower(u.Host))
		return err == nil
	}
	def, err := s.DefaultProvider(ctx, owner)
	return err == nil && def != ""
}

// PRInstructions returns provider-specific pull/merge request agent
// instructions for remote (honoring any self-hosted provider host connected by
// owner).
func (s *Service) PRInstructions(ctx context.Context, owner uuid.UUID, remote string, existingNumber int, base, branch string, draft bool) (string, bool) {
	if remote == "" {
		return "", false
	}
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "", false
	}
	var provider Provider
	if owner != uuid.Nil {
		if p, _, _, err := s.token(ctx, owner, strings.ToLower(u.Host)); err == nil {
			provider = p
		}
	}
	if provider == nil {
		if p, ok := s.registry.ForHost(u.Host); ok {
			provider = p
		}
	}
	if provider == nil {
		return "", false
	}
	prompter, ok := provider.(PullRequestPrompt)
	if !ok {
		return "", false
	}
	repo, err := provider.ParseRepository(u)
	if err != nil {
		return "", false
	}
	return prompter.PRInstructions(repo, existingNumber, base, branch, draft), true
}

// SupportsCustomHost reports whether a registered provider supports custom
// self-hosted HTTPS hosts.
func (s *Service) SupportsCustomHost(kind Kind) bool {
	p, err := s.registry.Get(kind)
	if err != nil {
		return false
	}
	_, ok := p.(HostConfigurable)
	return ok
}
