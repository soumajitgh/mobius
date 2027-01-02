package session

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/preferences"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/task"
	"gorm.io/gorm"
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
	kind, err := preferences.New(m.db).DefaultHarness(ctx, owner)
	if err != nil {
		return "", fmt.Errorf("read default harness: %w", err)
	}
	if !ValidHarness(kind) {
		return DefaultHarness, nil
	}
	return kind, nil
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
	if err := preferences.New(m.db).SetDefaultHarness(ctx, owner, kind); err != nil {
		return fmt.Errorf("save default harness: %w", err)
	}
	return nil
}

// SavePreferences commits related account settings in one SQLite transaction.
func (m *Manager) SavePreferences(ctx context.Context, owner uuid.UUID, harness, connection, mode string) error {
	if harness != "" && !ValidHarness(harness) {
		return ErrInvalid
	}
	var extra func(tx *gorm.DB) error
	if mode != "" {
		extra = func(tx *gorm.DB) error {
			return task.SaveMode(ctx, tx, owner, mode)
		}
	}
	return preferences.New(m.db).Save(ctx, owner, preferences.BatchUpdate{
		DefaultHarness:         harness,
		DefaultGitConnectionID: connection,
		CheckGitConnection: func(tx *gorm.DB, owner uuid.UUID, id string) error {
			ok, err := gitprovider.ConnectionUsableTx(tx, owner, id)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNotFound
			}
			return nil
		},
		Extra: extra,
	})
}
