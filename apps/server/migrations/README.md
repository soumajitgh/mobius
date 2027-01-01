# SQLite migrations

Keep versioned Goose SQL files here. Name each file `YYYYMMDDHHMMSS_feature_change.sql` and include `-- +goose Up` and `-- +goose Down` sections. For an irreversible change, make the Down section fail explicitly so Goose keeps the version recorded as applied.

Mobius embeds these migrations and applies pending versions before opening the HTTP listener. Apply schema changes through Goose. The baseline rollback fails explicitly and retains the applied version and identity data. Restore from a backup to roll back the baseline.

Stop the server before running a standalone migration command. From the repository root, use `make migrate-status`, `make migrate-up`, and `make migrate-down` against the Compose volume. For a native server, run `CGO_ENABLED=1 go run -mod=readonly ./cmd/migrate status` from `apps/server/` with the same `MOBIUS_SERVER_DATA_DIR` as the server. The migration CLI does not need the signing key. [Goose SQL syntax](https://pressly.github.io/goose/documentation/annotations/)

## Pre-launch databases

Fresh installations apply `20261216000001_initial.sql`. Leave this file unchanged after release and add new timestamped migrations. The server and CLI reject the old migration history before running Goose.

To retain a development instance, stop the old server and back up its entire data directory and signing secret. If the database is behind, use the pre-launch code at `d791054` to apply the old chain through `20261225000000_agent_tasks.sql` on a copy. The converter requires all 26 versions and the matching final schema.

From the repository root, use Python 3 with SQLite support. For example, with the default Make development directory and a new private destination outside the checkout, run the following in a shell that stops on errors.

```sh
set -e
next="$(mktemp -d "$HOME/mobius-converted.XXXXXXXX")"
mkdir "$next/db"
python3 scripts/convert-prelaunch.py .mobius/db/mobius.db "$next/db/mobius.db"
for folder in credentials projects; do
  if [ -d ".mobius/$folder" ]; then cp -Rp ".mobius/$folder" "$next/"; fi
done
(cd apps/server && MOBIUS_SERVER_DATA_DIR="$next" CGO_ENABLED=1 go run -mod=readonly ./cmd/migrate status)
printf 'Converted data directory %s\n' "$next"
```

The script opens the source read-only, checks the copy against the initial schema and verifies integrity and foreign keys. It replaces only the copy's migration history and refuses an existing destination. For Compose, work from an offline copy of the volume. Keep the original volume available for recovery.

Use the original signing secret with the new data directory. Verify the migration status, sign-in, projects, session history and credentials before switching over. To revert, use the original binary with the untouched original data directory. Changes made after switching over are only in the new copy.

## Upgrade Git connections

Before applying `20270101000001_git_connections.sql`, stop the server and back up the data directory and server secret. The migration assigns IDs to existing tokens and translates the saved default. It binds projects to a single matching non-invalid connection by HTTPS host and leaves ambiguous matches anonymous. Existing sessions inherit the project's repository URL and selection. Review projects with custom hosts before starting new sessions.

The SQL migrator preserves encrypted tokens. The next server start or secret rotation uses the original key to reseal each token for its connection ID and host. To roll back, restore the backup with the original secret and binary.
