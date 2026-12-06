// Package sqlite stores agent turns in the control-plane SQLite database.
package sqlite

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/session"
	sessionsqlite "github.com/soumajitgh/mobius/server/internal/session/sqlite"
	"github.com/soumajitgh/mobius/server/internal/turn"
	"gorm.io/gorm"
)

type Store struct {
	db *gorm.DB
}

func New(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) Transact(ctx context.Context, run func(turn.SubmissionTx) error) error {
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return run(submissionTx{db: tx})
	})
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) && (sqliteErr.Code == sqlite3.ErrBusy || sqliteErr.Code == sqlite3.ErrLocked) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("%w: %w", turn.ErrStorageBusy, err)
	}
	return err
}

type submissionTx struct {
	db *gorm.DB
}

func (tx submissionTx) GetOwnedSession(ctx context.Context, userID, sessionID uuid.UUID) (session.Session, error) {
	return sessionsqlite.New(tx.db).GetForUser(ctx, userID, sessionID)
}

func (tx submissionTx) FindRequest(ctx context.Context, sessionID, requestID uuid.UUID) (turn.Turn, bool, error) {
	var record turn.Turn
	err := tx.db.WithContext(ctx).Table("agent_turns").
		Where("session_id = ? AND client_request_id = ?", sessionID, requestID).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return turn.Turn{}, false, nil
	}
	return record, err == nil, err
}

func (tx submissionTx) InsertQueued(ctx context.Context, record turn.Turn) error {
	err := tx.db.WithContext(ctx).Exec(`INSERT INTO agent_turns
		(id, session_id, client_request_id, prompt, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		record.ID, record.SessionID, record.ClientRequestID, record.Prompt, turn.Queued,
		record.CreatedAt.Format(database.SQLiteTimestamp), record.UpdatedAt.Format(database.SQLiteTimestamp)).Error
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) && (sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique ||
		sqliteErr.ExtendedCode == sqlite3.ErrConstraintPrimaryKey) {
		return fmt.Errorf("%w: %w", turn.ErrInsertCollision, err)
	}
	return err
}

func (tx submissionTx) HasActive(ctx context.Context, sessionID uuid.UUID) (bool, error) {
	// Match the partial index predicate so SQLite can answer this from the index.
	var active bool
	err := tx.db.WithContext(ctx).Raw(`SELECT EXISTS (
		SELECT 1 FROM agent_turns WHERE session_id = ?
		AND status IN ('queued', 'dispatching', 'running', 'waiting_approval', 'interrupting', 'unknown')
	)`, sessionID).Scan(&active).Error
	return active, err
}
