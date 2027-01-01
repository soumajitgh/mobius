<div align="center">
  <img src="apps/website/static/img/logo.svg" alt="Mobius" width="220">

  <p><strong>Run AI coding agents on your own machines, and follow them from the web or your phone.</strong></p>

  <p>
    <a href="https://github.com/soumajitgh/mobius/actions/workflows/ci.yml"><img src="https://github.com/soumajitgh/mobius/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
    <a href="https://mobius.soumajit.dev/docs"><img src="https://img.shields.io/badge/docs-online-blue" alt="Documentation"></a>
  </p>

  <p>
    <a href="https://mobius.soumajit.dev/docs">Documentation</a> ·
    <a href="https://mobius.soumajit.dev/docs/reference/mobius-api">API reference</a> ·
    <a href="docs/self-hosting.md">Self-hosting</a> ·
    <a href="docs/development.md">Contributing</a>
  </p>
</div>

Mobius is a self-hosted control plane for AI coding agents. Start a session from your phone or browse and manage sessions from the React web dashboard while an agent works on your repository inside an isolated Docker sandbox on your own hardware. Follow transcripts live, queue follow-up tasks, watch the agent's headless browser, and open VS Code in your browser.

> [!NOTE]
> Mobius is in pre-release. The first beta of the server and the Android app is on its way. Until then, run it from source.

## Features

- **Your hardware, your keys.** Each project gets a persistent workspace and a Docker sandbox container on your server. Provider credentials stay encrypted on your host.
- **Pick your agent.** Each session runs OpenCode, Codex, Claude Code or Antigravity, with automatic or manual harness version management.
- **Work from anywhere.** Pair the Expo mobile app with a QR code, or open the React web dashboard that your server hosts.
- **Queue work.** The task board dispatches follow-up prompts automatically based on host CPU and memory budgets.
- **Agents can browse.** Sessions get headless Chromium tools via Playwright MCP, with a live view-only stream to your phone.
- **Open an editor.** Launch OpenVSCode Server in your browser for any running session over an authenticated sandbox tunnel.
- **Bring your toolchain.** Mobius installs toolchains pinned in `mise.toml` or `.tool-versions`, or runs custom Docker images built `FROM mobius/base:v1`.

## Repository layout

Mobius is a pnpm + Turborepo monorepo:

| Path | Description |
| --- | --- |
| `apps/server` | Go API server (release builds include the web dashboard), sandbox runner, and SQLite migration CLI |
| `apps/web` | React + Vite + TanStack Router/Query web dashboard (`@mobius/web`) |
| `apps/mobile` | Expo / React Native mobile app (`@mobius/mobile`) |
| `apps/website` | Docusaurus website and API reference (`@mobius/website`) |
| `packages/api` | OpenAPI contract (`openapi.yaml`), typed REST client, and WebSocket streams (`@mobius/api`) |
| `packages/*-config` | Shared TypeScript, ESLint, and Prettier workspace configs |
| `infra` | Server and sandbox Dockerfiles and operational guides |
| `docs` | Architecture, development, self-hosting, and release guides |

## Quick start

You need Docker, Git, GNU Make, Bash, curl, Go 1.27.4, a C compiler, Node.js 24.15.0, and pnpm 11.27.1.

```sh
git clone https://github.com/soumajitgh/mobius.git
cd mobius
make setup              # install dependencies, git hooks, and .env
make sandbox-base-pull  # download the sandbox base image
openssl rand -base64 48 # copy the output into .env as MOBIUS_SERVER_SECRET_TOKEN
make dev-server         # start the Go API server on http://127.0.0.1:8080
make dev-web            # start the React web dashboard on http://localhost:5173/web/
```

Open [http://localhost:5173/web/](http://localhost:5173/web/), create your administrator account, and connect Git and LLM providers during onboarding or under **Settings**. To use the mobile app on a trusted LAN, start the API server with `MOBIUS_SERVER_HOST=0.0.0.0 make dev-server`, then scan the pairing QR code on **Dashboard** or **Connections**.

This runs Mobius in development mode on your computer. To run it in production behind HTTPS, read [Self-hosting](docs/self-hosting.md).

## Mobile app

Set `MOBIUS_MOBILE_API_URL` in `.env` and run `make dev-mobile` (or `pnpm --filter @mobius/mobile dev`) to open the app in Expo on Android or iOS.

## Documentation

- [Introduction](https://mobius.soumajit.dev/docs): projects, sessions, and the dashboard
- [Set up a server](https://mobius.soumajit.dev/docs/setup): run the server and pair a phone
- [Install a project's toolchain](https://mobius.soumajit.dev/docs/guides/toolchain) and [use a project sandbox image](https://mobius.soumajit.dev/docs/guides/sandbox-image)
- [API overview](https://mobius.soumajit.dev/docs/api) and [API reference](https://mobius.soumajit.dev/docs/reference/mobius-api): build on the same OpenAPI contract the apps use
- [Self-hosting](docs/self-hosting.md): HTTPS, CORS, administration, storage, and backups

## Contributing

Read [Development](docs/development.md) to set up your environment, [Architecture](docs/architecture.md) for package boundaries, and [Releasing](docs/releasing.md) for how versions ship. Commit subjects follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/).

## License

Mobius is licensed under the [Apache License 2.0](LICENSE).
