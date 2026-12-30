-- +goose Up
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
  harness TEXT NOT NULL,
  version TEXT NOT NULL,
  reason TEXT NOT NULL,
  rejected_at TEXT NOT NULL,
  PRIMARY KEY (harness, version)
);

-- +goose Down
DROP TABLE harness_rejected_versions;
DROP TABLE harness_versions;
