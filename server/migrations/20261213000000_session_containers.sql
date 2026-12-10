-- +goose Up
-- Each session runs in its own isolated container derived from the project's
-- provisioned image.
ALTER TABLE project_sessions ADD COLUMN container_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE project_sessions DROP COLUMN container_id;
