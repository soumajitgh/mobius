# Local Compose development

Set `MOBIUS_SECRET_TOKEN` in the root `.env` and run `make dev-compose`. Open the admin dashboard at `http://127.0.0.1:8080/admin/`. Compose Watch rebuilds the server as its inputs change. Use `docker compose up -d --build` for a detached run.

| Root `.env` setting | Purpose |
| --- | --- |
| `MOBIUS_SECRET_TOKEN` | Standard padded base64 encoding of at least 32 random bytes |
| `SERVER_HOST_PORT` | Host loopback port, default `8080` |
| `LOG_LEVEL`, `EVENT_RETENTION` | Server logging and in-memory event retention |

Compose mounts the `mobius_data` volume at `/var/lib/mobius`, where Mobius stores `db/mobius.db` along with its WAL sidecars. `docker compose down` retains the volume. Use `docker compose logs -f server` to follow the server logs. For a Linux service or a custom mount, set `MOBIUS_DATA_DIR` to an absolute path on local persistent storage and make it writable by the server account. The container runs as UID/GID `65532:65532`. Run one Mobius server per data directory.

Mobius applies pending migrations before listening. For offline schema maintenance, run `docker compose stop server`, then `make migrate-status`, `make migrate-up`, or `make migrate-down`. Start the server again after the operation. For a native server, stop the process and run `CGO_ENABLED=1 go run -mod=readonly ./cmd/migrate status` from `server/` with the same `MOBIUS_DATA_DIR` as the server. For the default `make dev` and `make dev-backend` database, set it to the absolute path of the checkout’s `.mobius/` directory. [Writing SQL migrations](../server/migrations/README.md)

## Managed sandbox storage

When using the internal sandbox allocation service, set a stable `MOBIUS_SANDBOX_DEPLOYMENT_ID`, build an OpenCode sandbox image with `make build-sandbox-opencode`, and set the model endpoint, model ID, and key in the server environment. The `default` profile uses the configured approved OpenCode image and Docker resource limits. Set `MOBIUS_SANDBOX_DEFAULT_PROFILE_ENABLED=false` to disable new use of the profile.

Set `MOBIUS_DATA_DIR` to a canonical local path. If the server and Docker daemon see different paths for the same storage, set `MOBIUS_SANDBOX_HOST_DATA_DIR` to the daemon-side absolute path. Use a host directory outside Docker's internal data directory. Give the server write access to the data root and its `workspaces` and `sessions` parents. Keep those parents writable only by the server account. A shared group mapped to the sandbox's GID `10001` can grant access to the leaves. In that setup, assign the shared group and setgid bit to the parent directories so new leaves inherit the group. The sandbox mounts only its assigned leaves and the Runner checks write access as UID/GID `10001:10001`.

Releasing a sandbox removes compute and preserves both directories. A stopped runtime keeps its workspace reservation until removal is confirmed. Remove active sandboxes before moving the managed data root. [Environment settings](../server/.env.example)

## Cut over from PostgreSQL

If the PostgreSQL data is disposable, remove the old settings, start Mobius with a fresh SQLite directory or Compose volume, and complete onboarding. For Compose, remove `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, and `POSTGRES_HOST_PORT` from `.env` and from the invoking environment. For native runs, remove `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD`, and `DB_SSLMODE`. Startup detects lingering PostgreSQL settings before creating a SQLite database.

### Retain existing identity data

1. Keep the previous server, its configuration, and the PostgreSQL volume available for recovery. Stop the old Mobius server and any other writers. Keep PostgreSQL running for the backup and export. If necessary, use the previous Compose file and the same Compose project name to run its `db` service.
2. Configure the PostgreSQL client to connect to the old database using its usual libpq settings and credentials. Create a private backup and JSON export in a shell with `pg_dump` and `psql` available.

   ```sh
   umask 077
   cutover_dir=$(mktemp -d)
   pg_dump --format=custom --file="$cutover_dir/postgres.dump"
   psql -X -qAt -v ON_ERROR_STOP=1 >"$cutover_dir/identity.json" <<'SQL'
   SET TIME ZONE 'UTC';
   SELECT jsonb_build_object(
     'instance_state', (SELECT coalesce(jsonb_agg(to_jsonb(s)), '[]'::jsonb) FROM instance_state s),
     'users', (SELECT coalesce(jsonb_agg(to_jsonb(u)), '[]'::jsonb) FROM users u),
     'sessions', (SELECT coalesce(jsonb_agg(to_jsonb(s)), '[]'::jsonb) FROM sessions s),
     'refresh_history', (SELECT coalesce(jsonb_agg(to_jsonb(r)), '[]'::jsonb) FROM refresh_history r)
   );
   SQL
   ```

3. Remove the legacy deployment settings from the new server environment. Point `MOBIUS_DATA_DIR` at a fresh target for native runs, or use a fresh `mobius_data` volume for Compose. Leave the new server stopped. For Compose, apply the baseline and import from the same shell as the export.

   ```sh
   make migrate-up
   docker compose run --rm -T --no-deps --entrypoint /mobius-migrate server \
     -from /dev/stdin import-postgres <"$cutover_dir/identity.json"
   ```

   For a native run, use the same data directory you will use to start the server. Run these commands from `server/`.

   ```sh
   CGO_ENABLED=1 go run -mod=readonly ./cmd/migrate up
   CGO_ENABLED=1 go run -mod=readonly ./cmd/migrate \
     -from "$cutover_dir/identity.json" import-postgres
   ```

4. Compare the counts reported by the importer to the source export. The importer checks the row counts and runs SQLite's foreign-key check before committing. Start Mobius and verify `/readyz`, then confirm `/admin/onboarding` is closed and sign in as an existing administrator. Keep `MOBIUS_SECRET_TOKEN` the same if pre-cutover access tokens should still work.
5. Keep the PostgreSQL backup until the deployment is verified. If the import fails, it rolls back and you can retry against the uninitialized target. If validation after startup fails, stop the SQLite-backed server before returning to the previous deployment. Reconcile any writes since the cutover before serving traffic from PostgreSQL again.

| PostgreSQL data | SQLite mapping |
| --- | --- |
| `instance_state` | Updates the singleton seeded by the baseline, including initialization status and timestamps |
| `users` | Preserves UUIDs as text, normalized email, credential hashes, role, and active and soft-delete state |
| `sessions` | Preserves sign-in session and user IDs, token-family IDs, refresh hashes, agent and nullable IP text, expiry, and revocation |
| `refresh_history` | Preserves every hash and its session ID |
| `timestamptz` in all tables | Converts to UTC text with six fractional digits, preserving the source instant and microsecond precision |

The backup and export contain password and refresh-token hashes. Store both as private data. The export is read into memory by the offline importer.

## Rotate the signing key

Stop the Mobius server. With the `sqlite3` CLI, open `db/mobius.db` under the instance data directory and revoke all active sign-in sessions.

```sql
UPDATE sessions
SET revoked_at = strftime('%Y-%m-%d %H:%M:%f', 'now') || '000'
WHERE revoked_at IS NULL;
```

Replace `MOBIUS_SECRET_TOKEN` and restart the server. All clients must sign in again.
