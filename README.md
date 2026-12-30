<div align="center">
  <img src="apps/docs/static/img/logo.svg" alt="Mobius" width="220">

  <p><strong>Run AI coding agents on your own machines, and follow them from your phone.</strong></p>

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

Mobius is a self-hosted home for coding agents. Start a session from your phone or the web dashboard, and an agent works on your repository in a Docker sandbox on your own hardware. Follow the conversation as it happens, queue follow-up work, and review the changes before you keep them.

> [!NOTE]
> Mobius is in pre-release. The first beta of the server and the Android app is on its way. Until then, run it from source.

## Features

- **Your hardware, your keys.** Each project gets a persistent workspace and a sandbox container on your server. Provider credentials are stored encrypted on that server.
- **Pick your agent.** Each session runs OpenCode, Codex, Claude Code or Antigravity.
- **Work from anywhere.** The mobile app pairs with your server by scanning a QR code, and the React web dashboard connects directly to the API.
- **Queue work.** The task board starts follow-ups when the host has capacity.
- **Agents can browse.** Sessions get headless Chromium tools for testing web apps.
- **Open an editor.** Open a running session in VS Code in your browser, powered by OpenVSCode Server.
- **Bring your toolchain.** Mobius installs the tools your repository pins with mise, or runs your own sandbox image.

## Quick start

You need Docker, Git, GNU Make, Bash, curl, Go 1.27.4, a C compiler, Node.js 24.15.0 and pnpm 11.27.1.

```sh
git clone https://github.com/soumajitgh/mobius.git
cd mobius
make setup              # install dependencies and create .env files
make sandbox-base-pull  # download the sandbox image
openssl rand -base64 48 # copy the output into .env as MOBIUS_SECRET_TOKEN
make dev-backend        # start the API server
make dev-web            # start the web dashboard in a second terminal
```

Open [http://localhost:5173/](http://localhost:5173/), create your account, and connect an LLM provider under **Settings → LLM**. To use the mobile app, start the API server with `HOST=0.0.0.0 make dev-backend` on a trusted network so your phone can reach it, then scan the pairing QR code under **Settings → Devices**.

This runs Mobius in development mode on your computer. To run it for real on a server, behind HTTPS, read [Self-hosting](docs/self-hosting.md).

## Mobile app

The Android app will be available as a beta on Google Play. Until then, set `EXPO_PUBLIC_API_URL` in `apps/mobile/.env` and run `make dev-mobile` to open it in Expo. The app is built with Expo, so it also runs on iOS.

## Documentation

- [Introduction](https://mobius.soumajit.dev/docs): projects, sessions and the dashboard
- [Install a project's toolchain](https://mobius.soumajit.dev/docs/guides/toolchain) and [use a project sandbox image](https://mobius.soumajit.dev/docs/guides/sandbox-image)
- [API overview](https://mobius.soumajit.dev/docs/api) and [API reference](https://mobius.soumajit.dev/docs/reference/mobius-api): build on the same API the apps use
- [Self-hosting](docs/self-hosting.md): HTTPS, administration, storage and backups

## Contributing

Read [Development](docs/development.md) to set up a development environment, [Architecture](docs/architecture.md) for how the code is organized, and [Releasing](docs/releasing.md) for how versions ship. Commit subjects follow [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/).

## License

Mobius is licensed under the [Apache License 2.0](LICENSE).
