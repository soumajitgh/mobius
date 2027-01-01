package gitprovider

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Connections lists the owner's saved provider tokens for supported providers.
func (s *Service) Connections(ctx context.Context, owner uuid.UUID) ([]Connection, error) {
	var recs []gitProviderTokenRecord
	if err := s.db.WithContext(ctx).
		Select("provider, host, account_login, scopes, token_hint, expires_at, managed, status, status_reason, updated_at").
		Where("owner_id = ?", owner.String()).
		Order("provider").
		Find(&recs).Error; err != nil {
		return nil, err
	}
	var out []Connection
	for _, rec := range recs {
		provider, err := s.registry.Get(Kind(rec.Provider))
		if err != nil {
			continue
		}
		effectiveHost := provider.Host()
		if rec.Host != "" {
			effectiveHost = rec.Host
		}
		c := Connection{
			Provider:     provider.Kind(),
			ProviderName: provider.Name(),
			Host:         effectiveHost,
			Login:        rec.AccountLogin,
			TokenHint:    rec.TokenHint,
			Managed:      rec.Managed,
			Status:       rec.Status,
			Problem:      problemFrom(rec.StatusReason),
		}
		if rec.Scopes != "" {
			c.Scopes = strings.Split(rec.Scopes, ",")
		}
		if rec.ExpiresAt != nil {
			at, err := time.Parse(time.RFC3339Nano, *rec.ExpiresAt)
			if err != nil {
				return nil, err
			}
			c.ExpiresAt = &at
		}
		if c.UpdatedAt, err = time.Parse(time.RFC3339Nano, rec.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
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
	var rec userSettingsRecord
	err := s.db.WithContext(ctx).
		Select("default_git_provider").
		Where("owner_id = ?", owner.String()).
		Take(&rec).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return "", err
	}
	if rec.DefaultGitProvider != "" && usable[Kind(rec.DefaultGitProvider)] {
		return Kind(rec.DefaultGitProvider), nil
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
	rec := userSettingsRecord{
		OwnerID:            owner.String(),
		DefaultGitProvider: string(kind),
		UpdatedAt:          now,
	}
	return s.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "owner_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"default_git_provider", "updated_at"}),
		}).
		Create(&rec).Error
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
