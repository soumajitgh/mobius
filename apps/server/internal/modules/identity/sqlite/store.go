package sqlite

import (
	"context"
	"errors"
	"net/netip"
	"time"

	"github.com/google/uuid"
	"github.com/mattn/go-sqlite3"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/preferences"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"gorm.io/gorm"
)

type Store struct{ db *gorm.DB }

func New(db *gorm.DB) *Store { return &Store{db} }
func (s *Store) Initialized(c context.Context) (bool, error) {
	var state struct{ Initialized bool }
	e := s.db.WithContext(c).Table("instance_state").Where("id=1").Take(&state).Error
	return state.Initialized, e
}

func (s *Store) OnboardingCompleted(c context.Context) (bool, error) {
	var state struct{ OnboardingCompleted bool }
	e := s.db.WithContext(c).Table("instance_state").Where("id=1").Take(&state).Error
	return state.OnboardingCompleted, e
}

func (s *Store) CompleteOnboarding(c context.Context) error {
	now := database.FormatTimestamp(time.Now())
	r := s.db.WithContext(c).Exec("UPDATE instance_state SET onboarding_completed=true,updated_at=? WHERE id=1 AND initialized", now)
	if r.Error == nil && r.RowsAffected != 1 {
		return identity.ErrMissing
	}
	return r.Error
}

func insert(tx *gorm.DB, u identity.Credentials) error {
	return dbError(tx.Exec("INSERT INTO users(id,name,email,password_hash,role) VALUES(?,?,?,?,?)", u.ID, u.Name, u.Email, u.PasswordHash, u.Role).Error)
}
func dbError(e error) error {
	var constraint sqlite3.Error
	if errors.As(e, &constraint) && (constraint.ExtendedCode == sqlite3.ErrConstraintUnique || constraint.ExtendedCode == sqlite3.ErrConstraintPrimaryKey) {
		return identity.ErrConflict
	}
	if errors.Is(e, gorm.ErrRecordNotFound) {
		return identity.ErrMissing
	}
	return e
}
func (s *Store) Bootstrap(c context.Context, u identity.Credentials) error {
	return s.db.WithContext(c).Transaction(func(tx *gorm.DB) error {
		now := database.FormatTimestamp(time.Now())
		r := tx.Exec("UPDATE instance_state SET initialized=true,initialized_at=?,updated_at=? WHERE id=1 AND NOT initialized", now, now)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return identity.ErrConflict
		}
		if err := insert(tx, u); err != nil {
			return err
		}
		return tx.Exec("UPDATE instance_state SET owner_id=? WHERE id=1", u.ID).Error
	})
}

func (s *Store) SyncRoot(c context.Context, email, name string, hash func() string, verify func(string) (bool, bool)) (identity.SyncAction, error) {
	var action identity.SyncAction
	err := s.db.WithContext(c).Transaction(func(tx *gorm.DB) error {
		now := database.FormatTimestamp(time.Now())
		if e := tx.Exec("UPDATE instance_state SET initialized=true,onboarding_completed=true,initialized_at=coalesce(initialized_at,?),updated_at=? WHERE id=1 AND NOT initialized", now, now).Error; e != nil {
			return e
		}
		var existing struct {
			ID           uuid.UUID
			Name         string
			Email        string
			Role         string
			IsActive     bool
			PasswordHash string
			Deleted      bool
		}
		e := tx.Table("users").
			Select("id, name, email, role, is_active, password_hash, deleted_at IS NOT NULL AS deleted").
			Where("id = (SELECT owner_id FROM instance_state WHERE id=1)").
			Take(&existing).Error
		if errors.Is(e, gorm.ErrRecordNotFound) {
			u := identity.Credentials{
				Account:      identity.Account{ID: uuid.New(), Name: name, Email: email, Role: "admin", IsActive: true},
				PasswordHash: hash(),
			}
			if e := insert(tx, u); e != nil {
				return e
			}
			action = identity.SyncCreated
			return tx.Exec("UPDATE instance_state SET owner_id=? WHERE id=1", u.ID).Error
		}
		if e != nil {
			return e
		}
		valid, rehash := verify(existing.PasswordHash)
		needsAccessFix := existing.Email != email || existing.Deleted || existing.Role != "admin" || !existing.IsActive
		needsPasswordFix := !valid || rehash
		if !needsAccessFix && !needsPasswordFix {
			action = identity.SyncUnchanged
			return nil
		}
		m := map[string]any{"updated_at": now, "email": email}
		if existing.Deleted {
			m["deleted_at"] = nil
		}
		if existing.Name == "" {
			m["name"] = name
		}
		if existing.Role != "admin" {
			m["role"] = "admin"
		}
		if !existing.IsActive {
			m["is_active"] = true
		}
		if needsPasswordFix {
			m["password_hash"] = hash()
			m["password_changed_at"] = now
		}
		if e := tx.Table("users").Where("id = ?", existing.ID).Updates(m).Error; e != nil {
			return dbError(e)
		}
		if !valid || needsAccessFix {
			if e := tx.Exec("UPDATE sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", now, existing.ID).Error; e != nil {
				return e
			}
		}
		action = identity.SyncUpdated
		return nil
	})
	return action, err
}

