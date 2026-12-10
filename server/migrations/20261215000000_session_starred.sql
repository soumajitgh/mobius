-- +goose Up
-- Starred sessions are pinned to the top of their project in the sidebar,
-- ordered most recently starred first. Empty string means unstarred.
ALTER TABLE project_sessions ADD COLUMN starred_at TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE project_sessions DROP COLUMN starred_at;
