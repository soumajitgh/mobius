-- +goose Up
CREATE TABLE git_provider_tokens (
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider TEXT NOT NULL CHECK (length(provider) > 0),
    host TEXT NOT NULL CHECK (length(host) > 0),
    account_login TEXT NOT NULL DEFAULT '',
    scopes TEXT NOT NULL DEFAULT '',
    token_hint TEXT NOT NULL DEFAULT '',
    sealed_token BLOB NOT NULL,
    expires_at TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (owner_id, provider)
);

-- +goose Down
DROP TABLE git_provider_tokens;
