package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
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
