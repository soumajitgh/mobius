# Self-hosting

Mobius runs as one Go binary that serves the web dashboard and the API, stores state in SQLite and starts sandbox containers through the local Docker daemon. Project sandboxes need a native server with access to Docker and the host workspaces. [Storage, migrations and the sandbox image](../infra/README.md)

## Configure the server

Set `MOBIUS_SECRET_TOKEN` to the standard padded base64 encoding of at least 32 cryptographically random bytes, such as the output of `openssl rand -base64 48`. The server reads a `.env` file in its working directory, and in a checkout's root when it runs from `server/`. Exported environment variables take precedence. Keep the same token available when you restore a backup, because it encrypts provider credentials. [Rotate the signing key](../infra/README.md#rotate-the-signing-key)

Mobius keeps its database and credentials in `MOBIUS_DATA_DIR`. Choose an absolute path on local persistent storage that the server account can write to. The binary applies SQLite migrations before it starts listening.

## Serve over HTTPS

Production requires HTTPS. Terminate TLS at a reverse proxy, restrict direct access to the listener, configure `MOBIUS_TRUSTED_PROXY` with the proxy's IP prefix, preserve Host, and overwrite X-Forwarded-Proto. HTTP is enabled only with `APP_ENV=development`. Rate limits use the direct peer address, so clients behind one proxy share a bucket.

The public system endpoints expose process status and events. Bind to a private LAN address, or explicitly use `HOST=0.0.0.0` for device development on a trusted network. Keep a development server off the public internet.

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

Release builds stamp their version, such as `0.1.0+beta.1`, which `GET /api/v1/system/status` reports. Other builds report the module version Go records, or `dev`.

## Create the administrator

During initial setup, restrict access to the server until the first administrator is created. Open `/web/onboarding`, enter your name, email (used as your login ID), and password, and confirm your password. The first account receives the admin role and uses your name and email as the default Git commit author identity (configurable under Settings). Once setup completes, sign in at `/web/signin`. Administrator pages require a current administrator session.

API clients exchange credentials for an access token and an opaque refresh token at `/api/v1/auth/signin`. Serialize refresh requests per session and replace both tokens after each successful refresh. Reusing a previous refresh token revokes that session. [Authentication](https://soumajitgh.github.io/mobius/docs/api/authentication)
