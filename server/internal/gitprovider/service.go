package gitprovider

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

const keyPurpose = "mobius/git/provider-tokens/v1"

// Connection is the stored metadata for one provider token. It never carries the token.
type Connection struct {
	Provider     Kind
	ProviderName string
	Host         string
	Login        string
	Scopes       []string
	TokenHint    string
	ExpiresAt    *time.Time
	UpdatedAt    time.Time
}

// Service stores provider tokens sealed with a key derived from the server secret.
type Service struct {
	db       *sql.DB
	aead     cipher.AEAD
	registry *Registry
	now      func() time.Time
}

func New(db *sql.DB, secret []byte, registry *Registry) (*Service, error) {
	aead, err := tokenCipher(secret)
	if err != nil {
		return nil, err
	}
	if registry == nil {
		registry = DefaultRegistry()
	}
	return &Service{db: db, aead: aead, registry: registry, now: time.Now}, nil
}

func tokenCipher(secret []byte) (cipher.AEAD, error) {
	if len(secret) < 32 {
		return nil, errors.New("Git provider tokens require at least 32 bytes of key material")
	}
	key, err := hkdf.Key(sha256.New, secret, nil, keyPurpose, 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// The associated data binds a sealed token to its row.
func tokenAAD(owner, provider, host string) []byte {
	return []byte(keyPurpose + "\x00" + owner + "\x00" + provider + "\x00" + host)
}

func (s *Service) Providers() []Provider { return s.registry.Providers() }

// Connect verifies the token with the provider and replaces any token the
// owner saved for that provider.
func (s *Service) Connect(ctx context.Context, owner uuid.UUID, kind Kind, host, token string) (Connection, error) {
	provider, err := s.registry.Get(kind)
	if err != nil {
		return Connection{}, err
	}
	if host, err = NormalizeHost(host, provider.DefaultHost()); err != nil {
		return Connection{}, err
	}
	if !ValidToken(token) {
		return Connection{}, ErrInvalidToken
	}
	account, err := provider.Verify(ctx, host, token)
	if err != nil {
		return Connection{}, err
	}
	now := s.now().UTC()
	c := Connection{
		Provider: kind, ProviderName: provider.Name(), Host: host, Login: account.Login,
		Scopes: account.Scopes, TokenHint: hint(token), ExpiresAt: account.ExpiresAt, UpdatedAt: now,
	}
	sealed := s.aead.Seal(nil, nil, []byte(token), tokenAAD(owner.String(), string(kind), host))
	var expires any
	if c.ExpiresAt != nil {
		expires = c.ExpiresAt.Format(time.RFC3339Nano)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO git_provider_tokens (owner_id, provider, host, account_login, scopes, token_hint, sealed_token, expires_at, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner_id, provider) DO UPDATE SET
			host=excluded.host, account_login=excluded.account_login, scopes=excluded.scopes,
			token_hint=excluded.token_hint, sealed_token=excluded.sealed_token,
			expires_at=excluded.expires_at, updated_at=excluded.updated_at`,
		owner.String(), string(kind), host, c.Login, strings.Join(c.Scopes, ","), c.TokenHint, sealed, expires,
		now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return Connection{}, fmt.Errorf("save Git provider token: %w", err)
	}
	return c, nil
}

func hint(token string) string {
	if len(token) <= 8 {
		return ""
	}
	return token[len(token)-4:]
}

// Connections lists the owner's saved provider tokens for supported providers.
func (s *Service) Connections(ctx context.Context, owner uuid.UUID) ([]Connection, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT provider, host, account_login, scopes, token_hint, expires_at, updated_at
		FROM git_provider_tokens WHERE owner_id=? ORDER BY provider`, owner.String())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Connection
	for rows.Next() {
		var c Connection
		var kind, scopes, updated string
		var expires sql.NullString
		if err := rows.Scan(&kind, &c.Host, &c.Login, &scopes, &c.TokenHint, &expires, &updated); err != nil {
			return nil, err
		}
		provider, err := s.registry.Get(Kind(kind))
		if err != nil {
			continue
		}
		c.Provider, c.ProviderName = provider.Kind(), provider.Name()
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
	return out, rows.Err()
}

// Disconnect deletes the owner's token for a provider.
func (s *Service) Disconnect(ctx context.Context, owner uuid.UUID, kind Kind) error {
	if _, err := s.registry.Get(kind); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, "DELETE FROM git_provider_tokens WHERE owner_id=? AND provider=?", owner.String(), string(kind))
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotConnected
	}
	return nil
}

func (s *Service) token(ctx context.Context, owner uuid.UUID, host string) (Provider, string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT provider, host, sealed_token FROM git_provider_tokens WHERE owner_id=?", owner.String())
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var kind, saved string
		var sealed []byte
		if err := rows.Scan(&kind, &saved, &sealed); err != nil {
			return nil, "", err
		}
		if saved != host {
			continue
		}
		provider, err := s.registry.Get(Kind(kind))
		if err != nil {
			continue
		}
		plain, err := s.aead.Open(nil, nil, sealed, tokenAAD(owner.String(), kind, saved))
		if err != nil {
			return nil, "", fmt.Errorf("decrypt %s token: check MOBIUS_SECRET_TOKEN", provider.Name())
		}
		return provider, string(plain), nil
	}
	if err := rows.Err(); err != nil {
		return nil, "", err
	}
	return nil, "", ErrNotConnected
}

// RepositoryAuth returns Git credentials for an HTTPS remote whose host matches
// one of the owner's connections, after checking that the token can read the
// repository. It returns nil without error when no connection matches, so
// public repositories on any host clone anonymously.
func (s *Service) RepositoryAuth(ctx context.Context, owner uuid.UUID, remote string) (*HTTPAuth, error) {
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "https" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, nil
	}
	provider, token, err := s.token(ctx, owner, strings.ToLower(u.Host))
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
	if _, err := provider.Repository(ctx, strings.ToLower(u.Host), token, repo); err != nil {
		switch {
		case errors.Is(err, ErrRejected):
			return nil, fmt.Errorf("%s rejected the saved token; replace it under Settings > Git providers: %w", provider.Name(), err)
		case errors.Is(err, ErrRepositoryAccess):
			return nil, fmt.Errorf("the saved %s token cannot read %s: %w", provider.Name(), repo, err)
		default:
			return nil, fmt.Errorf("check %s access to %s: %w", provider.Name(), repo, err)
		}
	}
	return &HTTPAuth{URL: remote, Header: provider.AuthHeader(token)}, nil
}

// Rekey reseals every stored token with a new server secret inside tx.
func Rekey(ctx context.Context, tx *sql.Tx, old, next []byte) error {
	from, err := tokenCipher(old)
	if err != nil {
		return err
	}
	to, err := tokenCipher(next)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT owner_id, provider, host, sealed_token FROM git_provider_tokens")
	if err != nil {
		return err
	}
	type row struct {
		owner, provider, host string
		sealed                []byte
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.owner, &r.provider, &r.host, &r.sealed); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range all {
		aad := tokenAAD(r.owner, r.provider, r.host)
		plain, err := from.Open(nil, nil, r.sealed, aad)
		if err != nil {
			return errors.New("cannot decrypt Git provider tokens with the current MOBIUS_SECRET_TOKEN")
		}
		sealed := to.Seal(nil, nil, plain, aad)
		clear(plain)
		if _, err := tx.ExecContext(ctx, "UPDATE git_provider_tokens SET sealed_token=? WHERE owner_id=? AND provider=?", sealed, r.owner, r.provider); err != nil {
			return err
		}
	}
	return nil
}
