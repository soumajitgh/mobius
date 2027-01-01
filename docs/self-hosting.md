# Self-hosting

Mobius consists of a Go server (`apps/server`) and a React web dashboard (`apps/web`), which release images and binaries include and serve at `/web`. The server stores state in SQLite, manages Docker sandbox containers on its host, and exposes a REST API, WebSocket streams, and the OpenVSCode editor tunnel. Project sandboxes require a native server with access to the local Docker daemon and host workspaces. See [infra/README.md](../infra/README.md) for Compose, storage, migrations, and sandbox images.

## Configure the API server

Set `MOBIUS_SERVER_SECRET_TOKEN` to the standard padded base64 encoding of at least 32 cryptographically random bytes (for example `openssl rand -base64 48`). The server reads `.env` from its working directory, or the repository root `.env` when run from `apps/server/`. Process environment variables always take precedence. Keep the same token when restoring a backup because it encrypts stored Git and LLM credentials. [Rotate the signing key](../infra/README.md#rotate-the-signing-key)

Store SQLite, workspaces, and credentials in `MOBIUS_SERVER_DATA_DIR` using an absolute path on local persistent storage writable by the server user. The server applies pending SQLite migrations automatically before listening.

## Serve over HTTPS

Production requires HTTPS. Terminate TLS at a reverse proxy, restrict direct access to the Go listener, set `MOBIUS_SERVER_TRUSTED_PROXY` to the proxy's IP CIDR prefix, preserve `Host`, and overwrite `X-Forwarded-Proto` and `X-Forwarded-For`. Plain HTTP is allowed only when `MOBIUS_SERVER_APP_ENV=development`.

Forward every path to the server, then open the web dashboard at `/web`. The server redirects `/` there. To build a server that includes the dashboard from source, run `make build-release` or `make backend-image`. `make build-backend` leaves it out, and such a server answers `404` at `/web`.

To host the dashboard on its own origin instead, serve `apps/web/dist` (produced by `make build-web`) under `/web/` of that origin (for example `https://app.example.com/web/`), with `index.html` as the fallback for paths that match no file. Build it with `MOBIUS_WEB_API_BASE_URL=https://api.example.com`, and set `MOBIUS_SERVER_CORS_ORIGINS=https://app.example.com` on the API server. `MOBIUS_SERVER_CORS_ORIGINS` accepts a comma-separated list of `http(s)` origins (no paths or wildcards) and governs both HTTP CORS headers and WebSocket origin checks.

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
| `/web/*` | Web dashboard, in release builds |

Release builds stamp their version (such as `0.1.0+beta.1`), reported by `GET /api/v1/system/status`. Local builds report the Go module version or `dev`.

## Create the administrator account

Restrict access to the server until the installation account is created. Open the web dashboard (uninitialized servers redirect to `/web/onboarding`), enter your name, email, and password, and confirm your password. The first account becomes the sole administrator and sets the default Git commit author identity (configurable later under **Settings**).

The dashboard then walks through optional setup steps:

1. **Set up a Git connection (`/web/onboarding/git`):** choose GitHub, GitLab, or Gitea, paste an access token, and select **Verify and connect**.
2. **Set up an LLM connection (`/web/onboarding/llm`):** connect an API key or subscription provider, then select **Finish setup**.

Select **Skip for now** on either step to configure providers later under **Settings**. Later visits sign in at `/web/signin` using Bearer JWTs (the web client sends `X-Client-Platform: web` so browser sessions appear as web devices in **Connections**). Development root accounts (`MOBIUS_SERVER_DEV_ROOT_EMAIL` / `MOBIUS_SERVER_DEV_ROOT_PASSWORD`) skip interactive onboarding.

API clients exchange credentials at `POST /api/v1/auth/login` for an access token and rotating refresh token. Serialize refresh calls per session and store both returned tokens; reusing a rotated refresh token revokes the session. [Authentication](https://mobius.soumajit.dev/docs/api/authentication)

## Manage Git accounts

Before upgrading an existing installation, [back up the Git connections](../apps/server/migrations/README.md#upgrade-git-connections). The [Providers API](../apps/website/docs/api/providers.md) accepts several Git accounts per provider.

Each of `MOBIUS_SERVER_GITHUB_TOKEN`, `MOBIUS_SERVER_GITLAB_TOKEN` and `MOBIUS_SERVER_GITEA_TOKEN` manages one connection. Use a distinct account from any personal connection on the same provider and host. A duplicate account or a change to the managed account's identity or host can prevent startup. Restore the previous environment settings to recover. To rotate a token, use a token for the same account and restart.

Removing an environment token and restarting disables its connection while any projects or sessions reference it. Restore the token to resume those sessions. Changing a project's selection only affects new sessions.

## Reset the admin password

1. Open the web dashboard over HTTPS (or localhost in development) and select **Forgot password?** on `/web/signin` (opening `/web/forgot-password`).
2. Paste the server's `MOBIUS_SERVER_SECRET_TOKEN` and select **Verify token**. Keep this secret private; anyone holding it can reset the password.
3. Enter and confirm a new password (8 to 128 characters) and select **Reset password**. This revokes all active sessions and clears pending pairing codes.

Recovery tickets expire after five minutes, work once, and are cleared if the server restarts. `MOBIUS_SERVER_SECRET_TOKEN` itself does not change. In development, if `MOBIUS_SERVER_DEV_ROOT_EMAIL` and `MOBIUS_SERVER_DEV_ROOT_PASSWORD` are set, update the configured password as well so startup sync does not overwrite it.