type accountRow struct {
	ID             uuid.UUID
	Name           string
	Email          string
	Role           string
	IsActive       bool
	LastLoginAt    *string
	GitAuthorName  string
	GitAuthorEmail string
}

func (r accountRow) account() identity.Account {
	acc := identity.Account{
		ID:             r.ID,
		Name:           r.Name,
		Email:          r.Email,
		Role:           r.Role,
		IsActive:       r.IsActive,
		GitAuthorName:  r.GitAuthorName,
		GitAuthorEmail: r.GitAuthorEmail,
	}
	if r.LastLoginAt != nil && *r.LastLoginAt != "" {
		if t, err := database.ParseTimestamp(*r.LastLoginAt); err == nil {
			acc.LastLoginAt = &t
		}
	}
	return acc
}

func accounts(db *gorm.DB) *gorm.DB { return db.Table("users").Where("deleted_at IS NULL") }
func (s *Store) ByEmail(c context.Context, email string) (identity.Credentials, error) {
	var row struct {
		ID             uuid.UUID
		Name           string
		Email          string
		Role           string
		IsActive       bool
		LastLoginAt    *string
		PasswordHash   string
		GitAuthorName  string
		GitAuthorEmail string
	}
	err := dbError(accounts(s.db.WithContext(c)).
		Select("users.id,users.name,users.email,users.role,users.is_active,users.last_login_at,users.password_hash,coalesce(user_settings.git_author_name,'') AS git_author_name,coalesce(user_settings.git_author_email,'') AS git_author_email").
		Joins("LEFT JOIN user_settings ON user_settings.owner_id=users.id").
		Where("lower(users.email)=? AND users.id=(SELECT owner_id FROM instance_state WHERE id=1)", email).
		Take(&row).Error)
	if err != nil {
		return identity.Credentials{}, err
	}
	acc := accountRow{
		ID:             row.ID,
		Name:           row.Name,
		Email:          row.Email,
		Role:           row.Role,
		IsActive:       row.IsActive,
		LastLoginAt:    row.LastLoginAt,
		GitAuthorName:  row.GitAuthorName,
		GitAuthorEmail: row.GitAuthorEmail,
	}.account()
	return identity.Credentials{Account: acc, PasswordHash: row.PasswordHash}, nil
}
func (s *Store) Open(c context.Context, u identity.Credentials, id uuid.UUID, hash, agent, ip, kind, replacement string) error {
	if ip != "" {
		parsed, err := netip.ParseAddr(ip)
		if err != nil || parsed.Zone() != "" {
			return errors.New("invalid sign-in IP address")
		}
		ip = parsed.String()
	}
	switch kind {
	case identity.DeviceKindMobile, identity.DeviceKindWeb, identity.DeviceKindAPI, identity.DeviceKindUnknown:
	default:
		kind = identity.DeviceKindUnknown
	}
	return s.db.WithContext(c).Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()
		r := tx.Exec("UPDATE users SET last_login_at=?,password_hash=coalesce(nullif(?,''),password_hash) WHERE id=? AND password_hash=? AND role=? AND is_active AND deleted_at IS NULL AND users.id=(SELECT owner_id FROM instance_state WHERE id=1)", database.FormatTimestamp(now), replacement, u.ID, u.PasswordHash, u.Role)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected != 1 {
			return identity.ErrDenied
		}
		return tx.Exec("INSERT INTO sessions(id,user_id,refresh_token_hash,user_agent,ip_address,kind,expires_at) VALUES(?,?,?,?,nullif(?,''),?,?)", id, u.ID, hash, agent, ip, kind, database.FormatTimestamp(now.AddDate(0, 0, 30))).Error
	})
}
func current(db *gorm.DB, id uuid.UUID) (u identity.Account, e error) {
	e = db.Table("users").
		Select("users.id,users.name,users.email,users.role,users.is_active,coalesce(user_settings.git_author_name,'') AS git_author_name,coalesce(user_settings.git_author_email,'') AS git_author_email").
		Joins("JOIN sessions ON sessions.user_id=users.id").
		Joins("LEFT JOIN user_settings ON user_settings.owner_id=users.id").
		Where("sessions.id=? AND revoked_at IS NULL AND expires_at>? AND is_active AND deleted_at IS NULL AND users.id=(SELECT owner_id FROM instance_state WHERE id=1)", id, database.FormatTimestamp(time.Now())).
		Take(&u).Error
	if errors.Is(e, gorm.ErrRecordNotFound) {
		e = identity.ErrDenied
	}
	return
}
func (s *Store) Current(c context.Context, id uuid.UUID) (identity.Account, error) {
	return current(s.db.WithContext(c), id)
}
func (s *Store) Rotate(c context.Context, old, next string) (p identity.Principal, err error) {
	reuse := false
	err = s.db.WithContext(c).Transaction(func(tx *gorm.DB) error {
		now := database.FormatTimestamp(time.Now())
		var rotated struct{ ID uuid.UUID }
		r := tx.Raw("UPDATE sessions SET refresh_token_hash=?,last_used_at=? WHERE refresh_token_hash=? AND revoked_at IS NULL AND expires_at>? RETURNING id", next, now, old, now).Scan(&rotated)
		if r.Error != nil {
			return r.Error
		}
		if r.RowsAffected == 0 {
			r = tx.Exec("UPDATE sessions SET revoked_at=coalesce(revoked_at,?) WHERE id=(SELECT session_id FROM refresh_history WHERE hash=?)", now, old)
			if r.Error != nil {
				return r.Error
			}
			if r.RowsAffected == 0 {
				return identity.ErrDenied
			}
			reuse = true
			return nil
		}
		id := rotated.ID
		u, e := current(tx, id)
		if e != nil {
			return e
		}
		p = identity.Principal{User: u, Session: id}
		return tx.Exec("INSERT INTO refresh_history(hash,session_id) VALUES(?,?)", old, id).Error
	})
	if err == nil && reuse {
		err = identity.ErrReuse
	}
	return
}
func (s *Store) Close(c context.Context, id uuid.UUID) error {
	return s.db.WithContext(c).Exec("UPDATE sessions SET revoked_at=? WHERE id=? AND revoked_at IS NULL", database.FormatTimestamp(time.Now()), id).Error
}

