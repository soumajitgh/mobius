package gitprovider

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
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
	ID, Name, AccountID string
	Provider            Kind
	ProviderName        string
	Host                string
	Login               string
	Scopes              []string
	TokenHint           string
	ExpiresAt           *time.Time
	UpdatedAt           time.Time
	// Managed marks a token synced from EnvironmentVariable(Provider).
	Managed bool
	// Default reports whether this connection is the owner's default Git connection.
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
	ID           string `gorm:"column:id;primaryKey"`
	Name         string
	AccountID    string `gorm:"column:account_id"`
	LegacySeal   bool
	OwnerID      string  `gorm:"column:owner_id"`
	Provider     string  `gorm:"column:provider"`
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

func (gitProviderTokenRecord) TableName() string { return "git_connections" }

type userSettingsRecord struct {
	OwnerID                string `gorm:"column:owner_id;primaryKey"`
	DefaultGitConnectionID string `gorm:"column:default_git_connection_id"`
	UpdatedAt              string `gorm:"column:updated_at"`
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
	if err := db.Transaction(func(tx *gorm.DB) error { return reseal(tx, aead, aead, true) }); err != nil {
		return nil, err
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

// Connect creates a connection on the provider's default host.
func (s *Service) Connect(ctx context.Context, owner uuid.UUID, kind Kind, token string) (Connection, error) {
	return s.CreateConnection(ctx, owner, kind, token, "", "")
}

func (s *Service) CreateConnection(ctx context.Context, owner uuid.UUID, kind Kind, token, host, name string) (Connection, error) {
	p, err := s.registry.Get(kind)
	if err != nil {
		return Connection{}, err
	}
	scoped, _, err := scopeProvider(p, host)
	if err != nil {
		return Connection{}, err
	}
	if !ValidToken(token) {
		return Connection{}, ErrInvalidToken
	}
	account, err := scoped.Verify(ctx, token)
	if err != nil {
		return Connection{}, err
	}
	return s.save(ctx, owner, scoped, token, account, false, nil, "", name)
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

// SyncEnvironment reconciles only environment-managed connections.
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
		var old gitProviderTokenRecord
		err := s.db.WithContext(ctx).Where("owner_id=? AND provider=? AND managed=1", owner.String(), kind).Take(&old).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
		if token == "" || owner == uuid.Nil {
			if old.ID != "" {
				if err := s.remove(ctx, old); err != nil {
					return nil, err
				}
			}
			continue
		}
		scoped, _, scopeErr := scopeProvider(provider, hosts[kind])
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
		c, err := s.save(ctx, owner, scoped, token, account, true, problem, old.ID, provider.Name()+" (environment)")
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
