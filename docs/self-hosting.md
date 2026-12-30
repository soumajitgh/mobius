# Self-hosting

Mobius consists of a standalone Go API server (`apps/server`) and a separately hosted React web dashboard (`apps/web`). The API server stores state in SQLite, manages Docker sandbox containers on its host, and exposes a REST API, WebSocket streams, and the OpenVSCode editor tunnel. Project sandboxes require a native server with access to the local Docker daemon and host workspaces. See [infra/README.md](../infra/README.md) for Compose, storage, migrations, and sandbox images.

## Configure the API server

Set `MOBIUS_SECRET_TOKEN` to the standard padded base64 encoding of at least 32 cryptographically random bytes (for example `openssl rand -base64 48`). The server reads `.env` from its working directory, falling back to the repository root `.env` when run from `apps/server/`. Process environment variables always take precedence. Keep the same token when restoring a backup because it encrypts stored Git and LLM credentials. [Rotate the signing key](../infra/README.md#rotate-the-signing-key)

Store SQLite, workspaces, and credentials in `MOBIUS_DATA_DIR` using an absolute path on local persistent storage writable by the server user. The server applies pending SQLite migrations automatically before listening.

## Serve over HTTPS and host the web dashboard

Production requires HTTPS. Terminate TLS at a reverse proxy, restrict direct access to the Go listener, set `MOBIUS_TRUSTED_PROXY` to the proxy's IP CIDR prefix, preserve `Host`, and overwrite `X-Forwarded-Proto` and `X-Forwarded-For`. Plain HTTP is allowed only when `APP_ENV=development`.

Host the built React web dashboard (`apps/web/dist`, produced by `make build-web`) in one of two ways:

1. **Same origin (simplest):** serve `apps/web/dist` as static files with SPA fallback (`index.html`) from your reverse proxy, and forward `/api/`, `/editor/`, `/healthz`, and `/readyz` to the Go API server. Leave `VITE_API_BASE_URL` empty at build time.
2. **Separate origins:** host `apps/web/dist` on its own origin (for example `https://app.example.com`) built with `VITE_API_BASE_URL=https://api.example.com`, and set `MOBIUS_CORS_ORIGINS=https://app.example.com` on the API server. `MOBIUS_CORS_ORIGINS` accepts a comma-separated list of `http(s)` origins (no paths or wildcards) and governs both HTTP CORS headers and WebSocket origin checks.

The public system endpoints expose process readiness, version, and uptime. Bind to a loopback or private LAN address unless you intentionally expose your proxy over HTTPS. Keep development servers off the public internet.

| Route | Purpose |
| --- | --- |
| `GET /healthz` | Liveness probe |
| `GET /readyz` | Readiness probe |
| `GET /api/v1/system/status` | Process readiness, version, and uptime |
| `GET /api/v1/system/events` | Cursor-based system event replay |
| `GET /api/v1/system/stream` | WebSocket stream for live system events |
| `/api/v1/*` | Versioned REST and WebSocket API |
| `/editor/{session}/*` | Authenticated OpenVSCode Server tunnel proxy |

Release builds stamp their version (such as `0.1.0+beta.1`), reported by `GET /api/v1/system/status`. Local builds report the Go module version or `dev`.

## Create the administrator account

Restrict access to the server until the installation account is created. Open the web dashboard (uninitialized servers redirect to `/onboarding`), enter your name, email, and password, and confirm your password. The first account becomes the sole administrator and sets the default Git commit author identity (configurable later under **Settings**).

The dashboard then walks through optional setup steps:

1. **Set up a Git connection (`/onboarding/git`):** choose GitHub, GitLab, or Gitea, paste an access token, and select **Verify and connect**.
2. **Set up an LLM connection (`/onboarding/llm`):** connect an API key or subscription provider, then select **Finish setup**.

Select **Skip for now** on either step to configure providers later under **Settings**. Later visits sign in at `/signin` using Bearer JWTs (the web client sends `X-Client-Platform: web` so browser sessions appear as web devices in **Connections**). Development root accounts (`MOBIUS_DEV_ROOT_EMAIL` / `MOBIUS_DEV_ROOT_PASSWORD`) skip interactive onboarding.

API clients exchange credentials at `POST /api/v1/auth/signin` for an access token and rotating refresh token. Serialize refresh calls per session and store both returned tokens; reusing a rotated refresh token revokes the session. [Authentication](https://mobius.soumajit.dev/docs/api/authentication)

## Reset the admin password

1. Open the web dashboard over HTTPS (or localhost in development) and select **Forgot password?** on `/signin` (opening `/forgot-password`).
2. Paste the server's `MOBIUS_SECRET_TOKEN` and select **Verify token**. Keep this secret private; anyone holding it can reset the password.
3. Enter and confirm a new password (8 to 128 characters) and select **Reset password**. This revokes all active sessions and clears pending pairing codes.

Recovery tickets expire after five minutes, work once, and are cleared if the server restarts. `MOBIUS_SECRET_TOKEN` itself does not change. In development, if `MOBIUS_DEV_ROOT_EMAIL` and `MOBIUS_DEV_ROOT_PASSWORD` are set, update the configured password as well so startup sync does not overwrite it.
