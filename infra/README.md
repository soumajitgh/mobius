# Local PostgreSQL

Root `compose.yaml` owns the optional PostgreSQL 17.12 Alpine service for local development. The Go server's liveness endpoint runs independently.

- `make infra-up` starts PostgreSQL and waits for `pg_isready`.
- `make infra-ps` shows service status. `make infra-logs` follows database logs.
- `make infra-down` removes the service container and network while preserving the named `db_data` volume.

The database listens on host loopback. Set `POSTGRES_HOST_PORT` in root `.env` or the process environment if port 5432 is occupied. The template values are development-only. PostgreSQL initialization settings apply when the data volume is first initialized. Keep database data in the named volume across restarts.
