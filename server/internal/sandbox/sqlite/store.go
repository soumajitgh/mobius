package sqlite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/google/uuid"
	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	sessionsqlite "github.com/soumajitgh/mobius/server/internal/session/sqlite"
	"gorm.io/gorm"
)

type Store struct {
	db *gorm.DB
}

func New(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) Reserve(ctx context.Context, userID uuid.UUID, record sandbox.Allocation) (sandbox.Allocation, error) {
	snapshot, err := json.Marshal(record.ProfileSnapshot)
	if err != nil {
		return sandbox.Allocation{}, err
	}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		current, err := sessionsqlite.New(tx).GetForUser(ctx, userID, record.SessionID)
		if err != nil {
			return err
		}
		if current.WorkspaceID != record.WorkspaceID || current.SandboxProfileID != record.ProfileSnapshot.ID {
			return sandbox.ErrConflict
		}
		var last int64
		if err := tx.Table("sandboxes").Select("COALESCE(MAX(generation), 0)").
			Where("session_id = ?", record.SessionID).Scan(&last).Error; err != nil {
			return err
		}
		if last == math.MaxInt64 {
			return fmt.Errorf("%w: sandbox generation limit reached", sandbox.ErrInvalidState)
		}
		record.ID = uuid.New()
		record.Generation = last + 1
		record.CreatedAt = now()
		record.UpdatedAt = record.CreatedAt
		record.Status = sandbox.Reserved
		err = tx.Exec(`INSERT INTO sandboxes
			(id, session_id, workspace_id, generation, sandbox_provider, profile_snapshot, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`, record.ID, record.SessionID, record.WorkspaceID, record.Generation,
			record.SandboxProvider, string(snapshot), record.Status, record.CreatedAt.Format(database.SQLiteTimestamp),
			record.UpdatedAt.Format(database.SQLiteTimestamp)).Error
		var sqliteErr sqlite3.Error
		if errors.As(err, &sqliteErr) && sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique &&
			strings.HasSuffix(sqliteErr.Error(), "sandboxes.workspace_id") {
			return fmt.Errorf("%w: workspace already has an unreleased allocation", sandbox.ErrConflict)
		}
		return err
	})
	if err != nil {
		return sandbox.Allocation{}, err
	}
	return record, nil
}

func (s *Store) GetForUser(ctx context.Context, userID, id uuid.UUID) (sandbox.Allocation, error) {
	var record sandbox.Allocation
	err := s.db.WithContext(ctx).Table("sandboxes").Select("sandboxes.*").
		Joins("JOIN agent_sessions ON sandboxes.session_id = agent_sessions.id").
		Where("sandboxes.id = ? AND agent_sessions.user_id = ?", id, userID).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return sandbox.Allocation{}, sandbox.ErrNotFound
	}
	return record, err
}

// Transition compares the observed state before changing the allocation. A
// caller may supply the provider runtime when its exact external ID is known.
func (s *Store) Transition(ctx context.Context, record *sandbox.Allocation, next sandbox.AllocationStatus, runtime *sandbox.Runtime) error {
	at := now()
	updates := map[string]any{"status": next, "updated_at": at.Format(database.SQLiteTimestamp)}
	if runtime != nil {
		if runtime.ID != record.ID.String() || runtime.Provider != record.SandboxProvider || runtime.ExternalID == "" ||
			(record.ExternalID != nil && *record.ExternalID != runtime.ExternalID) {
			return sandbox.ErrConflict
		}
		updates["external_id"] = runtime.ExternalID
		updates["runtime_state"] = runtime.State
	}
	if next == sandbox.Released {
		updates["released_at"] = at.Format(database.SQLiteTimestamp)
	}
	result := s.db.WithContext(ctx).Table("sandboxes").
		Where("id = ? AND generation = ? AND status = ? AND released_at IS NULL", record.ID, record.Generation, record.Status).
		Updates(updates)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return sandbox.ErrConflict
	}
	record.Status = next
	record.UpdatedAt = at
	if runtime != nil {
		record.ExternalID = &runtime.ExternalID
		record.RuntimeState = &runtime.State
	}
	if next == sandbox.Released {
		record.ReleasedAt = &at
	}
	return nil
}

func now() time.Time { return time.Now().UTC().Truncate(time.Microsecond) }
