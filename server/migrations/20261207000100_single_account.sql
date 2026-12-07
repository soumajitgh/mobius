-- +goose Up
ALTER TABLE instance_state ADD COLUMN owner_id TEXT REFERENCES users(id);

UPDATE instance_state
SET owner_id = (
    SELECT id FROM users WHERE role = 'admin'
    ORDER BY (deleted_at IS NOT NULL OR NOT is_active), created_at, rowid
    LIMIT 1
);

UPDATE sessions
SET revoked_at = strftime('%Y-%m-%d %H:%M:%f', 'now') || '000'
WHERE revoked_at IS NULL AND user_id IS NOT (SELECT owner_id FROM instance_state WHERE id = 1);

UPDATE users
SET is_active = FALSE,
    deleted_at = coalesce(deleted_at, strftime('%Y-%m-%d %H:%M:%f', 'now') || '000')
WHERE id IS NOT (SELECT owner_id FROM instance_state WHERE id = 1);

CREATE UNIQUE INDEX users_single_account ON users ((1)) WHERE deleted_at IS NULL;

-- +goose Down
-- Account access changed during this migration. Restore a backup to roll back.
SELECT mobius_single_account_requires_restoring_a_backup();
