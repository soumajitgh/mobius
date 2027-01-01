package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Disconnect deletes the owner's token for a provider. A token managed by the
// environment can only be removed by clearing its variable.
func (s *Service) Disconnect(ctx context.Context, owner uuid.UUID, kind Kind) error {
	if _, err := s.registry.Get(kind); err != nil {
		return err
	}
	var rec gitProviderTokenRecord
	err := s.db.WithContext(ctx).
		Select("managed").
		Where("owner_id = ? AND provider = ?", owner.String(), string(kind)).
		Take(&rec).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		return ErrNotConnected
	case err != nil:
		return err
	case rec.Managed:
		return ErrManaged
	}
	if err := s.db.WithContext(ctx).
		Where("owner_id = ? AND provider = ? AND managed = 0", owner.String(), string(kind)).
		Delete(&gitProviderTokenRecord{}).Error; err != nil {
		return err
	}
	return s.db.WithContext(ctx).
		Model(&userSettingsRecord{}).
		Where("owner_id = ? AND default_git_provider = ?", owner.String(), string(kind)).
		Updates(map[string]any{
			"default_git_provider": "",
			"updated_at":           s.now().UTC().Format(time.RFC3339Nano),
		}).Error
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
	var recs []gitProviderTokenRecord
	if err := s.db.WithContext(ctx).
		Select("provider, host, sealed_token, managed").
		Where("owner_id = ? AND status <> ?", owner.String(), StatusInvalid).
		Order("provider").
		Find(&recs).Error; err != nil {
		return nil, "", false, err
	}
	for _, rec := range recs {
		p, err := s.registry.Get(Kind(rec.Provider))
		if err != nil {
			continue
		}
		effectiveHost := p.Host()
		if rec.Host != "" {
			effectiveHost = rec.Host
		}
		if !strings.EqualFold(effectiveHost, host) {
			continue
		}
		scoped, _, err := scopeProvider(p, rec.Host)
		if err != nil {
			return nil, "", false, err
		}
		plain, err := s.aead.Open(nil, nil, rec.SealedToken, tokenAAD(owner.String(), rec.Provider))
		if err != nil {
			return nil, "", false, fmt.Errorf("decrypt %s token: check MOBIUS_SERVER_SECRET_TOKEN", scoped.Name())
		}
		return scoped, string(plain), rec.Managed, nil
	}
	return nil, "", false, ErrNotConnected
}

// tokenFor returns the host-scoped provider and the owner's usable token for it.
func (s *Service) tokenFor(ctx context.Context, owner uuid.UUID, provider Provider) (Provider, string, bool, error) {
	var rec gitProviderTokenRecord
	err := s.db.WithContext(ctx).
		Select("host, sealed_token, managed").
		Where("owner_id = ? AND provider = ? AND status <> ?", owner.String(), string(provider.Kind()), StatusInvalid).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, "", false, ErrNotConnected
	}
	if err != nil {
		return nil, "", false, err
	}
	scoped, _, err := scopeProvider(provider, rec.Host)
	if err != nil {
		return nil, "", false, err
	}
	plain, err := s.aead.Open(nil, nil, rec.SealedToken, tokenAAD(owner.String(), string(provider.Kind())))
	if err != nil {
		return nil, "", false, fmt.Errorf("decrypt %s token: check MOBIUS_SERVER_SECRET_TOKEN", scoped.Name())
	}
	return scoped, string(plain), rec.Managed, nil
}
