# PostgreSQL migrations

Keep versioned Goose SQL files here. Name each file `YYYYMMDDHHMMSS_feature_change.sql` and include `-- +goose Up` and `-- +goose Down` sections. For an irreversible change, make the Down section fail explicitly so Goose keeps the version recorded as applied. Add the first migration when a feature needs a durable schema.

From the repository root, run `make migrate-status` to inspect the development database, `make migrate-up` to apply pending migrations, and `make migrate-down` to roll back the most recent migration. These commands use the same database settings as the Compose server. [Goose SQL syntax](https://pressly.github.io/goose/documentation/annotations/)
