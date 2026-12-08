-- +goose Up
CREATE TABLE projects (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL CHECK(length(trim(name)) > 0),
    description TEXT NOT NULL DEFAULT '',
    repository_url TEXT NOT NULL DEFAULT '',
    default_branch TEXT NOT NULL DEFAULT '',
    environment_id TEXT NOT NULL,
    environment_version_id TEXT NOT NULL REFERENCES environment_versions(id),
    image_id TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    deleted_at TEXT
);
CREATE INDEX projects_environment_version ON projects(environment_version_id);

-- +goose Down
DROP TABLE projects;
