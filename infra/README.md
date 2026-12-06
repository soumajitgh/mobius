# Local Compose development

Set `MOBIUS_SECRET_TOKEN` in the root `.env` as described in the README, then run `make dev-compose` to build and start Mobius, the sandbox runner, and PostgreSQL 17. Open the [admin dashboard](http://127.0.0.1:8080/admin/) after startup. `make dev-compose` waits for PostgreSQL to accept connections. Mobius applies pending migrations before opening the HTTP listener. Compose Watch rebuilds the server and runner when their build inputs change. For a detached run, use `make infra-up` followed by `docker compose up -d --build`.

The root `.env` supplies Compose settings. Copy `.env.example` to `.env` to override the defaults.

| Settings | Purpose |
| --- | --- |
| `SERVER_HOST_PORT` | Published server port, default `8080` |
| `POSTGRES_HOST_PORT` | Published PostgreSQL port, default `5432` |
| `POSTGRES_DB`, `POSTGRES_USER`, `POSTGRES_PASSWORD` | Credentials and database name used by both services |
| `LOG_LEVEL`, `EVENT_RETENTION` | Server logging and event retention |

Both ports bind to host loopback. The server connects to `db:5432` through the Compose network, so changing the published PostgreSQL port only affects host clients. PostgreSQL initialization settings apply when the data volume is first initialized.

- `make infra-up` starts PostgreSQL alone and waits for `pg_isready`.
- `docker compose ps` shows service status. Run `docker compose logs -f db` or `docker compose logs -f server` to follow logs.
- `docker compose down` removes the Compose containers and network while preserving the named `db_data` volume.

## Sandbox runner

Compose waits for the runner image's health check, then Mobius calls `GET /health` over the internal sandbox network. The runner has no published host port. To probe a running Compose instance, run `docker compose exec runner /mobius-runner healthcheck`.

Run `make runner-image` to build `mobius-runner:local` from the [runner Dockerfile](../server/internal/runner/Dockerfile). The image includes a pinned OpenCode build. The non-root Go runner starts `opencode acp` and completes the ACP handshake over stdin and stdout before serving health on port 8081. If OpenCode disconnects, the runner stops serving health and exits. Compose mounts `/tmp` as temporary storage for OpenCode's state.

## Database

Run `make migrate-status`, `make migrate-up` or `make migrate-down` to manage the Compose database schema explicitly. [Writing SQL migrations](../server/migrations/README.md)

To use PostgreSQL with the host's Air workflow, run `make infra-up`, export `MOBIUS_SECRET_TOKEN`, then set the server's database environment using the same credentials and published port. This example uses the defaults.

```sh
DB_HOST=127.0.0.1 DB_PORT=5432 DB_NAME=mobius DB_USER=mobius \
  DB_PASSWORD="$POSTGRES_PASSWORD" DB_SSLMODE=disable make dev-backend
```

For migrations against a host database, run `go run -mod=readonly ./cmd/migrate status` from `server/` with the same database environment.
