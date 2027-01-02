-- +goose Up

-- Instance and authentication

CREATE TABLE instance_state (
    id INTEGER PRIMARY KEY CHECK (id = 1),
    initialized BOOLEAN NOT NULL DEFAULT FALSE CHECK (initialized IN (0, 1)),
    initialized_at TEXT,
    onboarding_completed BOOLEAN NOT NULL DEFAULT FALSE CHECK (onboarding_completed IN (0, 1)),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f', 'now') || '000000Z'),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f', 'now') || '000000Z'),
    owner_id TEXT REFERENCES users(id),
    CHECK (initialized = (initialized_at IS NOT NULL))
);

CREATE TABLE users (
    id TEXT NOT NULL PRIMARY KEY,
    name TEXT NOT NULL CHECK (length(name) <= 100),
    email TEXT NOT NULL CHECK (length(email) <= 254),
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
    is_active BOOLEAN NOT NULL DEFAULT TRUE CHECK (is_active IN (0, 1)),
    last_login_at TEXT,
    password_changed_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f', 'now') || '000000Z'),
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f', 'now') || '000000Z'),
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f', 'now') || '000000Z'),
    deleted_at TEXT
);

CREATE TABLE sessions (
    id TEXT NOT NULL PRIMARY KEY,
    user_id TEXT NOT NULL REFERENCES users (id),
    refresh_token_hash TEXT NOT NULL UNIQUE,
    user_agent TEXT NOT NULL,
    ip_address TEXT,
    expires_at TEXT NOT NULL,
    last_used_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f', 'now') || '000000Z'),
    revoked_at TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%f', 'now') || '000000Z'),
    name TEXT NOT NULL DEFAULT '' CHECK (length(name) <= 80),
    device_model TEXT NOT NULL DEFAULT '' CHECK (length(device_model) <= 80),
    kind TEXT NOT NULL DEFAULT 'unknown' CHECK (kind IN ('mobile', 'web', 'api', 'unknown'))
);

CREATE TABLE refresh_history (
    hash TEXT NOT NULL PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE
);

-- Git connections, projects, monitoring, harnesses and session history

