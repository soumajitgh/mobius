-- +goose Up
CREATE TABLE git_provider_tokens (
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider TEXT NOT NULL CHECK (length(provider) > 0),
    account_login TEXT NOT NULL DEFAULT '',
    scopes TEXT NOT NULL DEFAULT '',
    token_hint TEXT NOT NULL DEFAULT '',
    sealed_token BLOB NOT NULL,
    expires_at TEXT,
    -- Tokens synced from a server environment variable cannot be edited in Settings.
    managed INTEGER NOT NULL DEFAULT 0 CHECK (managed IN (0, 1)),
    status TEXT NOT NULL DEFAULT 'verified' CHECK (status IN ('verified', 'unverified', 'invalid')),
    status_reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (owner_id, provider)
);

-- +goose Down
DROP TABLE git_provider_tokens;
