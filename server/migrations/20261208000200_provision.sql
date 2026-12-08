-- +goose Up
ALTER TABLE sandboxes ADD COLUMN provision_stage TEXT NOT NULL DEFAULT '';
ALTER TABLE sandboxes ADD COLUMN profile_id TEXT NOT NULL DEFAULT '';
ALTER TABLE sandboxes ADD COLUMN repository_commit TEXT NOT NULL DEFAULT '';
ALTER TABLE sandboxes ADD COLUMN repair_attempts INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sandboxes ADD COLUMN last_error TEXT NOT NULL DEFAULT '';
ALTER TABLE sandboxes ADD COLUMN validation_json TEXT NOT NULL DEFAULT '';
ALTER TABLE sandboxes ADD COLUMN provisioned_at TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE sandboxes DROP COLUMN provisioned_at;
ALTER TABLE sandboxes DROP COLUMN validation_json;
ALTER TABLE sandboxes DROP COLUMN last_error;
ALTER TABLE sandboxes DROP COLUMN repair_attempts;
ALTER TABLE sandboxes DROP COLUMN repository_commit;
ALTER TABLE sandboxes DROP COLUMN profile_id;
ALTER TABLE sandboxes DROP COLUMN provision_stage;
