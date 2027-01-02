package gitprovider

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/preferences"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"gorm.io/gorm"
)

var (
	ErrConflict              = errors.New("Git account already connected or identity changed")
	ErrInUse                 = errors.New("Git connection in use")
	ErrAmbiguous             = errors.New("choose a Git connection")
	ErrUnavailableConnection = errors.New("selected Git connection is unavailable")
)

func (s *Service) record(ctx context.Context, owner uuid.UUID, kind Kind, id string) (gitProviderTokenRecord, error) {
	var r gitProviderTokenRecord
	err := s.db.WithContext(ctx).Where("owner_id=? AND provider=? AND id=?", owner.String(), kind, id).Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		err = ErrNotConnected
	}
	return r, err
}

func (s *Service) UpdateConnection(ctx context.Context, owner uuid.UUID, kind Kind, id string, name, token *string) error {
	old, err := s.record(ctx, owner, kind, id)
	if err != nil {
		return err
	}
	if old.Managed {
		return ErrManaged
	}
	if token == nil {
		if name == nil {
			return ErrInvalidToken
		}
		return s.db.WithContext(ctx).Model(&old).Updates(map[string]any{"name": *name, "updated_at": database.FormatTimestamp(s.now())}).Error
	}
	if !ValidToken(*token) {
		return ErrInvalidToken
	}
	p, err := s.registry.Get(kind)
	if err != nil {
		return err
	}
	scoped, _, err := scopeProvider(p, old.Host)
	if err != nil {
		return err
	}
	account, err := scoped.Verify(ctx, *token)
	if err != nil {
		return err
	}
	label := ""
	if name != nil {
		label = *name
	}
	_, err = s.save(ctx, owner, scoped, *token, account, false, nil, id, label)
	return err
}

func (s *Service) save(ctx context.Context, owner uuid.UUID, p Provider, token string, account Account, managed bool, problem error, id, name string) (Connection, error) {
	var result Connection
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		now := s.now().UTC()
		stamp := database.FormatTimestamp(now)
		r := gitProviderTokenRecord{ID: id, Provider: string(p.Kind()), OwnerID: owner.String(), Host: p.Host(), CreatedAt: stamp, Managed: managed}
		if id != "" {
			if err := tx.Where("id=? AND owner_id=? AND provider=? AND managed=?", id, owner.String(), p.Kind(), managed).Take(&r).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return ErrNotConnected
				}
				return err
			}
			if !strings.EqualFold(r.Host, p.Host()) {
				return ErrConflict
			}
			if problem != nil {
				// Retain the verified identity. Never use an unverified replacement for an existing account.
				if r.AccountLogin != "" && token != "" {
					previous, err := s.aead.Open(nil, nil, r.SealedToken, r.aad())
					if err != nil {
						return err
					}
					changed := string(previous) != token
					clear(previous)
					if changed && status(problem) == StatusUnverified {
						return ErrConflict
					}
				}
				account.ID, account.Login = r.AccountID, r.AccountLogin
			} else if r.AccountID != "" {
				if account.ID != r.AccountID {
					return ErrConflict
				}
			} else if r.AccountLogin != "" && !strings.EqualFold(account.Login, r.AccountLogin) {
				return ErrConflict
			}
		}
		if account.Login != "" {
			var duplicate gitProviderTokenRecord
			err := tx.Where("owner_id=? AND provider=? AND host=? AND id<>?", r.OwnerID, r.Provider, r.Host, r.ID).
				Where("account_login=? OR (account_id<>'' AND account_id=?)", account.Login, account.ID).Take(&duplicate).Error
			if err == nil {
				if duplicate.Managed {
					return ErrManaged
				}
				return ErrConflict
			}
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
		}
		if id == "" {
			r.ID = uuid.NewString()
		}
		if name != "" {
			r.Name = name
		}
		if r.Name == "" {
			r.Name = account.Login
		}
		if r.Name == "" {
			r.Name = p.Name()
		}
		r.AccountID, r.AccountLogin = account.ID, account.Login
		r.UpdatedAt, r.Status, r.StatusReason = stamp, status(problem), reason(problem)
		r.Scopes, r.TokenHint = strings.Join(account.Scopes, ","), hint(token)
		r.ExpiresAt = nil
		if account.ExpiresAt != nil {
			v := database.FormatTimestamp(*account.ExpiresAt)
			r.ExpiresAt = &v
		}
		r.SealedToken = s.aead.Seal(nil, nil, []byte(token), r.aad())
		if err := tx.Save(&r).Error; err != nil {
			return err
		}
		result = Connection{ID: r.ID, Name: r.Name, Provider: p.Kind(), ProviderName: p.Name(), Host: r.Host, AccountID: r.AccountID, Login: r.AccountLogin, Scopes: account.Scopes, TokenHint: r.TokenHint, ExpiresAt: account.ExpiresAt, UpdatedAt: now, Managed: managed, Status: r.Status, Problem: problem}
		return nil
	})
	return result, err
}

func (s *Service) Disconnect(ctx context.Context, owner uuid.UUID, kind Kind, id string) error {
	r, err := s.record(ctx, owner, kind, id)
	if err != nil {
		return err
	}
	if r.Managed {
		return ErrManaged
	}
	return s.remove(ctx, r)
}

// A removed environment variable must never redirect pinned projects to another account.
// Keep an unusable placeholder while a project or session still references it.
func (s *Service) remove(ctx context.Context, r gitProviderTokenRecord) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var used bool
		if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM projects WHERE git_connection_id=?) OR EXISTS(SELECT 1 FROM project_sessions WHERE git_connection_id=?)", r.ID, r.ID).Scan(&used).Error; err != nil {
			return err
		}
		if used && !r.Managed {
			return ErrInUse
		}
		if err := preferences.ClearDefaultGitConnectionTx(tx, r.OwnerID, r.ID); err != nil {
			return err
		}
		if used {
			return tx.Model(&r).Updates(map[string]any{"sealed_token": s.aead.Seal(nil, nil, nil, r.aad()), "status": StatusInvalid, "status_reason": "invalid_token", "token_hint": ""}).Error
		}
		return tx.Delete(&r).Error
	})
}
