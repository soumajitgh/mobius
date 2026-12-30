-- +goose Up
ALTER TABLE sessions ADD COLUMN device_model TEXT NOT NULL DEFAULT '' CHECK (length(device_model) <= 80);

-- +goose Down
ALTER TABLE sessions DROP COLUMN device_model;
