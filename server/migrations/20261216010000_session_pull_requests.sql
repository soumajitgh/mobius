-- +goose Up
ALTER TABLE project_sessions ADD COLUMN pr_number INTEGER NOT NULL DEFAULT 0;
ALTER TABLE project_sessions ADD COLUMN pr_url TEXT NOT NULL DEFAULT '';
ALTER TABLE project_sessions ADD COLUMN pr_state TEXT NOT NULL DEFAULT '';
ALTER TABLE project_sessions ADD COLUMN pr_title TEXT NOT NULL DEFAULT '';
ALTER TABLE project_sessions ADD COLUMN pr_base TEXT NOT NULL DEFAULT '';
ALTER TABLE project_sessions ADD COLUMN pr_synced_at TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE project_sessions DROP COLUMN pr_synced_at;
ALTER TABLE project_sessions DROP COLUMN pr_base;
ALTER TABLE project_sessions DROP COLUMN pr_title;
ALTER TABLE project_sessions DROP COLUMN pr_state;
ALTER TABLE project_sessions DROP COLUMN pr_url;
ALTER TABLE project_sessions DROP COLUMN pr_number;
