# Mobius

Mobius is a Go and Expo foundation with a generic server connectivity demo. The Go server serves an embedded templ and HTMX dashboard, a versioned REST API, and a WebSocket system event stream. The existing Expo home screen reads status and reconnects to the stream.

## Quick start

Use Git, GNU Make, Bash, curl, Go 1.27.4, Node.js 24.15.0, and npm 11.12.1.

```sh
make setup
make dev-backend
```

Open the [local admin dashboard](http://127.0.0.1:8080/admin/). Set `EXPO_PUBLIC_API_URL` in `mobile/.env` and run `make dev-mobile` in a second terminal. Run `make dev` to supervise Air and Expo together.

Run `make dev-compose` with Docker Compose to start the server and PostgreSQL together with automatic rebuilds. The stack reads local settings from the root `.env`. [Compose development](infra/README.md)

The server defaults to loopback and is unauthenticated. Bind to a private LAN address or explicitly use `HOST=0.0.0.0` for device development on a trusted network. Keep it off the public internet. [Development and device networking](docs/development.md)

| Route | Purpose |
| --- | --- |
| `GET /`, `GET /admin` | Redirect to `/admin/` |
| `GET /admin/`, `GET /admin/partials/system-status` | Dashboard and HTMX refresh fragment |
| `GET or HEAD /admin/assets/{app.css,htmx.min.js}` | Embedded assets |
| `GET /healthz` | Legacy liveness check |
| `GET /readyz` | Readiness check |
| `GET /api/v1/system/status` | Process readiness, version and uptime |
| `GET /api/v1/system/events` | Cursor-based replay |
| `GET /api/v1/system/stream` | WebSocket upgrade and system event delivery |

Use `make help` for targets, `make check` for full verification, `make build-backend` for `server/bin/mobius`, and `make backend-image` for the local container build. The binary runs with its embedded assets and requires only the executable at runtime.

[Development](docs/development.md) · [Architecture](docs/architecture.md) · [REST contract](api/openapi.yaml) · [WebSocket protocol](docs/realtime.md)
