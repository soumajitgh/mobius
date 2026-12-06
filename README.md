# Mobius

Mobius is a Go and Expo foundation with a generic server connectivity demo. The Go server serves an embedded templ and HTMX dashboard, a versioned REST API, and a WebSocket system event stream. The existing Expo home screen reads status and reconnects to the stream.

Read the [Mobius introduction](https://soumajitgh.github.io/mobius/). To work on the documentation locally, run `make docs-setup` and `make docs`. Use `make docs-build` to check the static site before pushing.

## Quick start

Use Git, GNU Make, Bash, curl, Go 1.27.4, Node.js 24.15.0, and npm 11.12.1.

```sh
make setup
# Generate once and store the result in your ignored root .env.
openssl rand -base64 48
# Set MOBIUS_SECRET_TOKEN to that value and POSTGRES_PASSWORD to a separate random password.
make dev-compose
```

Open the [local admin dashboard](http://127.0.0.1:8080/admin/). Set `EXPO_PUBLIC_API_URL` in `mobile/.env` and run `make dev-mobile` in a second terminal. Run `make dev` to supervise Air and Expo together.

Run `make dev-compose` with Docker Compose to start the server, sandbox runner, and PostgreSQL with automatic rebuilds. The stack reads local settings from the root `.env`. [Compose development](infra/README.md)

The public connectivity demo exposes process status and events. Administrator pages require a current administrator session. Bind to a private LAN address or explicitly use `HOST=0.0.0.0` for device development on a trusted network. Keep it off the public internet. [Development and device networking](docs/development.md)

| Route | Purpose |
| --- | --- |
| `GET /`, `GET /admin` | Redirect to `/admin/` |
| `GET /admin/`, `GET /admin/partials/system-status` | Dashboard and HTMX refresh fragment |
| `GET or HEAD /admin/assets/{app.css,htmx.min.js}` | Embedded assets |
| `GET /healthz` | Legacy liveness check |
| `GET /readyz` | Readiness check |
| `GET /api/v1/system/status` | Process readiness, version and uptime |
| `GET /api/v1/system/events` | Cursor-based replay |
| `GET /api/v1/system/stream` | WebSocket upgrade and system event delivery |

Use `make help` for targets, `make check` for full verification, `make build-backend` for `server/bin/mobius`, and `make backend-image` for the local container build. The binary runs with its embedded assets and applies its embedded migrations to PostgreSQL before listening.

[Development](docs/development.md) · [Architecture](docs/architecture.md) · [REST contract](api/openapi.yaml) · [WebSocket protocol](docs/realtime.md)

## Instance administration

During initial setup, restrict access to the server until the first administrator is created. Open `/admin/onboarding`, enter your email and password, and confirm your password. The first account receives the admin role and the display name Administrator. Once setup completes, sign in at `/admin/signin`. API clients exchange credentials for an access token and an opaque refresh token at `/api/v1/auth/signin`. Serialize refresh requests per session and replace both tokens after each successful refresh. Reusing a previous refresh token revokes that session. The REST contract includes user management and pagination.

For host development, export the database settings in `server/.env.example` and the same signing secret before running `make dev-backend`. Store production secrets in a secret manager. Use standard padded base64 encoding of at least 32 cryptographically random bytes. To rotate the signing key, stop all Mobius processes, run `UPDATE sessions SET revoked_at = now() WHERE revoked_at IS NULL` in the instance database, replace the secret on every replica, and restart. All clients must sign in again.

Production requires HTTPS. Terminate TLS at a reverse proxy, restrict direct access to the listener, configure `MOBIUS_TRUSTED_PROXY` with the proxy's IP prefix, preserve Host, and overwrite X-Forwarded-Proto. HTTP is enabled only with `APP_ENV=development`. Rate limits use the direct peer address, so clients behind one proxy share a bucket.

Run `make test`, `make test-integration` (requires PostgreSQL server tools on PATH), and `make vuln` to verify identity changes.
