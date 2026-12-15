# Mobius

Mobius is a Go and Expo foundation with a generic server connectivity demo. The Go server serves an embedded templ and HTMX dashboard, a versioned REST API, and a WebSocket system event stream. The existing Expo home screen reads status and reconnects to the stream.

Read the [Mobius documentation](https://soumajitgh.github.io/mobius/docs) and the [API reference](https://soumajitgh.github.io/mobius/docs/reference/mobius-api). The Docusaurus website lives in `website/`; it generates the API reference from `api/openapi.yaml` on every build. To work on it locally, run `make docs-setup` and `make docs`. Use `make docs-build` to check the static site before pushing.

## Quick start

Use Git, GNU Make, Bash, curl, Go 1.27.4, a C compiler, Node.js 24.15.0, and npm 11.12.1.

```sh
make setup
# Generate once and store the result in your ignored root .env.
openssl rand -base64 48
# Set MOBIUS_SECRET_TOKEN to that value.
make dev-compose
```

Open the [local admin dashboard](http://127.0.0.1:8080/web/). Set `EXPO_PUBLIC_API_URL` in `mobile/.env` and run `make dev-mobile` in a second terminal.

Run `make dev-compose` to start the server and sandbox runner with automatic rebuilds. Compose reads the root `.env` and keeps the SQLite database in a named volume. [Compose development and storage](infra/README.md)

The public connectivity demo exposes process status and events. Administrator pages require a current administrator session. Bind to a private LAN address or explicitly use `HOST=0.0.0.0` for device development on a trusted network. Keep it off the public internet.

| Route | Purpose |
| --- | --- |
| `GET /`, `GET /web` | Redirect to `/web/` |
| `GET /web/`, `GET /web/partials/system-status` | Dashboard and HTMX refresh fragment |
| `GET or HEAD /web/assets/{app.css,htmx.min.js}` | Embedded assets |
| `GET /healthz` | Legacy liveness check |
| `GET /readyz` | Readiness check |
| `GET /api/v1/system/status` | Process readiness, version and uptime |
| `GET /api/v1/system/events` | Cursor-based replay |
| `GET /api/v1/system/stream` | WebSocket upgrade and system event delivery |

Use `make help` for targets, `make check` for full verification, `make build-backend` for `server/bin/mobius`, and `make backend-image` for the local container build. The binary serves its embedded assets and applies SQLite migrations before listening.

[REST contract](api/openapi.yaml) · [Event schema](api/events/event.schema.json) · [API reference](https://soumajitgh.github.io/mobius/docs/reference/mobius-api)

### Parallel worktrees

Run `make setup` in the primary checkout first. A new Git worktree lacks the ignored environment files and `node_modules`, so the repository copies them from the primary checkout whenever you create one. `.worktreeinclude` lists what to copy, and both entry points run `wt step copy-ignored` from [Worktrunk](https://worktrunk.dev):

- Worktrunk: install it (`brew install worktrunk && wt config shell install`) and create worktrees with `wt switch -c <branch>`. `.config/wt.toml` runs the copy before the worktree opens. Approve the command on first use.
- Zed: worktrees created from the worktree picker run the `create_worktree` task in `.zed/tasks.json`, which needs `wt` on your `PATH`.

Copies use copy-on-write where the file system supports it, such as APFS. After a branch changes a `package-lock.json`, run `make setup` in that worktree. Each worktree keeps its own `.mobius/` data directory, and only one can listen on the default port 8080 at a time.

## Instance administration

During initial setup, restrict access to the server until the first administrator is created. Open `/web/onboarding`, enter your name, email (used as your login ID), and password, and confirm your password. The first account receives the admin role and uses your name and email as the default Git commit author identity (configurable under Settings). Once setup completes, sign in at `/web/signin`. API clients exchange credentials for an access token and an opaque refresh token at `/api/v1/auth/signin`. Serialize refresh requests per session and replace both tokens after each successful refresh. Reusing a previous refresh token revokes that session. The REST contract includes user management and pagination.

For host development, set `MOBIUS_SECRET_TOKEN` in `server/.env` or the root `.env` and run `make dev-backend` (or run the Go server directly from `server/`). Exported shell settings take precedence. Optionally set `MOBIUS_DEV_ROOT_EMAIL` and `MOBIUS_DEV_ROOT_PASSWORD` when `APP_ENV=development` to sync the root administrator into the database on startup. The Make target stores SQLite under `.mobius/` in the checkout unless you set `MOBIUS_DATA_DIR` to another absolute path. Use standard padded base64 encoding of at least 32 cryptographically random bytes for the signing secret. [Rotate the signing key](infra/README.md#rotate-the-signing-key)

Production requires HTTPS. Terminate TLS at a reverse proxy, restrict direct access to the listener, configure `MOBIUS_TRUSTED_PROXY` with the proxy's IP prefix, preserve Host, and overwrite X-Forwarded-Proto. HTTP is enabled only with `APP_ENV=development`. Rate limits use the direct peer address, so clients behind one proxy share a bucket.

Run `make test`, `make test-integration`, and `make vuln` to verify identity changes.
