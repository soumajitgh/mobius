-- +goose Up
CREATE TABLE workspaces (
    id TEXT NOT NULL PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users (id) ON DELETE RESTRICT,
    name TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
    repository_url TEXT,
    branch TEXT CHECK (branch IS NULL OR repository_url IS NOT NULL),
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'ready')),
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    UNIQUE (id, user_id)
);
CREATE INDEX workspaces_owner ON workspaces (user_id, created_at, id);

CREATE TABLE agent_sessions (
    id TEXT NOT NULL PRIMARY KEY,
    user_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    provider TEXT NOT NULL,
    sandbox_profile_id TEXT NOT NULL,
    provider_session_id TEXT,
    status TEXT NOT NULL DEFAULT 'created' CHECK (status = 'created'),
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    FOREIGN KEY (workspace_id, user_id) REFERENCES workspaces (id, user_id) ON DELETE RESTRICT,
    UNIQUE (id, workspace_id)
);
CREATE INDEX agent_sessions_owner ON agent_sessions (user_id, created_at, id);
CREATE INDEX agent_sessions_workspace ON agent_sessions (workspace_id, user_id, created_at, id);

-- +goose Down
SELECT mobius_workspaces_require_restoring_a_backup();
