# Mobius

Mobius is a Go and Expo development foundation. Product requirements are pending.

The repo contains a Go modular monolith in [server/](server/), an Expo Router app for Android and iOS in [mobile/](mobile/), and a shared [OpenAPI contract](api/openapi.yaml). The mobile home screen checks the server's `GET /healthz` endpoint. [PostgreSQL](infra/README.md) is optional local infrastructure.

## Quick start

Use Git, GNU Make, Bash, curl, Go 1.27.4, Node.js 24.15.0 LTS, and npm 11.12.1. See [platform prerequisites](docs/development.md#platform-prerequisites) for macOS, Linux, and WSL2.

```sh
make doctor
make setup
# Set EXPO_PUBLIC_API_URL in mobile/.env for your target.
make dev
```

Open the app in compatible Expo Go. For two terminals, run `make dev-backend` in one and `make dev-mobile` in the other. Verify the server from the host with `curl -fsS http://127.0.0.1:8080/healthz`.

| Target | Purpose |
| --- | --- |
| `help`, `doctor`, `setup` | List commands, verify tools, install locked dependencies and create missing env files |
| `dev`, `dev-backend`, `dev-mobile` | Start local development processes |
| `dev-android`, `dev-ios` | Open Expo on an Android target or iOS Simulator |
| `build`, `build-backend`, `build-mobile` | Compile Go or export Android and iOS JavaScript and assets |
| `test`, `test-backend`, `test-mobile` | Run unit tests |
| `lint`, `typecheck`, `fmt`, `fmt-check` | Run static checks or format source |
| `generate`, `generate-check`, `check` | Update API bindings, verify drift, or run the full check pipeline |
| `infra-up`, `infra-down`, `infra-logs`, `infra-ps` | Manage the optional local database |
| `backend-image`, `clean` | Build a local Docker image or remove build and coverage outputs |

See [Development](docs/development.md), [Architecture](docs/architecture.md), and [ADR 0001](docs/adr/0001-monorepo.md).
