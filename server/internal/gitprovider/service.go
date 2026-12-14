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

// Token verification states.
const (
	StatusVerified   = "verified"
	StatusUnverified = "unverified" // the provider could not be reached
	StatusInvalid    = "invalid"    // the provider refused the token; clones ignore it
)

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
	// Managed marks a token synced from EnvironmentVariable(Provider).
	Managed bool
	// Default reports whether this connection is the owner's default Git provider.
	Default bool
	Status  string
	// Problem explains a status other than verified.
	Problem error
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
func tokenAAD(owner, provider string) []byte {
	return []byte(keyPurpose + "\x00" + owner + "\x00" + provider)
}

func (s *Service) Providers() []Provider { return s.registry.Providers() }

// Connect verifies the token with the provider and replaces any token the
// owner saved for that provider, using the provider's default host.
func (s *Service) Connect(ctx context.Context, owner uuid.UUID, kind Kind, token string) (Connection, error) {
	return s.ConnectWithHost(ctx, owner, kind, token, "")
}

// ConnectWithHost verifies the token with the provider (optionally targeting a
// custom self-hosted HTTPS host for HostConfigurable providers) and replaces
// any token the owner saved for that provider.
func (s *Service) ConnectWithHost(ctx context.Context, owner uuid.UUID, kind Kind, token, host string) (Connection, error) {
	provider, err := s.registry.Get(kind)
	if err != nil {
		return Connection{}, err
	}
	scoped, storedHost, err := scopeProvider(provider, host)
	if err != nil {
		return Connection{}, err
	}
	if !ValidToken(token) {
		return Connection{}, ErrInvalidToken
	}
	var managed bool
	err = s.db.QueryRowContext(ctx, "SELECT managed FROM git_provider_tokens WHERE owner_id=? AND provider=?", owner.String(), string(kind)).Scan(&managed)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Connection{}, err
	}
	if managed {
		return Connection{}, ErrManaged
	}
	account, err := scoped.Verify(ctx, token)
	if err != nil {
		return Connection{}, err
	}
	return s.save(ctx, owner, scoped, storedHost, token, account, false, nil)
}

func scopeProvider(provider Provider, rawHost string) (Provider, string, error) {
	normalized, err := NormalizeHost(rawHost)
	if err != nil {
		return nil, "", err
	}
	if normalized == "" || strings.EqualFold(normalized, provider.Host()) {
		return provider, "", nil
	}
	configurable, ok := provider.(HostConfigurable)
	if !ok {
		return nil, "", ErrInvalidHost
	}
	scoped, err := configurable.WithHost(normalized)
	if err != nil {
		return nil, "", err
	}
	return scoped, normalized, nil
}

