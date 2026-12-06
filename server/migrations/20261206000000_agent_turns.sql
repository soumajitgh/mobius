-- +goose Up
CREATE TABLE agent_turns (
    id TEXT NOT NULL PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions (id) ON DELETE RESTRICT,
    client_request_id TEXT NOT NULL,
    prompt TEXT NOT NULL CHECK (length(CAST(prompt AS BLOB)) BETWEEN 1 AND 65536),
    status TEXT NOT NULL DEFAULT 'queued' CHECK (status IN (
        'queued', 'dispatching', 'running', 'waiting_approval', 'interrupting', 'unknown',
        'completed', 'failed', 'cancelled', 'interrupted'
    )),
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE UNIQUE INDEX agent_turns_session_request_uq
ON agent_turns (session_id, client_request_id);

CREATE UNIQUE INDEX agent_turns_one_active_per_session_uq
ON agent_turns (session_id)
WHERE status IN ('queued', 'dispatching', 'running', 'waiting_approval', 'interrupting', 'unknown');

CREATE INDEX agent_turns_session_history_idx
ON agent_turns (session_id, created_at DESC, id DESC);

-- +goose Down
SELECT mobius_agent_turns_require_restoring_a_backup();
