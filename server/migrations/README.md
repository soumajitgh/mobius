# SQLite migrations

Keep versioned Goose SQL files here. Name each file `YYYYMMDDHHMMSS_feature_change.sql` and include `-- +goose Up` and `-- +goose Down` sections. For an irreversible change, make the Down section fail explicitly so Goose keeps the version recorded as applied.

Mobius embeds these migrations and applies pending versions before opening the HTTP listener. Apply schema changes through Goose. The baseline rollback fails explicitly and retains the applied version and identity data. Restore from a backup to roll back the baseline.

Stop the server before running a standalone migration command. From the repository root, use `make migrate-status`, `make migrate-up`, and `make migrate-down` against the Compose volume. For a native server, run `CGO_ENABLED=1 go run -mod=readonly ./cmd/migrate status` from `server/` with the same `MOBIUS_DATA_DIR` as the server. The migration CLI does not need the signing key. [Goose SQL syntax](https://pressly.github.io/goose/documentation/annotations/)
