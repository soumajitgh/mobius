-- +goose Up
CREATE TABLE task_settings (
    owner_id TEXT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    mode TEXT NOT NULL CHECK(mode IN ('paused','auto','one','two','four'))
);

CREATE TABLE agent_tasks (
    position INTEGER PRIMARY KEY AUTOINCREMENT,
    id TEXT NOT NULL UNIQUE,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    request_id TEXT NOT NULL,
    session_id TEXT NOT NULL REFERENCES project_sessions(id) ON DELETE CASCADE,
    prompt TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('queued','running','cancelled','failed','done')),
    detail TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE(owner_id,request_id)
);
CREATE INDEX task_board ON agent_tasks(owner_id,status,updated_at);
CREATE INDEX task_queue ON agent_tasks(status,position);
CREATE INDEX task_session ON agent_tasks(session_id,status);
CREATE UNIQUE INDEX one_running_task ON agent_tasks(session_id) WHERE status='running';

-- Record the result in the same transaction as the end of the turn, including
-- turns settled by crash recovery. Only the task owning that turn can finish.
-- +goose StatementBegin
CREATE TRIGGER finish_agent_task AFTER INSERT ON session_events
WHEN NEW.type='turn_ended'
BEGIN
    UPDATE agent_tasks SET
        status=CASE json_extract(NEW.data,'$.stop_reason')
            WHEN 'error' THEN 'failed' WHEN 'cancelled' THEN 'cancelled' ELSE 'done' END,
        detail=CASE WHEN json_extract(NEW.data,'$.stop_reason')='error' THEN
            COALESCE((SELECT substr(json_extract(data,'$.text'),1,500) FROM session_events
                WHERE session_id=NEW.session_id AND seq=NEW.seq-1 AND type='error'),'Turn failed')
            ELSE '' END,
        updated_at=NEW.created_at
    WHERE session_id=NEW.session_id AND status='running';
END;
-- +goose StatementEnd

-- +goose Down
DROP TRIGGER finish_agent_task;
DROP TABLE agent_tasks;
DROP TABLE task_settings;
