# Introduction

Mobius is a self-hosted control plane for AI coding sessions, composed of a Go API server (`apps/server`), a React web dashboard (`apps/web`) and an Expo mobile app (`apps/mobile`). Each project gets a persistent workspace and an isolated Docker sandbox that starts on demand. Both the web dashboard and the mobile app talk to the same versioned REST and WebSocket API.

To run your first server and pair a phone, follow [Set up a Mobius server](./guides/set-up-server.md). Once you sign in to the dashboard, scan the QR code on **Dashboard** or **Connections** with the mobile app to pair your phone. Create projects and send prompts from the mobile app, then filter recent sessions by status, inspect live transcripts, launch OpenVSCode in your browser or monitor host resource usage from the dashboard.

On **Projects** in the dashboard, search for sessions by title or project name, filter by project or lifecycle state and sort results. Select multiple sessions to start their sandboxes, star or unstar them, or delete them. **Select all** applies to loaded sessions only. Open **Repositories** to view projects without sessions or delete a project and its sessions. [`GET /api/v1/system/status`](/docs/reference/get-system-status) reports readiness, version and uptime so you can verify that a phone, emulator or browser reaches the server.

To give a project's sessions the runtimes and system packages its repository needs, [install a toolchain](./guides/toolchain.md) or [use a project sandbox image](./guides/sandbox-image.md). To manage coding agent versions, see [Update a harness](./guides/harness-versions.md).

When you contribute to Mobius, follow the [database design guide](./design/database.md) for server storage, the [web design guide](./design/web.md) for the React dashboard and the [mobile design guide](./design/mobile.md) for the Expo app.

## Build on the API

The web dashboard and the mobile app use the same REST and WebSocket API that you can call from your own tools.

- [API overview](./api/index.md): base URL, CORS, versioning and conventions.
- [Authentication](./api/authentication.md): onboarding, sign-in, device pairing, password recovery and token refresh.
- [API reference](/docs/reference/mobius-api): every operation and schema, generated from `packages/api/openapi.yaml`.

Mobius has one account per installation. Create it during onboarding with your name, email and password, and use it to sign in to the dashboard or API. Use [`PATCH /api/v1/account`](/docs/reference/update-account) to change its name, email, password or Git author identity overrides. Changing the password revokes all existing sessions.
