# Self-hosting

Mobius runs as a standalone Go API server (`apps/server`) that stores state in SQLite and starts sandbox containers through the local Docker daemon. The React web dashboard (`apps/web`) is built and hosted separately (for example behind the same reverse proxy or on its own origin with `MOBIUS_CORS_ORIGINS`). Project sandboxes need a native server with access to Docker and the host workspaces. [Storage, migrations and the sandbox image](../infra/README.md)

## Configure the server

Set `MOBIUS_SECRET_TOKEN` to the standard padded base64 encoding of at least 32 cryptographically random bytes, such as the output of `openssl rand -base64 48`. The server reads a `.env` file in its working directory, and in a checkout's root when it runs from `apps/server/`. Exported environment variables take precedence. Keep the same token available when you restore a backup, because it encrypts provider credentials. [Rotate the signing key](../infra/README.md#rotate-the-signing-key)

If the web dashboard runs on a different origin from the API server, set `MOBIUS_CORS_ORIGINS` to a comma-separated list of allowed browser origins (for example `https://app.example.com`). This controls both HTTP CORS headers and WebSocket origin checks. In `APP_ENV=development`, loopback origins (`localhost`, `127.0.0.1`, `[::1]`) are allowed automatically.

Mobius keeps its database and credentials in `MOBIUS_DATA_DIR`. Choose an absolute path on local persistent storage that the server account can write to. The binary applies SQLite migrations before it starts listening.

## Serve over HTTPS

Production requires HTTPS. Terminate TLS at a reverse proxy, restrict direct access to the listener, configure `MOBIUS_TRUSTED_PROXY` with the proxy's IP prefix, preserve Host, and overwrite X-Forwarded-Proto. HTTP is enabled only with `APP_ENV=development`. Rate limits use the direct peer address, so clients behind one proxy share a bucket.

The public system endpoints expose process status and events. Bind to a private LAN address, or explicitly use `HOST=0.0.0.0` for device development on a trusted network. Keep a development server off the public internet.

| Route | Purpose |
| --- | --- |
| `GET /healthz` | Liveness check |
| `GET /readyz` | Readiness check |
| `GET /api/v1/system/status` | Process readiness, version and uptime |
| `GET /api/v1/system/events` | Cursor-based replay |
| `GET /api/v1/system/stream` | WebSocket upgrade and system event delivery |
| `/editor/{session}/*` | Authenticated OpenVSCode Server tunnel proxy |

Release builds stamp their version, such as `0.1.0+beta.1`, which `GET /api/v1/system/status` reports. Other builds report the module version Go records, or `dev`.

## Create the administrator

During initial setup, restrict access to the server until the first administrator is created. Open the web dashboard (which redirects to `/onboarding`), enter your name, email (used as your login ID), and password, and confirm your password. The first account receives the admin role and uses your name and email as the default Git commit author identity (configurable under Settings). Mobius then signs you in and opens the Git step.

On **Set up a Git connection**, select a provider, paste its access token and select **Verify and connect**. Connect as many providers as you need, then select **Continue**.

On **Set up an LLM connection**, connect an API key or, on a native server on the same computer, a ChatGPT account. Then select **Finish setup**.

Select **Skip for now** on either step to connect providers later under Settings. The dashboard opens after you finish or skip the last step, and later sign-ins at `/login` go straight to it. If you create the account through the API, these steps appear the first time you sign in to the dashboard. Development root accounts and installations that already had an account skip them.

Administrator pages require a current administrator session.

API clients exchange credentials for an access token and an opaque refresh token at `/api/v1/auth/signin`. Serialize refresh requests per session and replace both tokens after each successful refresh. Reusing a previous refresh token revokes that session. [Authentication](https://mobius.soumajit.dev/docs/api/authentication)

## Reset the admin password

1. Open your Mobius server over HTTPS and select **Forgot password?** on the sign-in page. For local development, you can also use HTTP on localhost.
2. Check the server address. Paste the value of `MOBIUS_SECRET_TOKEN` from the server environment or `.env` file into the masked field and select **Verify token**. Keep this secret private. Anyone with it can reset the admin password.
3. Enter and confirm a new password of 8 to 128 characters. Select **Reset password**, then sign in again. This signs out all devices and clears pending pairing codes.

Verification lasts five minutes and works once in the same browser. Verifying again replaces the previous reset request. Restarting Mobius clears pending requests. The server token itself stays the same.

In development, if you configured `MOBIUS_DEV_ROOT_EMAIL` and `MOBIUS_DEV_ROOT_PASSWORD`, update the configured password too. Mobius syncs it at startup.
