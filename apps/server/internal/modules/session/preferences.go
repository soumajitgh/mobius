package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/task"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// harnessFor returns the harness the session runs. Sessions created before
// harness kinds existed run OpenCode.
func (m *Manager) harnessFor(s Session) (Harness, error) {
	kind := s.HarnessKind
	if kind == "" {
		kind = DefaultHarness
	}
	h, ok := m.harnesses[kind]
	if !ok {
		return nil, fmt.Errorf("%w: unknown harness %q", ErrInvalid, kind)
	}
	return h, nil
}

// DefaultHarness returns the harness kind the owner's new sessions run when
// they name none: the one chosen in Settings, else DefaultHarness.
func (m *Manager) DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error) {
	if owner == uuid.Nil {
		return "", fmt.Errorf("%w: owner is required", ErrInvalid)
	}
	var rec userSettingsRecord
	err := m.db.WithContext(ctx).
		Select("default_harness").
		Where("owner_id = ?", owner.String()).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !ValidHarness(rec.DefaultHarness)) {
		return DefaultHarness, nil
	}
	if err != nil {
		return "", fmt.Errorf("read default harness: %w", err)
	}
	return rec.DefaultHarness, nil
}

// SetDefaultHarness sets the harness kind the owner's new sessions run when
// they name none. Existing sessions keep their harness.
func (m *Manager) SetDefaultHarness(ctx context.Context, owner uuid.UUID, kind string) error {
	if owner == uuid.Nil {
		return fmt.Errorf("%w: owner is required", ErrInvalid)
	}
	if !ValidHarness(kind) {
		return fmt.Errorf("%w: unknown harness", ErrInvalid)
	}
	rec := userSettingsRecord{
		OwnerID:        owner.String(),
		DefaultHarness: kind,
		UpdatedAt:      formatTime(time.Now().UTC()),
	}
	if err := m.db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "owner_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"default_harness", "updated_at"}),
		}).
		Create(&rec).Error; err != nil {
		return fmt.Errorf("save default harness: %w", err)
	}
	return nil
}

// SavePreferences commits related account settings in one SQLite transaction.
func (m *Manager) SavePreferences(ctx context.Context, owner uuid.UUID, harness, connection, mode string) error {
	return m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if harness != "" || connection != "" {
			values := map[string]any{"owner_id": owner.String(), "updated_at": formatTime(time.Now())}
			columns := []string{"updated_at"}
			if harness != "" {
				if !ValidHarness(harness) {
					return ErrInvalid
				}
				values["default_harness"] = harness
				columns = append(columns, "default_harness")
			}
			if connection != "" {
				var count int64
				if err := tx.Table("git_connections").Where("id=? AND owner_id=? AND status <> 'invalid'", connection, owner.String()).Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					return ErrNotFound
				}
				values["default_git_connection_id"] = connection
				columns = append(columns, "default_git_connection_id")
			}
			if err := tx.Table("user_settings").Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "owner_id"}}, DoUpdates: clause.AssignmentColumns(columns)}).Create(values).Error; err != nil {
				return err
			}
		}
		if mode != "" {
			return task.SaveMode(ctx, tx, owner, mode)
		}
		return nil
	})
}
