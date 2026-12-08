-- +goose Up
ALTER TABLE projects RENAME TO legacy_projects;

CREATE TABLE projects (
    id TEXT PRIMARY KEY NOT NULL,
    name TEXT NOT NULL CHECK(length(trim(name)) > 0),
    description TEXT NOT NULL DEFAULT '',
    repository_url TEXT NOT NULL DEFAULT '',
    default_branch TEXT NOT NULL DEFAULT '',
    setup_instructions TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    deleted_at TEXT
);

INSERT INTO projects (rowid, id, name, description, repository_url, default_branch, created_at, updated_at, deleted_at)
SELECT rowid, id, name, description, repository_url, default_branch, created_at, updated_at, deleted_at
FROM legacy_projects;

CREATE TABLE sandboxes (
    id TEXT PRIMARY KEY NOT NULL,
    project_id TEXT NOT NULL UNIQUE REFERENCES projects(id),
    base_image_id TEXT CHECK(length(base_image_id) = 71 AND substr(base_image_id, 1, 7) = 'sha256:' AND substr(base_image_id, 8) NOT GLOB '*[^0-9a-f]*'),
    image_id TEXT CHECK(length(image_id) = 71 AND substr(image_id, 1, 7) = 'sha256:' AND substr(image_id, 8) NOT GLOB '*[^0-9a-f]*'),
    image_tag TEXT,
    container_id TEXT,
    status TEXT NOT NULL CHECK(status IN ('pending', 'provisioning', 'ready', 'running', 'stopped', 'failed')),
    health TEXT NOT NULL CHECK(health IN ('unknown', 'healthy', 'unhealthy')),
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

-- Preserve the project pin even if a newer version exists or the old tag moved.
-- Legacy runtime containers used Docker volumes and are left untouched.
INSERT INTO sandboxes (id, project_id, base_image_id, image_id, image_tag, status, health, created_at, updated_at)
SELECT lower(hex(randomblob(16))), p.id,
       CASE WHEN length(e.base_image) = 71 AND substr(e.base_image, 1, 7) = 'sha256:'
                 AND substr(e.base_image, 8) NOT GLOB '*[^0-9a-f]*' THEN e.base_image END,
       p.image_id,
       CASE WHEN e.image_id = p.image_id THEN 'mobius/env/' || e.environment_id || ':v' || e.version END,
       'ready', 'unknown', p.created_at, p.updated_at
FROM legacy_projects p JOIN environment_versions e ON e.id = p.environment_version_id
WHERE length(p.image_id) = 71 AND substr(p.image_id, 1, 7) = 'sha256:'
      AND substr(p.image_id, 8) NOT GLOB '*[^0-9a-f]*';

DROP TABLE legacy_projects;
DROP TABLE environment_projects;
DROP TABLE environment_events;
DROP TABLE environment_versions;

-- +goose Down
-- Project pins cannot reconstruct the old environment registry and build history.
SELECT mobius_project_sandboxes_require_restoring_a_backup();
