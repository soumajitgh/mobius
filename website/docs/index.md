# Introduction

Mobius is a self-hosted control plane for project sandboxes, with a Go server, a web dashboard and an Expo mobile app. Each project gets a persistent workspace and a Docker runtime that starts on demand. The Go server exposes a versioned REST API and publishes system events over WebSocket. The web dashboard and the Expo app connect to the same server.

The dashboard is available at `/web/` after you sign in. `GET /api/v1/system/status` reports readiness, version and uptime, so you can check that the server is ready and that your phone, emulator or simulator can reach it.

For setup instructions and source code, see the [Mobius repository](https://github.com/soumajitgh/mobius#quick-start).

If you’re building a screen for the Expo app, the [mobile design guide](./mobile-design.md) covers layout, controls, accessibility and how to handle loading and offline states.

## Build on the API

The mobile app and the dashboard use the same REST and WebSocket API that you can call from your own tools.

- [API overview](./api/index.md): base URL, versioning and conventions.
- [Authentication](./api/authentication.md): sign in, pair a device and refresh tokens.
- [API reference](/docs/reference/mobius-api): every operation and schema, generated from the OpenAPI document.

Mobius has one account per installation. Create it during onboarding and use it to sign in to the dashboard or API. Use `PATCH /api/v1/auth/me` to change its name, email, or password. A password change revokes existing sessions.

On upgrade from a multi-account installation, Mobius keeps the earliest active administrator as the owner and revokes other accounts’ sessions. Archived account data stays associated with its original account.
