package project

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type store struct{ db *sql.DB }

const projectColumns = "id, name, description, repository_url, default_branch, setup_instructions, sandbox_image, created_at, updated_at"

// selectColumns are the columns read back: projectColumns, then starred_at.
const selectColumns = projectColumns + ", starred_at"

type scanner interface{ Scan(...any) error }

func scanProject(row scanner) (*Project, error) {
	var p Project
	var created, updated, starred string
	if err := row.Scan(&p.ID, &p.Name, &p.Description, &p.RepositoryURL, &p.DefaultBranch, &p.SetupInstructions, &p.SandboxImage, &created, &updated, &starred); err != nil {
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
	if starred != "" {
		if p.StarredAt, err = time.Parse(time.RFC3339Nano, starred); err != nil {
			return nil, err
		}
	}
	return &p, nil
}

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func getProject(ctx context.Context, db queryer, id string) (*Project, error) {
	return scanProject(db.QueryRowContext(ctx, "SELECT "+selectColumns+" FROM projects WHERE id=? AND deleted_at IS NULL", id))
}

func (s store) list(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT "+selectColumns+" FROM projects WHERE deleted_at IS NULL ORDER BY rowid")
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
		INSERT INTO projects (`+projectColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Description, p.RepositoryURL, p.DefaultBranch, p.SetupInstructions, p.SandboxImage,
		p.CreatedAt.Format(time.RFC3339Nano), p.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

func updateProject(ctx context.Context, tx *sql.Tx, p *Project) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE projects
		SET name=?, description=?, repository_url=?, default_branch=?, setup_instructions=?, sandbox_image=?, updated_at=?
		WHERE id=? AND deleted_at IS NULL`,
		p.Name, p.Description, p.RepositoryURL, p.DefaultBranch, p.SetupInstructions, p.SandboxImage,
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

// setStarred stars or unstars a project. Starring keeps the original time
// when the project is already starred. It leaves updated_at alone: a star is
// not an edit.
func (s store) setStarred(ctx context.Context, id string, starred bool) error {
	var (
		res sql.Result
		err error
	)
	if starred {
		res, err = s.db.ExecContext(ctx,
			"UPDATE projects SET starred_at=CASE WHEN starred_at='' THEN ? ELSE starred_at END WHERE id=? AND deleted_at IS NULL",
			time.Now().UTC().Format(time.RFC3339Nano), id)
	} else {
		res, err = s.db.ExecContext(ctx, "UPDATE projects SET starred_at='' WHERE id=? AND deleted_at IS NULL", id)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return ErrNotFound
	}
	return nil
}
