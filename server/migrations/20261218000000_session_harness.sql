-- +goose Up
-- The harness kind a session runs, chosen when the session is created and
-- never changed: 'opencode' or 'codex'. The harness column keeps the display
-- name of the harness that last started, such as 'OpenCode 2.4.5'.
ALTER TABLE project_sessions ADD COLUMN harness_kind TEXT NOT NULL DEFAULT 'opencode'
    CHECK (harness_kind IN ('opencode', 'codex'));

-- Session settings an account chooses in Settings. A missing row means the
-- defaults.
CREATE TABLE session_preferences (
    owner_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    default_harness TEXT NOT NULL CHECK (default_harness IN ('opencode', 'codex')),
    updated_at TEXT NOT NULL
);

-- +goose Down
DROP TABLE session_preferences;
ALTER TABLE project_sessions DROP COLUMN harness_kind;
