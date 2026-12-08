package sandbox

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const columns = "id, project_id, base_image_id, image_id, image_tag, container_id, status, health, created_at, updated_at, provision_stage, profile_id, repository_commit, last_error, validation_json, provisioned_at, repair_attempts"

type queryer interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type scanner interface{ Scan(...any) error }

func load(ctx context.Context, db queryer, projectID string) (*Sandbox, error) {
	return scan(db.QueryRowContext(ctx, "SELECT "+columns+" FROM sandboxes WHERE project_id=?", projectID))
}

// List returns the sandbox of every active project.
func (m *Lifecycle) List(ctx context.Context) ([]Sandbox, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT "+columns+" FROM sandboxes WHERE project_id IN (SELECT id FROM projects WHERE deleted_at IS NULL)")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Sandbox
	for rows.Next() {
		s, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

func scan(row scanner) (*Sandbox, error) {
	var s Sandbox
	var base, image, tag, container sql.NullString
	var created, updated string
	if err := row.Scan(&s.ID, &s.ProjectID, &base, &image, &tag, &container, &s.Status, &s.Health, &created, &updated, &s.Stage, &s.ProfileID, &s.RepositoryCommit, &s.LastError, &s.ValidationJSON, &s.ProvisionedAt, &s.RepairAttempts); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	s.BaseImageID, s.ImageID, s.ImageTag, s.ContainerID = base.String, image.String, tag.String, container.String
	var err error
	if s.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return nil, err
	}
	if s.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return nil, err
	}
	return &s, nil
}

func insert(ctx context.Context, tx *sql.Tx, s *Sandbox) error {
	now := s.CreatedAt.Format(time.RFC3339Nano)
	_, err := tx.ExecContext(ctx, `
		INSERT INTO sandboxes (id, project_id, status, health, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?) ON CONFLICT(project_id) DO NOTHING`,
		s.ID, s.ProjectID, s.Status, s.Health, now, now)
	return err
}

func saveRuntime(ctx context.Context, tx *sql.Tx, s *Sandbox) error {
	_, err := tx.ExecContext(ctx, `
		UPDATE sandboxes SET container_id=NULLIF(?,''), status=?, health=?, updated_at=? WHERE id=?`,
		s.ContainerID, s.Status, s.Health, time.Now().UTC().Format(time.RFC3339Nano), s.ID)
	return err
}