CREATE TABLE git_connections (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    provider TEXT NOT NULL,
    name TEXT NOT NULL,
    host TEXT NOT NULL COLLATE NOCASE,
    account_id TEXT NOT NULL DEFAULT '',
    account_login TEXT NOT NULL DEFAULT '' COLLATE NOCASE,
    scopes TEXT NOT NULL DEFAULT '',
    token_hint TEXT NOT NULL DEFAULT '',
    sealed_token BLOB NOT NULL,
    expires_at TEXT,
    -- Tokens synced from a server environment variable cannot be edited in Settings.
    managed INTEGER NOT NULL DEFAULT 0 CHECK (managed IN (0, 1)),
    status TEXT NOT NULL CHECK (status IN ('verified', 'unverified', 'invalid')),
    status_reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE projects (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL CHECK(length(trim(name)) > 0),
    description TEXT NOT NULL DEFAULT '',
    repository_url TEXT NOT NULL DEFAULT '',
    git_connection_id TEXT REFERENCES git_connections(id),
    default_branch TEXT NOT NULL DEFAULT '',
    setup_instructions TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    deleted_at TEXT,
    starred_at TEXT NOT NULL DEFAULT '',
    sandbox_image TEXT NOT NULL DEFAULT '' CHECK (length(sandbox_image) <= 63)
);

CREATE TABLE metric_rollups (
    series TEXT NOT NULL CHECK (length(series) > 0),
    bucket INTEGER NOT NULL,
    avg REAL NOT NULL,
    max REAL NOT NULL,
    samples INTEGER NOT NULL CHECK (samples > 0),
    PRIMARY KEY (series, bucket)
) WITHOUT ROWID;

CREATE TABLE project_sessions (
    id TEXT PRIMARY KEY NOT NULL,
    project_id TEXT NOT NULL REFERENCES projects(id),
    owner_id TEXT NOT NULL REFERENCES users(id),
    profile_id TEXT NOT NULL,
    title TEXT NOT NULL CHECK(length(trim(title)) > 0),
    status TEXT NOT NULL CHECK(status IN ('starting', 'ready', 'failed')),
    last_error TEXT NOT NULL DEFAULT '',
    -- The harness that last started, such as 'OpenCode 2.4.5', and its own session ID.
    harness TEXT NOT NULL DEFAULT '',
    harness_session_id TEXT NOT NULL DEFAULT '',
    started_at TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    approval TEXT NOT NULL DEFAULT 'auto' CHECK(approval IN ('auto', 'ask')),
    container_id TEXT NOT NULL DEFAULT '',
    starred_at TEXT NOT NULL DEFAULT '',
    pr_number INTEGER NOT NULL DEFAULT 0 CHECK (pr_number >= 0),
    pr_url TEXT NOT NULL DEFAULT '',
    pr_state TEXT NOT NULL DEFAULT '',
    pr_title TEXT NOT NULL DEFAULT '',
    pr_base TEXT NOT NULL DEFAULT '',
    pr_synced_at TEXT NOT NULL DEFAULT '',
    harness_kind TEXT NOT NULL DEFAULT 'opencode'
    CHECK (length(trim(harness_kind)) > 0),
    commands_json TEXT NOT NULL DEFAULT '[]',
    prompt_capabilities_json TEXT NOT NULL DEFAULT '{}',
    git_connection_id TEXT REFERENCES git_connections(id),
    repository_url TEXT NOT NULL DEFAULT ''
);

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

CREATE TABLE push_devices (
    token TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    platform TEXT NOT NULL CHECK (platform IN ('ios', 'android')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE TABLE secrets (
    owner_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    scope TEXT NOT NULL CHECK (scope IN ('user', 'project', 'session')),
    scope_id TEXT NOT NULL DEFAULT '',
    name TEXT NOT NULL CHECK (length(name) > 0),
    description TEXT NOT NULL DEFAULT '',
    value_hint TEXT NOT NULL DEFAULT '',
    sealed_value BLOB NOT NULL,
    -- Secrets synced from a server environment variable cannot be edited or deleted in Settings.
    managed INTEGER NOT NULL DEFAULT 0 CHECK (managed IN (0, 1)),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (owner_id, scope, scope_id, name),
    CHECK ((scope = 'user' AND scope_id = '') OR (scope != 'user' AND length(scope_id) > 0))
);

-- Harness versions

-- The version of each harness sessions run. An empty current_version or
-- previous_version is the version the sandbox image bundles.
CREATE TABLE harness_versions (
    harness TEXT PRIMARY KEY,
    auto_update BOOLEAN NOT NULL DEFAULT TRUE CHECK (auto_update IN (0, 1)),
    current_version TEXT NOT NULL DEFAULT '',
    previous_version TEXT NOT NULL DEFAULT '',
    latest_version TEXT NOT NULL DEFAULT '',
    last_error TEXT NOT NULL DEFAULT '',
    checked_at TEXT NOT NULL DEFAULT ''
);

-- Versions that failed on this server or that the owner switched away from.
-- Automatic updates skip them.
CREATE TABLE harness_rejected_versions (
    harness TEXT NOT NULL REFERENCES harness_versions(harness) ON DELETE CASCADE,
    version TEXT NOT NULL,
    reason TEXT NOT NULL,
    rejected_at TEXT NOT NULL,
    PRIMARY KEY (harness, version)
);

-- Account preferences

CREATE TABLE user_settings (
    owner_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    default_harness TEXT NOT NULL DEFAULT 'opencode' CHECK (length(trim(default_harness)) > 0),
    default_git_connection_id TEXT REFERENCES git_connections(id) ON DELETE SET NULL,
    git_author_name TEXT NOT NULL DEFAULT '' CHECK (length(git_author_name) <= 100),
    git_author_email TEXT NOT NULL DEFAULT '' CHECK (length(git_author_email) <= 254),
    updated_at TEXT NOT NULL
);

-- Attachments

CREATE TABLE session_attachments (
    id TEXT PRIMARY KEY NOT NULL,
    session_id TEXT NOT NULL REFERENCES project_sessions(id) ON DELETE CASCADE,
    mime_type TEXT NOT NULL,
    filename TEXT NOT NULL,
    name TEXT NOT NULL DEFAULT '',
    size INTEGER NOT NULL DEFAULT 0 CHECK (size >= 0),
    width INTEGER NOT NULL DEFAULT 0 CHECK (width >= 0),
    height INTEGER NOT NULL DEFAULT 0 CHECK (height >= 0),
    created_at TEXT NOT NULL
);

-- Task queue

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

CREATE UNIQUE INDEX users_email ON users (lower(email));

CREATE INDEX sessions_user ON sessions (user_id);

CREATE INDEX sessions_expiry ON sessions (expires_at);

CREATE INDEX refresh_history_session ON refresh_history (session_id);

CREATE UNIQUE INDEX users_single_account ON users ((1)) WHERE deleted_at IS NULL;

CREATE INDEX git_connections_owner ON git_connections (owner_id, provider, created_at, id);

CREATE UNIQUE INDEX git_account_id ON git_connections(owner_id, provider, host, account_id) WHERE account_id <> '';

CREATE UNIQUE INDEX git_login ON git_connections(owner_id, provider, host, account_login) WHERE account_login <> '';

CREATE UNIQUE INDEX git_environment ON git_connections(owner_id, provider) WHERE managed = 1;

CREATE INDEX projects_git_connection ON projects(git_connection_id);

CREATE INDEX sessions_git_connection ON project_sessions(git_connection_id);

CREATE INDEX metric_rollups_bucket ON metric_rollups (bucket);

CREATE INDEX project_sessions_by_project ON project_sessions(project_id, created_at);

CREATE INDEX project_sessions_owner ON project_sessions(owner_id, project_id);

CREATE INDEX session_events_turns ON session_events(session_id, item_id, seq) WHERE type IN ('turn_started', 'turn_ended');

CREATE INDEX push_devices_by_owner ON push_devices(owner_id);

CREATE INDEX idx_session_attachments_session ON session_attachments(session_id, created_at);

CREATE INDEX task_board ON agent_tasks(owner_id,status,updated_at);

CREATE INDEX task_page ON agent_tasks(owner_id,position DESC);

CREATE INDEX task_queue ON agent_tasks(status,position);

CREATE INDEX task_session ON agent_tasks(session_id,status);

CREATE UNIQUE INDEX one_running_task ON agent_tasks(session_id) WHERE status='running';

-- +goose StatementBegin
CREATE TRIGGER finish_agent_task AFTER INSERT ON session_events
WHEN NEW.type='turn_ended'
BEGIN
    UPDATE agent_tasks SET
        status=CASE json_extract(NEW.data,'$.stop_reason')
            WHEN 'error' THEN 'failed' WHEN 'cancelled' THEN 'cancelled' ELSE 'done' END,
        detail=CASE WHEN json_extract(NEW.data,'$.stop_reason')='error' THEN
            COALESCE((SELECT substr(json_extract(data,'$.text'),1,500) FROM session_events
                WHERE session_id=NEW.session_id
                  AND type='error'
                  AND seq < NEW.seq
                  AND seq > COALESCE((SELECT MAX(seq) FROM session_events
                      WHERE session_id=NEW.session_id AND type='turn_started' AND seq < NEW.seq), 0)
                ORDER BY seq DESC LIMIT 1),'Turn failed')
            ELSE '' END,
        updated_at=NEW.created_at
    WHERE session_id=NEW.session_id AND status='running';
END;
-- +goose StatementEnd

INSERT INTO instance_state (id) VALUES (1);

-- +goose Down
-- Restore a backup to roll back the baseline.
SELECT mobius_baseline_requires_restoring_a_backup();
