package gitprovider

import (
	"context"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/preferences"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"gorm.io/gorm"
)

// Connections lists the owner's saved provider tokens for supported providers.
func (s *Service) Connections(ctx context.Context, owner uuid.UUID) ([]Connection, error) {
	var recs []gitProviderTokenRecord
	if err := s.db.WithContext(ctx).
		Select("id,name,account_id,provider, host, account_login, scopes, token_hint, expires_at, managed, status, status_reason, updated_at").
		Where("owner_id = ?", owner.String()).
		Order("provider, created_at, id").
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
		c := Connection{ID: rec.ID, Name: rec.Name, AccountID: rec.AccountID,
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
			at, err := database.ParseTimestamp(*rec.ExpiresAt)
			if err != nil {
				return nil, err
			}
			c.ExpiresAt = &at
		}
		if c.UpdatedAt, err = database.ParseTimestamp(rec.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	defaultID, err := preferences.New(s.db).DefaultGitConnection(ctx, owner)
	if err != nil {
		return nil, err
	}
	usable, only := 0, 0
	for i, c := range out {
		if !c.Usable(s.now()) {
			continue
		}
		if c.ID == defaultID {
			out[i].Default = true
			return out, nil
		}
		usable++
		only = i
	}
	if usable == 1 {
		out[only].Default = true
	}
	return out, nil
}

func (s *Service) DefaultProvider(ctx context.Context, owner uuid.UUID) (Kind, error) {
	list, err := s.Connections(ctx, owner)
	for _, c := range list {
		if c.Default {
			return c.Provider, nil
		}
	}
	return "", err
}

func (s *Service) SetDefaultConnection(ctx context.Context, owner uuid.UUID, id string) error {
	c, err := s.selectAccount(ctx, owner, "", "", &id)
	if err != nil {
		return err
	}
	return preferences.New(s.db).SetDefaultGitConnection(ctx, owner, c.ID)
}

// ConnectionUsableTx reports whether id is a non-invalid Git connection owned
// by owner inside an existing SQLite transaction.
func ConnectionUsableTx(tx *gorm.DB, owner uuid.UUID, id string) (bool, error) {
	var count int64
	if err := tx.Table("git_connections").
		Where("id = ? AND owner_id = ? AND status <> 'invalid'", id, owner.String()).
		Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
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
	if _, pinned := ctx.Value(connectionKey{}).(string); pinned {
		return false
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