// save upserts a token. A non-nil problem records why it is not verified.
func (s *Service) save(ctx context.Context, owner uuid.UUID, provider Provider, storedHost, token string, account Account, managed bool, problem error) (Connection, error) {
	now := s.now().UTC()
	kind := provider.Kind()
	effectiveHost := provider.Host()
	if storedHost != "" {
		effectiveHost = storedHost
	}
	c := Connection{
		Provider: kind, ProviderName: provider.Name(), Host: effectiveHost, Login: account.Login,
		Scopes: account.Scopes, TokenHint: hint(token), ExpiresAt: account.ExpiresAt, UpdatedAt: now,
		Managed: managed, Status: status(problem), Problem: problem,
	}
	sealed := s.aead.Seal(nil, nil, []byte(token), tokenAAD(owner.String(), string(kind)))
	var expires any
	if c.ExpiresAt != nil {
		expires = c.ExpiresAt.Format(time.RFC3339Nano)
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO git_provider_tokens (owner_id, provider, host, account_login, scopes, token_hint, sealed_token, expires_at, managed, status, status_reason, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (owner_id, provider) DO UPDATE SET
			host=excluded.host, account_login=excluded.account_login, scopes=excluded.scopes,
			token_hint=excluded.token_hint, sealed_token=excluded.sealed_token,
			expires_at=excluded.expires_at, managed=excluded.managed, status=excluded.status,
			status_reason=excluded.status_reason, updated_at=excluded.updated_at`,
		owner.String(), string(kind), storedHost, c.Login, strings.Join(c.Scopes, ","), c.TokenHint, sealed, expires,
		managed, c.Status, reason(problem), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return Connection{}, fmt.Errorf("save Git provider token: %w", err)
	}
	return c, nil
}

func status(problem error) string {
	switch {
	case problem == nil:
		return StatusVerified
	case errors.Is(problem, ErrRejected), errors.Is(problem, ErrTokenType), errors.Is(problem, ErrMissingScopes), errors.Is(problem, ErrInvalidToken), errors.Is(problem, ErrInvalidHost):
		return StatusInvalid
	default:
		return StatusUnverified
	}
}

// reason stores a verification problem as a stable code that problemFrom reads back.
func reason(problem error) string {
	var missing *MissingScopesError
	switch {
	case problem == nil:
		return ""
	case errors.As(problem, &missing):
		return "missing_scopes:" + strings.Join(missing.Scopes, ",")
	case errors.Is(problem, ErrRejected):
		return "rejected"
	case errors.Is(problem, ErrTokenType):
		return "token_type"
	case errors.Is(problem, ErrInvalidToken):
		return "invalid_token"
	case errors.Is(problem, ErrInvalidHost):
		return "invalid_host"
	default:
		return "unavailable"
	}
}

func problemFrom(code string) error {
	switch {
	case code == "":
		return nil
	case strings.HasPrefix(code, "missing_scopes:"):
		return &MissingScopesError{Scopes: strings.Split(strings.TrimPrefix(code, "missing_scopes:"), ",")}
	case code == "rejected":
		return ErrRejected
	case code == "token_type":
		return ErrTokenType
	case code == "invalid_token":
		return ErrInvalidToken
	case code == "invalid_host":
		return ErrInvalidHost
	default:
		return ErrUnavailable
	}
}

// SyncEnvironment makes the server environment the source of each provider's
// token. A set variable replaces the owner's token for that provider and locks
// it in Settings; a cleared variable deletes the token it managed. A token the
// provider refuses is stored as invalid so Settings can explain it, but clones
// ignore it. Verification problems never fail the sync. Without an owner, only
// deletions apply.
func (s *Service) SyncEnvironment(ctx context.Context, owner uuid.UUID, tokens EnvironmentTokens) ([]Connection, error) {
	return s.SyncEnvironmentWithHosts(ctx, owner, tokens, nil)
}

// SyncEnvironmentWithHosts behaves like SyncEnvironment and additionally
// applies optional custom host overrides (such as MOBIUS_GITLAB_HOST or
// MOBIUS_GITEA_HOST) for self-hosted instances.
func (s *Service) SyncEnvironmentWithHosts(ctx context.Context, owner uuid.UUID, tokens EnvironmentTokens, hosts EnvironmentHosts) ([]Connection, error) {
	var synced []Connection
	for _, provider := range s.registry.Providers() {
		kind := provider.Kind()
		token := tokens[kind]
		// Remove managed tokens the environment no longer sets, and any held by another account.
		if _, err := s.db.ExecContext(ctx, "DELETE FROM git_provider_tokens WHERE provider=? AND managed=1 AND (?='' OR owner_id<>?)", string(kind), token, owner.String()); err != nil {
			return nil, err
		}
		if token == "" || owner == uuid.Nil {
			continue
		}
		scoped, storedHost, scopeErr := scopeProvider(provider, hosts[kind])
		var account Account
		var problem error
		if scopeErr != nil {
			scoped = provider
			problem = scopeErr
		} else {
			check, cancel := context.WithTimeout(ctx, 10*time.Second)
			account, problem = scoped.Verify(check, token)
			cancel()
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		c, err := s.save(ctx, owner, scoped, storedHost, token, account, true, problem)
		if err != nil {
			return nil, err
		}
		synced = append(synced, c)
	}
	return synced, nil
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
	rows, err := tx.QueryContext(ctx, "SELECT owner_id, provider, sealed_token FROM git_provider_tokens")
	if err != nil {
		return err
	}
	type row struct {
		owner, provider string
		sealed          []byte
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.owner, &r.provider, &r.sealed); err != nil {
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
		aad := tokenAAD(r.owner, r.provider)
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
