-- +goose Up
-- Persist each session's last advertised ACP slash commands and prompt
-- capabilities so clients can render the composer controls even while the
-- sandbox container is idle, and track session image attachments stored in the
-- session's bind-mounted state directory.
ALTER TABLE project_sessions ADD COLUMN commands_json TEXT NOT NULL DEFAULT '[]';
ALTER TABLE project_sessions ADD COLUMN prompt_capabilities_json TEXT NOT NULL DEFAULT '{}';

CREATE TABLE session_attachments (
    id TEXT PRIMARY KEY NOT NULL,
    session_id TEXT NOT NULL REFERENCES project_sessions(id) ON DELETE CASCADE,
    mime_type TEXT NOT NULL,
    filename TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    size INTEGER NOT NULL DEFAULT 0,
    width INTEGER NOT NULL DEFAULT 0,
    height INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL
);

CREATE INDEX idx_session_attachments_session ON session_attachments(session_id, created_at);

-- +goose Down
DROP TABLE IF EXISTS session_attachments;
ALTER TABLE project_sessions DROP COLUMN prompt_capabilities_json;
ALTER TABLE project_sessions DROP COLUMN commands_json;
