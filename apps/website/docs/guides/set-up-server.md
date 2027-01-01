---
title: Set up a Mobius server
description: Run a Mobius API server and web dashboard, create your administrator account and pair the Mobius mobile app.
# The mobile app links to /docs/setup. Keep this slug when the page moves.
slug: /setup
---

# Set up a Mobius server

Start the Go API server and React web dashboard on a host with Docker, complete onboarding and pair your phone with the Mobius mobile app.

## Before you begin

- Docker Engine running on the server host. Every session runs in its own Docker sandbox container.
- Git, GNU Make, Bash, curl, Go 1.27.4, a C compiler, Node.js 24.15.0 and pnpm 11.27.1 when running from source.
- A phone on the same trusted local network (for local development), or an HTTPS reverse proxy in front of the server for production.

## Steps

1. Clone the repository and install dependencies:

   ```bash
   git clone https://github.com/soumajitgh/mobius.git
   cd mobius
   make setup
   ```

2. Pull the official Mobius sandbox base image (or build it locally with `make sandbox-base`):

   ```bash
   make sandbox-base-pull
   ```

3. Generate a signing key of at least 32 random bytes and save it as `MOBIUS_SERVER_SECRET_TOKEN` in `.env`:

   ```bash
   openssl rand -base64 48
   ```

   Keep this secret safe and back it up with your data directory: Mobius uses it to sign tokens and encrypt stored provider credentials.

4. Start the Go API server in development mode. To allow a phone on your local network to reach it, bind to `0.0.0.0`:

   ```bash
   MOBIUS_SERVER_HOST=0.0.0.0 make dev-server
   ```

   The API server listens on port `8080` and stores SQLite, credentials and project workspaces in `.mobius/` unless `MOBIUS_SERVER_DATA_DIR` is set to another absolute path.

   In production, run the compiled binary or container behind an HTTPS reverse proxy, and set `MOBIUS_SERVER_TRUSTED_PROXY` to the proxy CIDR. Release images and binaries serve the web dashboard at `/web`, so you can skip the next step. Set `MOBIUS_SERVER_CORS_ORIGINS` only if you host the dashboard on a separate origin.

5. In a second terminal, start the React web dashboard:

   ```bash
   make dev-web
   ```

   Open `http://localhost:5173/web/` in your browser. Vite proxies `/api` and `/editor` to `http://localhost:8080` by default.

6. Complete onboarding in the dashboard:

   1. Create your administrator account with your name, email and password (8 to 128 characters).
   2. Connect GitHub, GitLab or Gitea on the Git step, or select **Skip for now**. See [Connect a Git provider](./connect-git-provider.md).
   3. Connect an LLM API key or subscription on the LLM step, or select **Skip for now**. See [Connect an LLM provider](./connect-llm-provider.md).

7. Pair the mobile app. Open **Dashboard** or **Connections** in the web dashboard, open the Mobius app on your phone and scan the QR code. To type the details instead, select **Connect manually** on both screens.

## Check the result

Verify that the API server reports ready from your host or phone network:

```bash
curl http://127.0.0.1:8080/api/v1/system/status
```

```json
{
  "data": {
    "status": "ok",
    "ready": true,
    "version": "dev",
    "started_at": "2026-12-30T10:00:00Z",
    "uptime_seconds": 12
  }
}
```

In the web dashboard, your phone appears under **Connections** after pairing.

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| The server exits with `session sandboxes require Docker Engine on this host`. | The Docker daemon is stopped or unreachable by the current user. | Start Docker Engine and confirm `docker info` succeeds. |
| The server exits naming `MOBIUS_SERVER_SECRET_TOKEN`. | `MOBIUS_SERVER_SECRET_TOKEN` is missing or shorter than 32 base64-decoded bytes. | Generate a key with `openssl rand -base64 48` and set it in `.env`. |
| The phone cannot reach the server after scanning the QR code. | The API server is bound to `127.0.0.1` or blocked by a host firewall. | Start the server with `MOBIUS_SERVER_HOST=0.0.0.0` on a trusted LAN and allow inbound TCP port `8080`. |
| The API answers `403 https_required`. | `MOBIUS_SERVER_APP_ENV` is not `development` and the request did not arrive over HTTPS or through `MOBIUS_SERVER_TRUSTED_PROXY`. | Terminate TLS at a reverse proxy with `MOBIUS_SERVER_TRUSTED_PROXY` set, or use `MOBIUS_SERVER_APP_ENV=development` for local development. |
| Browser requests from a separate dashboard domain answer `403 origin_forbidden`. | The dashboard origin is not listed in `MOBIUS_SERVER_CORS_ORIGINS`. | Add the dashboard origin (for example `https://app.example.com`) to `MOBIUS_SERVER_CORS_ORIGINS` and restart the server. |
