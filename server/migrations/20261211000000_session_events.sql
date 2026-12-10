-- +goose Up
-- A session's conversation: what the user sent and what the harness reported,
-- in order. Streaming increments are never stored.
CREATE TABLE session_events (
    session_id TEXT NOT NULL REFERENCES project_sessions(id) ON DELETE CASCADE,
    seq INTEGER NOT NULL CHECK(seq > 0),
    type TEXT NOT NULL,
    item_id TEXT NOT NULL DEFAULT '',
    -- The event's text, tool call, plan and stop reason as JSON.
    data TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL,
    PRIMARY KEY (session_id, seq)
) WITHOUT ROWID;

-- +goose Down
DROP TABLE session_events;
