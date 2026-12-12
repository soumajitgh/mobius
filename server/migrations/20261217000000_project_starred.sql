-- +goose Up
-- Starred projects are pinned to the top of project lists. Empty string
-- means unstarred.
ALTER TABLE projects ADD COLUMN starred_at TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE projects DROP COLUMN starred_at;
