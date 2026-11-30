# Architecture

Mobius uses one Go module and one HTTP listener. A parent Chi router mounts the admin dashboard, generated REST handlers, and WebSocket upgrade. The Expo app remains an independent npm package. The Compose development server connects to PostgreSQL through GORM.

| Package | Responsibility |
| --- | --- |
| `cmd/mobius` | Signal context, process configuration and structured logging |
| `cmd/migrate` | Explicit Goose migration commands |
| `internal/config` | Environment parsing and validation |
| `internal/app` | Construction, startup connectivity, listener lifecycle and bounded shutdown |
| `internal/database` | PostgreSQL connection setup using GORM |
| `internal/httpserver` | Chi routing, request IDs, request logging, recovery and HTTP deadlines |
| `internal/api` | OpenAPI-generated Chi registration, typed JSON and problem responses |
| `internal/admin` | Server-rendered templ status views and embedded dashboard assets |
| `internal/system` | Process start, version, uptime, readiness and startup publication |
| `internal/system/postgres` | GORM-backed connectivity check for the system feature |
| `internal/event` | Bounded process-local journal and atomic replay/subscription |
| `internal/realtime` | Local WebSocket delivery, heartbeat and connection draining |
| `mobile/src/core` | API origin, typed status requests and reconnectable event client |

REST and HTML adapters read the same system service directly. The WebSocket adapter has a bounded number of active connections. The journal stores an event before fan-out and disconnects subscribers when their queues fill. During shutdown readiness clears, subscriptions close, and HTTP and WebSocket connections drain within a deadline. Client connection lifetimes belong to the transport.

When configured, the application verifies PostgreSQL connectivity before opening the HTTP listener and closes the connection pool on exit. Each feature owns its GORM models and repositories in its own `internal/<feature>/postgres` package. `internal/database` supplies shared connection setup. Goose applies versioned SQL from [`server/migrations`](../server/migrations/README.md) when invoked explicitly. Status and event data live in memory.

The Go module path is `github.com/soumajitgh/mobius/server`. The OpenAPI and JSON Schema contracts live in `api/`. Root Make targets keep generation and verification coordinated.

## Future boundaries

Reserve these responsibilities for later phases. Choose persistence schemas, the agent engine, provider interfaces and execution isolation when requirements are available.

- `session` owns durable conversation state, message submission and execution lifecycle. A future run must outlive client disconnection.
- `agent` owns orchestration and provider integration.
- `workspace` owns repositories, file access, authorization and path containment.
- `runtime` owns isolated execution and its privileges, filesystems, credentials, network and resource limits. Hostile multi-tenant workloads need isolation beyond containers alone. Keep runtime privileges and sockets away from the HTTP process.
- `approval` owns durable human authorization and audit history.
- `event` can gain a durable session journal with transactional sequencing and publication after persistence. Record and recover session events across server restarts.

Future session stream upgrades and replays require authentication and authorization. Write operations also require validation and idempotency where appropriate, and cookie-authenticated browser mutations need CSRF protection. Arbitrary shell execution belongs outside the control plane.
