package session

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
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
	var kind string
	err := m.db.QueryRowContext(ctx, "SELECT default_harness FROM session_preferences WHERE owner_id=?", owner.String()).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !ValidHarness(kind) {
		return DefaultHarness, nil
	}
	if err != nil {
		return "", fmt.Errorf("read default harness: %w", err)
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
	_, err := m.db.ExecContext(ctx, `INSERT INTO session_preferences (owner_id, default_harness, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(owner_id) DO UPDATE SET default_harness=excluded.default_harness, updated_at=excluded.updated_at`,
		owner.String(), kind, formatTime(time.Now().UTC()))
	if err != nil {
		return fmt.Errorf("save default harness: %w", err)
	}
	return nil
}
