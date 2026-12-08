package project

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"time"
)

type store struct{ db *sql.DB }

const projectColumns = "id, name, description, repository_url, default_branch, environment_id, image_id, created_at, updated_at"

type scanner interface{ Scan(...any) error }

func scanProject(row scanner) (*Project, error) {
	var p Project
	var created, updated string
	if err := row.Scan(&p.ID, &p.Name, &p.Description, &p.RepositoryURL, &p.DefaultBranch, &p.EnvironmentID, &p.ImageID, &created, &updated); err != nil {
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

var imageIDPattern = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)

// Resolve in the same write transaction that pins the image. Instance ownership
// follows the existing single-account environment registry.
func resolveEnvironment(ctx context.Context, tx *sql.Tx, id string) (version, image string, err error) {
	err = tx.QueryRowContext(ctx, `
		SELECT ev.id, ev.image_id
		FROM environment_versions ev
		JOIN instance_state instance ON instance.id=1 AND instance.owner_id=ev.owner_id
		JOIN users owner ON owner.id=ev.owner_id AND owner.is_active AND owner.deleted_at IS NULL
		WHERE ev.environment_id=? AND ev.status='ready'
		ORDER BY ev.version DESC LIMIT 1`, id).Scan(&version, &image)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrEnvironmentNotReady
	}
	if err != nil {
		return "", "", fmt.Errorf("resolve project environment: %w", err)
	}
	if !imageIDPattern.MatchString(image) {
		return "", "", ErrEnvironmentNotReady
	}
	return version, image, nil
}

func insertProject(ctx context.Context, tx *sql.Tx, p *Project, version string) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO projects (`+projectColumns+`, environment_version_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		p.ID, p.Name, p.Description, p.RepositoryURL, p.DefaultBranch, p.EnvironmentID, p.ImageID,
		p.CreatedAt.Format(time.RFC3339Nano), p.UpdatedAt.Format(time.RFC3339Nano), version)
	return err
}

func updateProject(ctx context.Context, tx *sql.Tx, p *Project, version string) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE projects
		SET name=?, description=?, repository_url=?, default_branch=?, environment_id=?,
			image_id=?, environment_version_id=COALESCE(NULLIF(?, ''), environment_version_id), updated_at=?
		WHERE id=? AND deleted_at IS NULL`,
		p.Name, p.Description, p.RepositoryURL, p.DefaultBranch, p.EnvironmentID,
		p.ImageID, version, p.UpdatedAt.Format(time.RFC3339Nano), p.ID)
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
