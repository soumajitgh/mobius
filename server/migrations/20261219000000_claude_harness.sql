-- +goose Up
-- Relax the hardcoded harness CHECK constraints so Claude Code (and future
-- harnesses validated by session.ValidHarness) can be stored without another
-- table rebuild. Keep project_sessions in place so session_events foreign keys
-- are never disturbed.
ALTER TABLE project_sessions ADD COLUMN harness_kind_v2 TEXT NOT NULL DEFAULT 'opencode'
    CHECK (length(trim(harness_kind_v2)) > 0);
UPDATE project_sessions SET harness_kind_v2 = harness_kind;
ALTER TABLE project_sessions DROP COLUMN harness_kind;
ALTER TABLE project_sessions RENAME COLUMN harness_kind_v2 TO harness_kind;

CREATE TABLE session_preferences_new (
    owner_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    default_harness TEXT NOT NULL CHECK (length(trim(default_harness)) > 0),
    updated_at TEXT NOT NULL
);
INSERT INTO session_preferences_new (owner_id, default_harness, updated_at)
SELECT owner_id, default_harness, updated_at FROM session_preferences;
DROP TABLE session_preferences;
ALTER TABLE session_preferences_new RENAME TO session_preferences;

-- +goose Down
-- Existing sessions or preferences may already use harnesses beyond opencode and codex.
SELECT mobius_claude_harness_requires_restoring_a_backup();
