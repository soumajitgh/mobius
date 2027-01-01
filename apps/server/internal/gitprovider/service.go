package gitprovider

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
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
	db       *gorm.DB
	aead     cipher.AEAD
	registry *Registry
	now      func() time.Time
}

type gitProviderTokenRecord struct {
	OwnerID      string  `gorm:"column:owner_id;primaryKey"`
	Provider     string  `gorm:"column:provider;primaryKey"`
	Host         string  `gorm:"column:host"`
	AccountLogin string  `gorm:"column:account_login"`
	Scopes       string  `gorm:"column:scopes"`
	TokenHint    string  `gorm:"column:token_hint"`
	SealedToken  []byte  `gorm:"column:sealed_token"`
	ExpiresAt    *string `gorm:"column:expires_at"`
	Managed      bool    `gorm:"column:managed"`
	Status       string  `gorm:"column:status"`
	StatusReason string  `gorm:"column:status_reason"`
	CreatedAt    string  `gorm:"column:created_at"`
	UpdatedAt    string  `gorm:"column:updated_at"`
}

func (gitProviderTokenRecord) TableName() string { return "git_provider_tokens" }

type userSettingsRecord struct {
	OwnerID            string `gorm:"column:owner_id;primaryKey"`
	DefaultGitProvider string `gorm:"column:default_git_provider"`
	UpdatedAt          string `gorm:"column:updated_at"`
}

func (userSettingsRecord) TableName() string { return "user_settings" }

func New(db *gorm.DB, secret []byte, registry *Registry) (*Service, error) {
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
	var existing gitProviderTokenRecord
	err = s.db.WithContext(ctx).
		Select("managed").
		Where("owner_id = ? AND provider = ?", owner.String(), string(kind)).
		Take(&existing).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return Connection{}, err
	}
	if existing.Managed {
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
	var expires *string
	if c.ExpiresAt != nil {
		formatted := c.ExpiresAt.Format(time.RFC3339Nano)
		expires = &formatted
	}
	nowStr := now.Format(time.RFC3339Nano)
	rec := gitProviderTokenRecord{
		OwnerID:      owner.String(),
		Provider:     string(kind),
		Host:         storedHost,
		AccountLogin: c.Login,
		Scopes:       strings.Join(c.Scopes, ","),
		TokenHint:    c.TokenHint,
		SealedToken:  sealed,
		ExpiresAt:    expires,
		Managed:      managed,
		Status:       c.Status,
		StatusReason: reason(problem),
		CreatedAt:    nowStr,
		UpdatedAt:    nowStr,
	}
	if err := s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "owner_id"}, {Name: "provider"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"host", "account_login", "scopes", "token_hint", "sealed_token",
				"expires_at", "managed", "status", "status_reason", "updated_at",
			}),
		}).
		Create(&rec).Error; err != nil {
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
// applies optional custom host overrides (such as MOBIUS_SERVER_GITLAB_HOST or
// MOBIUS_SERVER_GITEA_HOST) for self-hosted instances.
func (s *Service) SyncEnvironmentWithHosts(ctx context.Context, owner uuid.UUID, tokens EnvironmentTokens, hosts EnvironmentHosts) ([]Connection, error) {
	var synced []Connection
	for _, provider := range s.registry.Providers() {
		kind := provider.Kind()
		token := tokens[kind]
		// Remove managed tokens the environment no longer sets, and any held by another account.
		q := s.db.WithContext(ctx).Where("provider = ? AND managed = 1", string(kind))
		if token != "" {
			q = q.Where("owner_id <> ?", owner.String())
		}
		if err := q.Delete(&gitProviderTokenRecord{}).Error; err != nil {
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
