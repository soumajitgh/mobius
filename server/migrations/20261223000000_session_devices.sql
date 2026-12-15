-- +goose Up
ALTER TABLE sessions ADD COLUMN name TEXT NOT NULL DEFAULT '' CHECK (length(name) <= 80);
ALTER TABLE sessions ADD COLUMN kind TEXT NOT NULL DEFAULT 'unknown' CHECK (kind IN ('mobile', 'web', 'api', 'unknown'));

-- +goose Down
ALTER TABLE sessions DROP COLUMN kind;
ALTER TABLE sessions DROP COLUMN name;