// PruneSessions deletes expired sessions and sessions revoked at or before
// revokedBefore. Cascading deletes remove their refresh_history entries.
func (s *Store) PruneSessions(c context.Context, now, revokedBefore time.Time) (int64, error) {
	r := s.db.WithContext(c).Exec(
		"DELETE FROM sessions WHERE expires_at <= ? OR (revoked_at IS NOT NULL AND revoked_at <= ?)",
		database.FormatTimestamp(now),
		database.FormatTimestamp(revokedBefore),
	)
	return r.RowsAffected, r.Error
}

func (s *Store) ListSessions(c context.Context, owner uuid.UUID) ([]identity.Device, error) {
	now := database.FormatTimestamp(time.Now())
	var rows []struct {
		ID          string
		Name        string
		Kind        string
		DeviceModel string
		UserAgent   string
		IPAddress   string
		CreatedAt   string
		LastUsedAt  string
		ExpiresAt   string
	}
	err := s.db.WithContext(c).
		Table("sessions").
		Select("id, coalesce(name,'') AS name, coalesce(kind,'unknown') AS kind, device_model, user_agent, coalesce(ip_address,'') AS ip_address, created_at, last_used_at, expires_at").
		Where("user_id=? AND revoked_at IS NULL AND expires_at>?", owner.String(), now).
		Order("last_used_at DESC, created_at DESC").
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]identity.Device, 0, len(rows))
	for _, row := range rows {
		id, err := uuid.Parse(row.ID)
		if err != nil {
			continue
		}
		out = append(out, identity.Device{
			ID:         id,
			Name:       row.Name,
			Kind:       row.Kind,
			Model:      row.DeviceModel,
			UserAgent:  row.UserAgent,
			IPAddress:  row.IPAddress,
			CreatedAt:  parseTimestamp(row.CreatedAt),
			LastUsedAt: parseTimestamp(row.LastUsedAt),
			ExpiresAt:  parseTimestamp(row.ExpiresAt),
		})
	}
	return out, nil
}

func (s *Store) SetDeviceModel(ctx context.Context, session uuid.UUID, model string) error {
	// Password sign-in starts as an API session. A mobile report identifies
	// the client for display without changing a browser session.
	return s.db.WithContext(ctx).Exec(
		"UPDATE sessions SET device_model=?, kind='mobile' WHERE id=? AND kind!='web' AND revoked_at IS NULL AND device_model!=?",
		model, session.String(), model,
	).Error
}

