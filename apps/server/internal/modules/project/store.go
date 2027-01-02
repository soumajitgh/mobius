package project

import (
	"context"
	"errors"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
	"gorm.io/gorm"
)

type store struct{ db *gorm.DB }

type projectRecord struct {
	ID                string  `gorm:"column:id;primaryKey"`
	Name              string  `gorm:"column:name"`
	Description       string  `gorm:"column:description"`
	GitConnectionID   string  `gorm:"column:git_connection_id;default:null"`
	RepositoryURL     string  `gorm:"column:repository_url"`
	DefaultBranch     string  `gorm:"column:default_branch"`
	SetupInstructions string  `gorm:"column:setup_instructions"`
	SandboxImage      string  `gorm:"column:sandbox_image"`
	CreatedAt         string  `gorm:"column:created_at"`
	UpdatedAt         string  `gorm:"column:updated_at"`
	DeletedAt         *string `gorm:"column:deleted_at"`
	StarredAt         string  `gorm:"column:starred_at"`
}

func (projectRecord) TableName() string { return "projects" }

func (r projectRecord) toProject() (*Project, error) {
	p := Project{
		ID:                r.ID,
		Name:              r.Name,
		Description:       r.Description,
		RepositoryURL:     r.RepositoryURL,
		GitConnectionID:   r.GitConnectionID,
		DefaultBranch:     r.DefaultBranch,
		SetupInstructions: r.SetupInstructions,
		SandboxImage:      r.SandboxImage,
	}
	var err error
	if p.CreatedAt, err = database.ParseTimestamp(r.CreatedAt); err != nil {
		return nil, err
	}
	if p.UpdatedAt, err = database.ParseTimestamp(r.UpdatedAt); err != nil {
		return nil, err
	}
	if r.StarredAt != "" {
		if p.StarredAt, err = database.ParseTimestamp(r.StarredAt); err != nil {
			return nil, err
		}
	}
	return &p, nil
}

func getProject(ctx context.Context, db *gorm.DB, id string) (*Project, error) {
	var rec projectRecord
	if err := db.WithContext(ctx).
		Where("id = ? AND deleted_at IS NULL", id).
		Take(&rec).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return rec.toProject()
}

func (s store) list(ctx context.Context) ([]Project, error) {
	var recs []projectRecord
	if err := s.db.WithContext(ctx).
		Where("deleted_at IS NULL").
		Order("rowid").
		Find(&recs).Error; err != nil {
		return nil, err
	}
	projects := make([]Project, 0, len(recs))
	for _, rec := range recs {
		p, err := rec.toProject()
		if err != nil {
			return nil, err
		}
		projects = append(projects, *p)
	}
	return projects, nil
}

func insertProject(ctx context.Context, tx *gorm.DB, p *Project) error {
	rec := projectRecord{
		ID:                p.ID,
		Name:              p.Name,
		Description:       p.Description,
		RepositoryURL:     p.RepositoryURL,
		GitConnectionID:   p.GitConnectionID,
		DefaultBranch:     p.DefaultBranch,
		SetupInstructions: p.SetupInstructions,
		SandboxImage:      p.SandboxImage,
		CreatedAt:         database.FormatTimestamp(p.CreatedAt),
		UpdatedAt:         database.FormatTimestamp(p.UpdatedAt),
	}
	return tx.WithContext(ctx).Create(&rec).Error
}

func updateProject(ctx context.Context, tx *gorm.DB, p *Project) error {
	return tx.WithContext(ctx).
		Model(&projectRecord{}).
		Where("id = ? AND deleted_at IS NULL", p.ID).
		Updates(map[string]any{
			"name":               p.Name,
			"description":        p.Description,
			"repository_url":     p.RepositoryURL,
			"git_connection_id":  gorm.Expr("NULLIF(?, '')", p.GitConnectionID),
			"default_branch":     p.DefaultBranch,
			"setup_instructions": p.SetupInstructions,
			"sandbox_image":      p.SandboxImage,
			"updated_at":         database.FormatTimestamp(p.UpdatedAt),
		}).Error
}

func (s store) delete(ctx context.Context, id string) error {
	now := database.FormatTimestamp(time.Now())
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		res := tx.
			Model(&projectRecord{}).
			Where("id = ? AND deleted_at IS NULL", id).
			Updates(map[string]any{"git_connection_id": nil, "deleted_at": now, "updated_at": now})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrNotFound
		}
		return secretstore.DeleteScopeByIDTx(tx, secretstore.ScopeProject, id)
	})
}

// setStarred stars or unstars a project. Starring keeps the original time
// when the project is already starred. It leaves updated_at alone: a star is
// not an edit.
func (s store) setStarred(ctx context.Context, id string, starred bool) error {
	var val any
	if starred {
		val = gorm.Expr("CASE WHEN starred_at='' THEN ? ELSE starred_at END", database.FormatTimestamp(time.Now()))
	} else {
		val = ""
	}
	res := s.db.WithContext(ctx).
		Model(&projectRecord{}).
		Where("id = ? AND deleted_at IS NULL", id).
		Update("starred_at", val)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return ErrNotFound
	}
	return nil
}
