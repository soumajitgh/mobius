-- +goose Up
-- The sandbox image a project's sessions run, by its name in
-- MOBIUS_SANDBOX_IMAGES; empty for the Mobius base image.
ALTER TABLE projects ADD COLUMN sandbox_image TEXT NOT NULL DEFAULT '' CHECK (length(sandbox_image) <= 63);

-- +goose Down
ALTER TABLE projects DROP COLUMN sandbox_image;