func (s *Store) RenameSession(c context.Context, owner, session uuid.UUID, name string) error {
	now := database.FormatTimestamp(time.Now())
	r := s.db.WithContext(c).Exec(
		"UPDATE sessions SET name=? WHERE id=? AND user_id=? AND revoked_at IS NULL AND expires_at>?",
		name, session.String(), owner.String(), now,
	)
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected == 0 {
		return identity.ErrMissing
	}
	return nil
}

func (s *Store) RevokeSession(c context.Context, owner, session uuid.UUID) error {
	now := database.FormatTimestamp(time.Now())
	r := s.db.WithContext(c).Exec(
		"UPDATE sessions SET revoked_at=? WHERE id=? AND user_id=? AND revoked_at IS NULL",
		now, session.String(), owner.String(),
	)
	if r.Error != nil {
		return r.Error
	}
	if r.RowsAffected == 0 {
		return identity.ErrMissing
	}
	return nil
}

func (s *Store) TouchSession(c context.Context, session uuid.UUID, at time.Time, ip string) error {
	if ip != "" {
		parsed, err := netip.ParseAddr(ip)
		if err != nil || parsed.Zone() != "" {
			ip = ""
		} else {
			ip = parsed.String()
		}
	}
	return s.db.WithContext(c).Exec(
		"UPDATE sessions SET last_used_at=?, ip_address=coalesce(nullif(?,''), ip_address) WHERE id=? AND revoked_at IS NULL",
		database.FormatTimestamp(at), ip, session.String(),
	).Error
}

func parseTimestamp(raw string) time.Time {
	t, _ := database.ParseTimestamp(raw)
	return t
}

// Owner returns the sole account, while keeping archived rows available to foreign keys.
func (s *Store) Owner(c context.Context) (identity.Account, error) {
	var row accountRow
	err := dbError(accounts(s.db.WithContext(c)).
		Select("users.id,users.name,users.email,users.role,users.is_active,users.last_login_at,coalesce(user_settings.git_author_name,'') AS git_author_name,coalesce(user_settings.git_author_email,'') AS git_author_email").
		Joins("LEFT JOIN user_settings ON user_settings.owner_id=users.id").
		Where("users.id=(SELECT owner_id FROM instance_state WHERE id=1) AND users.is_active AND users.role='admin'").
		Take(&row).Error)
	if err != nil {
		return identity.Account{}, err
	}
	return row.account(), nil
}

// GitIdentity returns the effective Git author name and email configured for
// owner, falling back to the account's name and email when no override is set.
func (s *Store) GitIdentity(c context.Context, owner uuid.UUID) (name, email string) {
	if owner == uuid.Nil {
		return "", ""
	}
	var u identity.Account
	err := accounts(s.db.WithContext(c)).
		Select("users.id,users.name,users.email,coalesce(user_settings.git_author_name,'') AS git_author_name,coalesce(user_settings.git_author_email,'') AS git_author_email").
		Joins("LEFT JOIN user_settings ON user_settings.owner_id=users.id").
		Where("users.id=?", owner).
		Take(&u).Error
	if err != nil {
		return "", ""
	}
	return u.GitIdentity()
}

func (s *Store) Update(c context.Context, id uuid.UUID, change identity.Changes) error {
	return s.db.WithContext(c).Transaction(func(tx *gorm.DB) error {
		nowTime := time.Now().UTC()
		now := database.FormatTimestamp(nowTime)
		values := map[string]any{"updated_at": now}
		if change.Name != nil {
			values["name"] = *change.Name
		}
		if change.Email != nil {
			values["email"] = *change.Email
		}
		if change.PasswordHash != nil {
			values["password_hash"] = *change.PasswordHash
			values["password_changed_at"] = now
		}
		updated := accounts(tx).Where("id=? AND id=(SELECT owner_id FROM instance_state WHERE id=1)", id).Updates(values)
		if updated.Error != nil {
			return dbError(updated.Error)
		}
		if updated.RowsAffected != 1 {
			return identity.ErrMissing
		}
		if err := preferences.SetGitAuthorTx(tx, id, change.GitAuthorName, change.GitAuthorEmail, nowTime); err != nil {
			return dbError(err)
		}
		if change.PasswordHash != nil {
			return tx.Exec("UPDATE sessions SET revoked_at=? WHERE user_id=? AND revoked_at IS NULL", now, id).Error
		}
		return nil
	})
}
