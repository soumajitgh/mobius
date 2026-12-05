-- +goose Up
CREATE TABLE sandboxes (
    id TEXT NOT NULL PRIMARY KEY,
    session_id TEXT NOT NULL,
    workspace_id TEXT NOT NULL,
    generation INTEGER NOT NULL CHECK (generation > 0),
    sandbox_provider TEXT NOT NULL,
    profile_snapshot TEXT NOT NULL CHECK (json_valid(profile_snapshot)),
    status TEXT NOT NULL CHECK (status IN ('reserved', 'provisioning', 'active', 'releasing', 'released')),
    external_id TEXT,
    runtime_state TEXT CHECK (runtime_state IN ('created', 'running', 'stopped', 'unknown')),
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL,
    released_at DATETIME,
    CHECK ((status = 'released') = (released_at IS NOT NULL)),
    FOREIGN KEY (session_id, workspace_id) REFERENCES agent_sessions (id, workspace_id) ON DELETE RESTRICT,
    UNIQUE (session_id, generation)
);
CREATE UNIQUE INDEX sandboxes_workspace_unreleased ON sandboxes (workspace_id) WHERE released_at IS NULL;

-- +goose Down
SELECT mobius_sandbox_allocations_require_restoring_a_backup();
