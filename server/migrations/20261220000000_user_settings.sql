-- +goose Up
-- Single per-account settings table consolidating harness, Git provider, and
-- Git author preferences. A missing row means all defaults apply.
CREATE TABLE user_settings (
    owner_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    default_harness TEXT NOT NULL DEFAULT 'opencode' CHECK (length(trim(default_harness)) > 0),
    default_git_provider TEXT NOT NULL DEFAULT '',
    git_author_name TEXT NOT NULL DEFAULT '' CHECK (length(git_author_name) <= 100),
    git_author_email TEXT NOT NULL DEFAULT '' CHECK (length(git_author_email) <= 254),
    updated_at TEXT NOT NULL
);

INSERT INTO user_settings (owner_id, default_harness, updated_at)
SELECT owner_id, default_harness, updated_at
FROM session_preferences;

INSERT INTO user_settings (owner_id, git_author_name, git_author_email, updated_at)
SELECT id, git_author_name, git_author_email, updated_at
FROM users
WHERE git_author_name != '' OR git_author_email != ''
ON CONFLICT(owner_id) DO UPDATE SET
    git_author_name = excluded.git_author_name,
    git_author_email = excluded.git_author_email,
    updated_at = excluded.updated_at;

DROP TABLE session_preferences;
ALTER TABLE users DROP COLUMN git_author_email;
ALTER TABLE users DROP COLUMN git_author_name;

-- +goose Down
ALTER TABLE users ADD COLUMN git_author_name TEXT NOT NULL DEFAULT '' CHECK (length(git_author_name) <= 100);
ALTER TABLE users ADD COLUMN git_author_email TEXT NOT NULL DEFAULT '' CHECK (length(git_author_email) <= 254);

UPDATE users
SET git_author_name = COALESCE((SELECT git_author_name FROM user_settings WHERE owner_id = users.id), ''),
    git_author_email = COALESCE((SELECT git_author_email FROM user_settings WHERE owner_id = users.id), '');

CREATE TABLE session_preferences (
    owner_id TEXT PRIMARY KEY NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    default_harness TEXT NOT NULL CHECK (length(trim(default_harness)) > 0),
    updated_at TEXT NOT NULL
);

INSERT INTO session_preferences (owner_id, default_harness, updated_at)
SELECT owner_id, default_harness, updated_at
FROM user_settings;

DROP TABLE user_settings;
