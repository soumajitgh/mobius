-- +goose Up
ALTER TABLE git_provider_tokens ADD COLUMN host TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE git_provider_tokens DROP COLUMN host;
