-- +goose Up
CREATE TABLE secrets (
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    scope TEXT NOT NULL CHECK (scope IN ('user', 'project', 'session')),
    scope_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL CHECK (length(name) > 0),
    description TEXT NOT NULL DEFAULT '',
    value_hint TEXT NOT NULL DEFAULT '',
    sealed_value BLOB NOT NULL,
    -- Secrets synced from a server environment variable cannot be edited or deleted in Settings.
    managed INTEGER NOT NULL DEFAULT 0 CHECK (managed IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (owner_id, scope, scope_id, name),
    CHECK ((scope = 'user' AND scope_id = '') OR (scope != 'user' AND length(scope_id) > 0))
);

CREATE INDEX idx_secrets_owner_scope ON secrets (owner_id, scope, scope_id);

-- +goose Down
DROP TABLE secrets;
