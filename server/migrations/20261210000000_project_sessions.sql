-- +goose Up
CREATE TABLE project_sessions (
    id TEXT PRIMARY KEY NOT NULL,
    project_id TEXT NOT NULL REFERENCES projects(id),
    owner_id TEXT NOT NULL,
    profile_id TEXT NOT NULL,
    title TEXT NOT NULL CHECK(length(trim(title)) > 0),
    status TEXT NOT NULL CHECK(status IN ('starting', 'ready', 'failed')),
    last_error TEXT NOT NULL DEFAULT '',
    -- The harness that last started, such as 'OpenCode 2.4.5', and its own session ID.
    harness TEXT NOT NULL DEFAULT '',
    harness_session_id TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX project_sessions_by_project ON project_sessions(project_id, created_at);

-- +goose Down
DROP TABLE project_sessions;
