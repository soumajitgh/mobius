# Local Compose development

Set `MOBIUS_SERVER_SECRET_TOKEN` in the root `.env`, then run `make dev-compose`. Compose Watch rebuilds the Mobius API server and the sandbox runner when their inputs change. To run in the background, use `docker compose up -d --build`. The Compose image leaves out the web dashboard. Start it with `make dev-web` (or point `MOBIUS_WEB_API_BASE_URL` at the API server).

| Root `.env` setting | Purpose |
| --- | --- |
| `MOBIUS_SERVER_SECRET_TOKEN` | Standard padded base64 encoding of at least 32 random bytes |
| `MOBIUS_SERVER_PORT` | Host loopback port, default `8080` |
| `MOBIUS_SERVER_CORS_ORIGINS` | Optional comma-separated allowed browser origins for CORS and WebSockets |
| `MOBIUS_SERVER_LOG_LEVEL`, `MOBIUS_SERVER_EVENT_RETENTION` | Server logging and in-memory event retention |

## Sandbox runner

Compose waits for the runner image's health check, then Mobius calls `GET /health` over the internal sandbox network. The runner has no published host port. To probe a running Compose instance, run `docker compose exec runner /mobius-runner healthcheck`.

Run `make sandbox-base-pull` to fetch the published `mobius/base:v1`, or `make sandbox-base` to build it from the [base Dockerfile](../infra/docker/sandbox/Dockerfile). CI publishes the image. The image includes a pinned OpenCode build, the Codex ACP adapter pinned in [`infra/docker/sandbox/codex/package-lock.json`](../infra/docker/sandbox/codex/package-lock.json), and the Claude Code ACP adapter pinned in [`infra/docker/sandbox/claude/package-lock.json`](../infra/docker/sandbox/claude/package-lock.json). It also includes the Antigravity CLI, which has its own ACP server, pinned with a SHA-256 digest for each architecture in the Dockerfile. The CLI adds about 350 MB to the uncompressed image. A private Node runtime in `/opt/mobius/node` runs the Codex and Claude Code adapters and stays off `PATH`, so projects keep their own toolchains. The image also carries npm there, which installs newer adapters. Each session runs the harness the session chose, in the version described in [Harness versions](#harness-versions). Codex sessions run Codex in its full access mode, because Codex's own sandbox needs bubblewrap namespaces, which the container does not allow; the container is the isolation boundary. Claude Code sessions run in `bypassPermissions` mode for `auto` approval and `default` mode for `ask` approval. Antigravity sessions run in the `default` mode of the CLI, with `--dangerously-skip-permissions` for `auto` approval. The runner removes credentials and generated harness settings from the session's state directory before each harness starts and after it exits. The non-root Go runner starts `opencode acp` and completes the ACP handshake over stdin and stdout before serving health on port 8081. If OpenCode disconnects, the runner stops serving health and exits. Compose mounts `/tmp` as temporary storage for OpenCode's state. This runner is the Compose connectivity check. Project sandboxes use a native server and host workspaces.

The image also carries headless Chromium (Chrome for Testing) and Playwright MCP, pinned in [`infra/docker/sandbox/browser/package-lock.json`](../infra/docker/sandbox/browser/package-lock.json). The session host gives each harness the browser tools as an MCP server, `/mobius-runner browser-mcp`, and starts Chromium the first time a tool needs it. Chromium runs with `--no-sandbox`, because its own sandbox needs namespaces that the container does not allow; the container is the isolation boundary, as for Codex. Its profile, the tools' snapshots and the control socket live in a private `/tmp/mobius-browser` directory on the container's filesystem. The sandbox runs as the workspace owner, who may lack access to the image user's home. Keeping the socket outside bind mounts also lets it work on Docker Desktop. The browser starts afresh when the container is replaced. If setup fails, the runner logs the error and the session UID and GID, and the harness starts without browser tools. Chromium and its libraries add about 830 MB to the uncompressed image. Run `make test-browser` to test the browser under both the image user and a different workspace owner with the sandbox's restrictions.

The image also bundles a pinned OpenVSCode Server release in `/opt/mobius/openvscode-server` (kept off `PATH`) along with `/usr/local/bin/opencode`, `/usr/local/bin/codex`, `/usr/local/bin/claude`, and `/usr/local/bin/antigravity`. When a user opens a ready session's web editor from the dashboard, Mobius starts `/mobius-runner editor` on demand inside the sandbox container, binds OpenVSCode Server strictly to loopback with a per-launch connection token, injects the session's active LLM profile credentials, harness configurations, and Git auth into OpenVSCode Server's environment (so OpenCode, Codex, Claude Code, Antigravity, and Git work out of the box in integrated terminals with one-click terminal profiles), and tunnels HTTP and WebSocket traffic over `docker exec` via `yamux` without publishing host ports. Its user data, extensions, and ephemeral harness configs live in `/tmp/mobius-editor` on the container-local filesystem, and idle instances shut down automatically after 30 minutes without active connections.

The image also bundles a pinned [mise](https://mise.jdx.dev) (`/usr/local/bin/mise`, verified by SHA-256 at build time) for project toolchains. Each session container mounts its project's tool cache, `projects/<project ID>/tools` in `MOBIUS_SERVER_DATA_DIR`, at `/var/lib/mobius-tools`, and Mobius creates the cache when a container starts. The container sets `HOME` to the session's `/var/lib/mobius-session/home`, puts mise's shims before the image's own `PATH`, and points `MISE_DATA_DIR`, `MISE_CACHE_DIR`, `RUSTUP_HOME` and `CARGO_HOME` at the cache. When the repository root pins tools in a mise configuration file or `.tool-versions`, the session host runs `mise install` in `/workspace` at every session start, one session of a project at a time, before `.mobius/setup.sh`. Deleting a project keeps its cache; to free the space, stop the server and remove the `tools` directory. A container created with an older layout of mounts and environment (the `mobius.sandbox.layout` label) is replaced at its next start. [Install a project's toolchain](../apps/website/docs/guides/toolchain.md)

A project can run its sessions in its own image instead of the base image. Build each image `FROM mobius/base:v1` on the Docker host, since Mobius never pulls one, and offer it by name in `MOBIUS_SERVER_SANDBOX_IMAGES`, a JSON object such as `{"postgres":"mobius-postgres:1"}`. Names are 1 to 63 lowercase letters, digits, `.`, `_` or `-`, starting with a letter or digit; the server refuses to start with an invalid value. Mobius runs an image only when it carries the `mobius.sandbox.base` label that the base image sets, and refuses images that declare volumes. A rebuilt image, or another image chosen for the project, replaces each session's container at its next start. [Give a project its own sandbox image](../apps/website/docs/guides/sandbox-image.md)

## Harness versions

[`catalog.json`](../apps/server/internal/modules/harness/catalog.json) lists every harness: where its versions are published, the version the image bundles and the versions no server may install. The image's `mobius.sandbox.harnesses` label repeats the bundled versions, so that the server can read them from the image it has. A test fails when the catalogue, the label, the OpenCode base image, the Antigravity version in the Dockerfile and the npm manifests and lock files disagree.

A server installs newer versions itself, in `harnesses/<harness>/<version>` in `MOBIUS_SERVER_DATA_DIR`, and mounts that directory read-only at `/var/lib/mobius-harnesses` in every session container. A throwaway container of the base image, with no credentials, downloads each version. npm verifies packages against the registry's integrity hashes and runs no install scripts; an OpenCode or Antigravity archive must match the SHA-256 digest that GitHub publishes for it. The container then runs `/mobius-runner harness-check`, which starts the harness and opens a session without a prompt. The database keeps the current and the previous version, and the versions this server rejected. The `harnesses` directory can be left out of backups or deleted while the server is stopped: sessions then run the bundled versions, and the server installs newer ones again. [Update a harness](../apps/website/docs/guides/harness-versions.md)

Dependencies of an adapter that a server installs are resolved at install time, unlike the bundled ones, which the lock files pin. Automatic updates use only dependency versions that are at least a day old.

Run `make harness-catalog` to move the bundled versions to the newest stable ones. The **Update bundled harnesses** workflow runs it every Monday and opens a pull request, which needs `make test-sandbox` before you merge it. The workflow needs the repository setting that lets GitHub Actions create pull requests, or the GitHub App described in [Releasing](../docs/releasing.md). To keep every server off a broken version, add it to `blocked` in the catalogue. A server that already runs it switches back when it starts a release with that catalogue.

## Task scheduling

The native server checks the SQLite queue every two seconds. It starts at most one follow-up per fresh Monitoring sample and skips busy sessions. The mobile queue setting applies to the signed-in account. A lower setting limits new starts and leaves active turns alone.

Auto uses the smaller of the CPU and memory budgets, up to eight concurrent turns. It divides 80% of the Go CPU budget by the sandbox CPU limit and reserves the larger of 512 MiB or 15% of host RAM before dividing the remainder by the sandbox memory limit. These limits come from `MOBIUS_SERVER_SANDBOX_LIMITS`. An uncapped resource or a budget smaller than one sandbox limits dispatch to one task. Manual turns and session starts also count toward host capacity.

Dispatch waits at 80% CPU, one-minute load above the CPU budget, 95% disk usage, low free memory, Docker errors, or missing host readings or readings older than 25 seconds. The scheduler accounts for unused memory allowances of active sandboxes. On a single-slot host it can start with half the estimated memory allowance available. This is admission control. Keep sandbox limits enabled because usage can spike between samples.

## Database storage and migrations

Compose mounts the `mobius_data` volume at `/var/lib/mobius`. SQLite stores `db/mobius.db` and its write-ahead log sidecars there. `docker compose down` retains the volume. For a custom mount, choose an absolute `MOBIUS_SERVER_DATA_DIR` on local persistent storage that the server account can write to. The container runs as UID/GID `65532:65532`.

The same data directory holds `credentials/providers.json`. Mobius creates the encrypted file when an account first saves a provider connection. The file also holds LLM profiles that reference those connections. Keep the corresponding `MOBIUS_SERVER_SECRET_TOKEN` available when restoring the file from a backup.

`credentials/claude` holds the Claude Code sign-in of each Claude subscription connection, one directory per connection. The CLI writes these credentials unencrypted, so protect backups of the data directory. Mobius mounts a directory only into the sessions that use its connection.

`credentials/antigravity` holds the Google sign-in of each Antigravity subscription connection in the same way. The Antigravity CLI keeps its sign-in beside its conversations, so the runner links the mounted files into the session's `~/.gemini/antigravity-cli` when the harness starts and removes them when it exits. While the harness runs, the CLI can replace a link with a file that holds a refreshed token.

Mobius applies pending migrations before listening. To manage the schema explicitly, stop the server with `docker compose stop server`, then run `make migrate-status`, `make migrate-up`, or `make migrate-down`. For a native server, stop the process and run `CGO_ENABLED=1 go run -mod=readonly ./cmd/migrate status` from `apps/server/` with the same `MOBIUS_SERVER_DATA_DIR`. [Writing SQL migrations](../apps/server/migrations/README.md)

### Switching an existing installation

Stop the old server and its PostgreSQL service before starting the SQLite-backed stack. Mobius creates a fresh database. Complete onboarding again to create the first administrator.

## Connect a local ChatGPT account

Run the Mobius binary on the computer with your browser. Use the instance's `MOBIUS_SERVER_DATA_DIR` and `MOBIUS_SERVER_SECRET_TOKEN`. Get the Mobius account ID from the signed-in account's `GET /api/v1/auth/me` response and choose an ID for the ChatGPT connection.

```sh
mobius connect-chatgpt -owner MOBIUS_ACCOUNT_ID -id chatgpt-personal
```

Open the address printed by the command and consent to ChatGPT plan access. Use the same connection ID to reconnect the same ChatGPT account, or use a new ID to connect another account. Use `mobius signout-chatgpt -owner MOBIUS_ACCOUNT_ID -id chatgpt-personal` to end the session and keep its registration for reconnection.

## Rotate the signing key

Stop the Mobius server. Keep the old `MOBIUS_SERVER_SECRET_TOKEN` configured while re-encrypting provider credentials. If you have a provider credential file, supply the new token as a single line on standard input.

- For a native server, run `mobius rekey-agent-creds` with the instance's `MOBIUS_SERVER_DATA_DIR`.
- For Compose, run `docker compose run --rm -T --no-deps server rekey-agent-creds` with the old token still in the Compose environment.

Start the server with the new token only after the rekey command succeeds. Before starting it, use the `sqlite3` CLI to open `db/mobius.db` under the instance data directory and revoke all active sign-in sessions.

```sql
UPDATE sessions
SET revoked_at = strftime('%Y-%m-%d %H:%M:%f', 'now') || '000'
WHERE revoked_at IS NULL;
```

Replace `MOBIUS_SERVER_SECRET_TOKEN` and restart the server. All clients must sign in again.
