-- +goose Up
-- One-minute averages and peaks behind the monitoring page's long ranges.
-- The server prunes buckets older than seven days.
CREATE TABLE metric_rollups (
    series TEXT NOT NULL CHECK (length(series) > 0),
    bucket INTEGER NOT NULL,
    avg REAL NOT NULL,
    max REAL NOT NULL,
    samples INTEGER NOT NULL CHECK (samples > 0),
    PRIMARY KEY (series, bucket)
) WITHOUT ROWID;

CREATE INDEX metric_rollups_bucket ON metric_rollups (bucket);

-- +goose Down
DROP TABLE metric_rollups;
