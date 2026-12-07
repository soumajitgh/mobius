# Introduction

Mobius is a Go and Expo foundation for a local connectivity demo. The Go server exposes process status over REST and publishes system events over WebSocket. The browser dashboard displays that status, and the Expo app connects to the same server.

Use the demo to verify that the server is ready and that your phone, emulator, or simulator can reach it. The dashboard is available at `/admin/` after you sign in, and `GET /api/v1/system/status` reports readiness, version, and uptime.

For setup instructions and source code, see the [Mobius repository](https://github.com/soumajitgh/mobius#quick-start).

Use the [Environment Agent](./features/environment-agent.md) to build and reuse local Docker development environments.
