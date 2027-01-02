// Package preferences owns the user_settings SQLite table (default harness,
// default Git connection, and transactional preference saves).
package preferences

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var (
	ErrInvalid  = errors.New("invalid preference")
	ErrNotFound = errors.New("referenced resource not found")
)

type record struct {
	OwnerID                string  `gorm:"column:owner_id;primaryKey"`
	DefaultHarness         string  `gorm:"column:default_harness"`
	DefaultGitConnectionID *string `gorm:"column:default_git_connection_id"`
	UpdatedAt              string  `gorm:"column:updated_at"`
}

func (record) TableName() string { return "user_settings" }

// Store reads and writes owner rows in user_settings.
type Store struct {
	db  *gorm.DB
	now func() time.Time
}

// New returns a Store backed by db.
func New(db *gorm.DB) *Store {
	return &Store{db: db, now: time.Now}
}

// DefaultHarness returns the stored default harness for owner, or "" when unset.
func (s *Store) DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error) {
	var rec record
	err := s.db.WithContext(ctx).
		Select("default_harness").
		Where("owner_id = ?", owner.String()).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	return rec.DefaultHarness, err
}

// SetDefaultHarness saves the owner's default harness.
func (s *Store) SetDefaultHarness(ctx context.Context, owner uuid.UUID, kind string) error {
	return s.db.WithContext(ctx).Table("user_settings").
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "owner_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"default_harness", "updated_at"}),
		}).
		Create(map[string]any{
			"owner_id":        owner.String(),
			"default_harness": kind,
			"updated_at":      database.FormatTimestamp(s.now()),
		}).Error
}

// DefaultGitConnection returns the owner's stored default Git connection ID, or "".
func (s *Store) DefaultGitConnection(ctx context.Context, owner uuid.UUID) (string, error) {
	var rec record
	err := s.db.WithContext(ctx).
		Select("default_git_connection_id").
		Where("owner_id = ?", owner.String()).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil || rec.DefaultGitConnectionID == nil {
		return "", err
	}
	return *rec.DefaultGitConnectionID, nil
}

// SetDefaultGitConnection saves the owner's default Git connection ID (or NULL when empty).
func (s *Store) SetDefaultGitConnection(ctx context.Context, owner uuid.UUID, connectionID string) error {
	var val any
	if connectionID != "" {
		val = connectionID
	}
	return s.db.WithContext(ctx).Table("user_settings").
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "owner_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"default_git_connection_id", "updated_at"}),
		}).
		Create(map[string]any{
			"owner_id":                  owner.String(),
			"default_git_connection_id": val,
			"updated_at":                database.FormatTimestamp(s.now()),
		}).Error
}

// ClearDefaultGitConnectionTx clears default_git_connection_id inside tx when
// it matches connectionID for ownerID.
func ClearDefaultGitConnectionTx(tx *gorm.DB, ownerID, connectionID string) error {
	return tx.Model(&record{}).
		Where("owner_id = ? AND default_git_connection_id = ?", ownerID, connectionID).
		Update("default_git_connection_id", nil).Error
}

// SetGitAuthorTx updates git_author_name and/or git_author_email in
// user_settings inside tx, preserving unspecified fields.
func SetGitAuthorTx(tx *gorm.DB, owner uuid.UUID, name, email *string, now time.Time) error {
	if name == nil && email == nil {
		return nil
	}
	var existing struct {
		GitAuthorName  string
		GitAuthorEmail string
	}
	err := tx.Table("user_settings").
		Select("git_author_name, git_author_email").
		Where("owner_id = ?", owner.String()).
		Take(&existing).Error
	if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	gitName := existing.GitAuthorName
	if name != nil {
		gitName = *name
	}
	gitEmail := existing.GitAuthorEmail
	if email != nil {
		gitEmail = *email
	}
	return tx.Table("user_settings").
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "owner_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"git_author_name", "git_author_email", "updated_at"}),
		}).
		Create(map[string]any{
			"owner_id":         owner.String(),
			"git_author_name":  gitName,
			"git_author_email": gitEmail,
			"updated_at":       database.FormatTimestamp(now),
		}).Error
}

// BatchUpdate describes an atomic multi-setting update across user_settings
// and an optional extra transactional callback (such as task queue mode).
type BatchUpdate struct {
	DefaultHarness         string
	DefaultGitConnectionID string
	// CheckGitConnection validates DefaultGitConnectionID inside the transaction.
	CheckGitConnection func(tx *gorm.DB, owner uuid.UUID, connectionID string) error
	// Extra runs inside the same SQLite transaction after user_settings updates.
	Extra func(tx *gorm.DB) error
}

// Save commits user_settings changes and any Extra hook in one SQLite transaction.
func (s *Store) Save(ctx context.Context, owner uuid.UUID, u BatchUpdate) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if u.DefaultHarness != "" || u.DefaultGitConnectionID != "" {
			values := map[string]any{
				"owner_id":   owner.String(),
				"updated_at": database.FormatTimestamp(s.now()),
			}
			columns := []string{"updated_at"}
			if u.DefaultHarness != "" {
				values["default_harness"] = u.DefaultHarness
				columns = append(columns, "default_harness")
			}
			if u.DefaultGitConnectionID != "" {
				if u.CheckGitConnection != nil {
					if err := u.CheckGitConnection(tx, owner, u.DefaultGitConnectionID); err != nil {
						return err
					}
				}
				values["default_git_connection_id"] = u.DefaultGitConnectionID
				columns = append(columns, "default_git_connection_id")
			}
			if err := tx.Table("user_settings").
				Clauses(clause.OnConflict{
					Columns:   []clause.Column{{Name: "owner_id"}},
					DoUpdates: clause.AssignmentColumns(columns),
				}).
				Create(values).Error; err != nil {
				return err
			}
		}
		if u.Extra != nil {
			return u.Extra(tx)
		}
		return nil
	})
}
