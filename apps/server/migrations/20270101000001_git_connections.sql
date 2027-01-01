-- +goose Up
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
    legacy_seal INTEGER NOT NULL DEFAULT 0,
    expires_at TEXT,
    managed INTEGER NOT NULL DEFAULT 0,
    status TEXT NOT NULL CHECK(status IN ('verified','unverified','invalid')),
    status_reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX git_account_id ON git_connections(owner_id,provider,host,account_id) WHERE account_id <> '';
CREATE UNIQUE INDEX git_login ON git_connections(owner_id,provider,host,account_login) WHERE account_login <> '';
CREATE UNIQUE INDEX git_environment ON git_connections(owner_id,provider) WHERE managed=1;

INSERT INTO git_connections(id,owner_id,provider,name,host,account_login,scopes,token_hint,sealed_token,legacy_seal,expires_at,managed,status,status_reason,created_at,updated_at)
SELECT lower(hex(randomblob(16))),owner_id,provider,coalesce(nullif(account_login,''),provider),
       coalesce(nullif(host,''),CASE provider WHEN 'github' THEN 'github.com' WHEN 'gitlab' THEN 'gitlab.com' WHEN 'gitea' THEN 'gitea.com' ELSE '' END),
       account_login,scopes,token_hint,sealed_token,1,expires_at,managed,status,status_reason,created_at,updated_at
FROM git_provider_tokens;

ALTER TABLE user_settings RENAME COLUMN default_git_provider TO default_git_connection_id;
UPDATE user_settings SET default_git_connection_id=coalesce(
 (SELECT id FROM git_connections WHERE owner_id=user_settings.owner_id AND provider=user_settings.default_git_connection_id),'');
ALTER TABLE projects ADD COLUMN git_connection_id TEXT REFERENCES git_connections(id);
UPDATE projects SET git_connection_id=(
 SELECT CASE WHEN count(*)=1 THEN min(id) END FROM git_connections
 WHERE owner_id=(SELECT owner_id FROM instance_state WHERE id=1) AND status <> 'invalid'
 AND lower(substr(projects.repository_url,1,length(host)+9))='https://'||lower(host)||'/'
) WHERE deleted_at IS NULL;
ALTER TABLE project_sessions ADD COLUMN git_connection_id TEXT REFERENCES git_connections(id);
ALTER TABLE project_sessions ADD COLUMN repository_url TEXT NOT NULL DEFAULT '';
UPDATE project_sessions SET (git_connection_id,repository_url)=(
 SELECT git_connection_id,repository_url FROM projects WHERE id=project_sessions.project_id);
CREATE INDEX projects_git_connection ON projects(git_connection_id);
CREATE INDEX sessions_git_connection ON project_sessions(git_connection_id);
DROP TABLE git_provider_tokens;

-- +goose Down
SELECT mobius_git_connections_requires_restoring_a_backup();
