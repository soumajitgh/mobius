package sqlite

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/session"
	workspacesqlite "github.com/soumajitgh/mobius/server/internal/workspace/sqlite"
	"gorm.io/gorm"
)

type Store struct {
	db *gorm.DB
}

func New(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) InsertForOwnedWorkspace(ctx context.Context, record session.Session, validate func() error) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := workspacesqlite.New(tx).GetForUser(ctx, record.UserID, record.WorkspaceID); err != nil {
			return err
		}
		if err := validate(); err != nil {
			return err
		}
		return tx.Exec(`INSERT INTO agent_sessions
			(id, user_id, workspace_id, provider, sandbox_profile_id, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			record.ID, record.UserID, record.WorkspaceID, record.Provider, record.SandboxProfileID, record.Status,
			record.CreatedAt.Format(database.SQLiteTimestamp), record.UpdatedAt.Format(database.SQLiteTimestamp)).Error
	})
}

func (s *Store) GetForUser(ctx context.Context, userID, id uuid.UUID) (session.Session, error) {
	var record session.Session
	err := s.db.WithContext(ctx).Table("agent_sessions").Where("id = ? AND user_id = ?", id, userID).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return session.Session{}, session.ErrNotFound
	}
	return record, err
}

func (s *Store) ListForWorkspace(ctx context.Context, userID, workspaceID uuid.UUID, limit, offset int) ([]session.Session, error) {
	records := make([]session.Session, 0)
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if _, err := workspacesqlite.New(tx).GetForUser(ctx, userID, workspaceID); err != nil {
			return err
		}
		return tx.Table("agent_sessions").Where("workspace_id = ? AND user_id = ?", workspaceID, userID).
			Order("created_at, id").Limit(limit).Offset(offset).Find(&records).Error
	})
	return records, err
}
