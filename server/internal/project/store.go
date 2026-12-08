package project

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type store struct{ db *sql.DB }

const projectColumns = "id, name, description, repository_url, default_branch, setup_instructions, created_at, updated_at"

type scanner interface{ Scan(...any) error }

func scanProject(row scanner) (*Project, error) {
	var p Project
	var created, updated string
	if err := row.Scan(&p.ID, &p.Name, &p.Description, &p.RepositoryURL, &p.DefaultBranch, &p.SetupInstructions, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	var err error
	if p.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return nil, err
	}
	if p.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return nil, err
	}
	return &p, nil
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func getProject(ctx context.Context, db queryer, id string) (*Project, error) {
	return scanProject(db.QueryRowContext(ctx, "SELECT "+projectColumns+" FROM projects WHERE id=? AND deleted_at IS NULL", id))
}

func (s store) list(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+projectColumns+" FROM projects WHERE deleted_at IS NULL ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	projects := []Project{}
	for rows.Next() {
		p, err := scanProject(rows)
		if err != nil {
			return nil, err
		}
		projects = append(projects, *p)
	}
	return projects, rows.Err()
}

func insertProject(ctx context.Context, tx *sql.Tx, p *Project) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO projects (`+projectColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Description, p.RepositoryURL, p.DefaultBranch, p.SetupInstructions,
		p.CreatedAt.Format(time.RFC3339Nano), p.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

func updateProject(ctx context.Context, tx *sql.Tx, p *Project) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE projects
		SET name=?, description=?, repository_url=?, default_branch=?, setup_instructions=?, updated_at=?
		WHERE id=? AND deleted_at IS NULL`,
		p.Name, p.Description, p.RepositoryURL, p.DefaultBranch, p.SetupInstructions,
		p.UpdatedAt.Format(time.RFC3339Nano), p.ID)
	return err
}

func (s store) delete(ctx context.Context, id string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := s.db.ExecContext(ctx,
		"UPDATE projects SET deleted_at=?, updated_at=? WHERE id=? AND deleted_at IS NULL", now, now, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}
