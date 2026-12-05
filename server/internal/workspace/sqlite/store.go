package sqlite

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/workspace"
	"gorm.io/gorm"
)

type Store struct {
	db *gorm.DB
}

func New(db *gorm.DB) *Store { return &Store{db: db} }

func (s *Store) Insert(ctx context.Context, record workspace.Workspace) error {
	return s.db.WithContext(ctx).Exec(`INSERT INTO workspaces
		(id, user_id, name, repository_url, branch, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		record.ID, record.UserID, record.Name, record.RepositoryURL, record.Branch, record.Status,
		record.CreatedAt.Format(database.SQLiteTimestamp), record.UpdatedAt.Format(database.SQLiteTimestamp)).Error
}

func (s *Store) GetForUser(ctx context.Context, userID, id uuid.UUID) (workspace.Workspace, error) {
	var record workspace.Workspace
	err := s.db.WithContext(ctx).Table("workspaces").Where("id = ? AND user_id = ?", id, userID).Take(&record).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return workspace.Workspace{}, workspace.ErrNotFound
	}
	return record, err
}

func (s *Store) ListForUser(ctx context.Context, userID uuid.UUID, limit, offset int) ([]workspace.Workspace, error) {
	records := make([]workspace.Workspace, 0)
	err := s.db.WithContext(ctx).Table("workspaces").Where("user_id = ?", userID).
		Order("created_at, id").Limit(limit).Offset(offset).Find(&records).Error
	return records, err
}
