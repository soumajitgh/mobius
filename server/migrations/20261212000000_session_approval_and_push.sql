-- +goose Up
-- When a session's harness asks before acting: 'auto' runs the session's
-- allowed tools without asking; 'ask' asks before shell commands and edits.
ALTER TABLE project_sessions ADD COLUMN approval TEXT NOT NULL DEFAULT 'auto' CHECK(approval IN ('auto', 'ask'));

-- Devices that receive push notifications for their account's sessions.
CREATE TABLE push_devices (
    token TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL,
    platform TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX push_devices_by_owner ON push_devices(owner_id);

-- +goose Down
DROP TABLE push_devices;
ALTER TABLE project_sessions DROP COLUMN approval;
