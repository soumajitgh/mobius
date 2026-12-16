package gitprovider

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Disconnect deletes the owner's token for a provider. A token managed by the
// environment can only be removed by clearing its variable.
func (s *Service) Disconnect(ctx context.Context, owner uuid.UUID, kind Kind) error {
	if _, err := s.registry.Get(kind); err != nil {
		return err
	}
	var managed bool
	err := s.db.QueryRowContext(ctx, "SELECT managed FROM git_provider_tokens WHERE owner_id=? AND provider=?", owner.String(), string(kind)).Scan(&managed)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return ErrNotConnected
	case err != nil:
		return err
	case managed:
		return ErrManaged
	}
	if _, err = s.db.ExecContext(ctx, "DELETE FROM git_provider_tokens WHERE owner_id=? AND provider=? AND managed=0", owner.String(), string(kind)); err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "UPDATE user_settings SET default_git_provider='', updated_at=? WHERE owner_id=? AND default_git_provider=?",
		s.now().UTC().Format(time.RFC3339Nano), owner.String(), string(kind))
	return err
}

// token returns the host-scoped provider for a Git host and the owner's usable
// token for it. Matches both default provider hosts and custom self-hosted
// hosts saved in git_provider_tokens. A token the provider refused counts as
// not connected.
func (s *Service) token(ctx context.Context, owner uuid.UUID, host string) (Provider, string, bool, error) {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return nil, "", false, ErrNotConnected
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT provider, host, sealed_token, managed FROM git_provider_tokens WHERE owner_id=? AND status<>? ORDER BY provider",
		owner.String(), StatusInvalid)
	if err != nil {
		return nil, "", false, err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, storedHost string
		var sealed []byte
		var managed bool
		if err := rows.Scan(&kind, &storedHost, &sealed, &managed); err != nil {
			return nil, "", false, err
		}
		p, err := s.registry.Get(Kind(kind))
		if err != nil {
			continue
		}
		effectiveHost := p.Host()
		if storedHost != "" {
			effectiveHost = storedHost
		}
		if !strings.EqualFold(effectiveHost, host) {
			continue
		}
		scoped, _, err := scopeProvider(p, storedHost)
		if err != nil {
			return nil, "", false, err
		}
		plain, err := s.aead.Open(nil, nil, sealed, tokenAAD(owner.String(), kind))
		if err != nil {
			return nil, "", false, fmt.Errorf("decrypt %s token: check MOBIUS_SECRET_TOKEN", scoped.Name())
		}
		return scoped, string(plain), managed, nil
	}
	if err := rows.Err(); err != nil {
		return nil, "", false, err
	}
	return nil, "", false, ErrNotConnected
}

// tokenFor returns the host-scoped provider and the owner's usable token for it.
func (s *Service) tokenFor(ctx context.Context, owner uuid.UUID, provider Provider) (Provider, string, bool, error) {
	var storedHost string
	var sealed []byte
	var managed bool
	err := s.db.QueryRowContext(ctx, "SELECT host, sealed_token, managed FROM git_provider_tokens WHERE owner_id=? AND provider=? AND status<>?", owner.String(), string(provider.Kind()), StatusInvalid).Scan(&storedHost, &sealed, &managed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", false, ErrNotConnected
	}
	if err != nil {
		return nil, "", false, err
	}
	scoped, _, err := scopeProvider(provider, storedHost)
	if err != nil {
		return nil, "", false, err
	}
	plain, err := s.aead.Open(nil, nil, sealed, tokenAAD(owner.String(), string(provider.Kind())))
	if err != nil {
		return nil, "", false, fmt.Errorf("decrypt %s token: check MOBIUS_SECRET_TOKEN", scoped.Name())
	}
	return scoped, string(plain), managed, nil
}
