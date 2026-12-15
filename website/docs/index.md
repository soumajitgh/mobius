# Introduction

Mobius is a self-hosted control plane for project sandboxes, with a Go server, a web dashboard and an Expo mobile app. Each project gets a persistent workspace and a Docker runtime that starts on demand. The Go server exposes a versioned REST API and publishes system events over WebSocket. The web dashboard and the Expo app connect to the same server.

The dashboard is available at `/web/` after you sign in. Create projects and sessions in the mobile app. On **Projects** in the dashboard, search for sessions or filter by project. Select multiple sessions to start their sandboxes, star or unstar them, or delete them. **Select all** applies to loaded sessions only. Open **Repositories** to see projects without sessions or delete a project and its sessions. `GET /api/v1/system/status` reports readiness, version and uptime, so you can check that the server is ready and that your phone, emulator or simulator can reach it.

For setup instructions and source code, see the [Mobius repository](https://github.com/soumajitgh/mobius#quick-start).

To give a project's sessions the runtimes and system packages its repository needs, [install a toolchain](./guides/toolchain.md) or [use a project sandbox image](./guides/sandbox-image.md).

When you build a screen for the Expo app, the [mobile design guide](./design/mobile.md) covers layout, controls, accessibility and how to handle loading and offline states.

## Build on the API

The mobile app and the dashboard use the same REST and WebSocket API that you can call from your own tools.

- [API overview](./api/index.md): base URL, versioning and conventions.
- [Authentication](./api/authentication.md): sign in, pair a device and refresh tokens.
- [API reference](/docs/reference/mobius-api): every operation and schema, generated from the OpenAPI document.

Mobius has one account per installation. Create it during onboarding with your name, email, and password, and use it to sign in to the dashboard or API. Use `PATCH /api/v1/auth/me` to change its name, email, password, or Git author identity overrides. A password change revokes existing sessions.

On upgrade from a multi-account installation, Mobius keeps the earliest active administrator as the owner and revokes other accounts’ sessions. Archived account data stays associated with its original account.
