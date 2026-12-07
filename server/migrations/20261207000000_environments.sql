-- +goose Up
CREATE TABLE environment_versions (
    id TEXT PRIMARY KEY NOT NULL,
    owner_id TEXT NOT NULL REFERENCES users(id),
    environment_id TEXT NOT NULL,
    version INTEGER NOT NULL CHECK(version > 0),
    parent_id TEXT REFERENCES environment_versions(id),
    input TEXT NOT NULL CHECK(json_valid(input)),
    base_image TEXT NOT NULL,
    runner_checksum TEXT NOT NULL,
    source_image TEXT NOT NULL,
    suite TEXT NOT NULL,
    status TEXT NOT NULL CHECK(status IN ('pending','building','validating','repairing','ready','unhealthy','failed','cancelled')),
    round INTEGER NOT NULL DEFAULT 0,
    repairs INTEGER NOT NULL DEFAULT 0,
    image_id TEXT NOT NULL DEFAULT '',
    reason TEXT NOT NULL DEFAULT '',
    created TEXT NOT NULL,
    deadline TEXT NOT NULL,
    dirty INTEGER NOT NULL DEFAULT 1,
    UNIQUE(environment_id,version)
);
CREATE INDEX environment_owner ON environment_versions(owner_id, created);
CREATE TABLE environment_events (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    build_id TEXT NOT NULL REFERENCES environment_versions(id),
    timestamp TEXT NOT NULL,
    kind TEXT NOT NULL,
    message TEXT NOT NULL
);
CREATE INDEX environment_replay ON environment_events(build_id,seq);
CREATE TABLE environment_projects (
    owner_id TEXT NOT NULL REFERENCES users(id),
    project_id TEXT NOT NULL,
    version_id TEXT NOT NULL REFERENCES environment_versions(id),
    PRIMARY KEY(owner_id,project_id)
);
-- +goose Down
DROP TABLE environment_projects;
DROP TABLE environment_events;
DROP TABLE environment_versions;
