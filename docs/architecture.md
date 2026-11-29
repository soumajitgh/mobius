# Architecture

Mobius uses one Go module and one HTTP listener. A parent Chi router mounts the admin dashboard, generated REST handlers, and WebSocket upgrade. The Expo app remains an independent npm package. PostgreSQL is optional local infrastructure and the server has no database dependency.

| Package | Responsibility |
| --- | --- |
| `cmd/mobius` | Signal context, process configuration and structured logging |
| `internal/app` | Construction, listener lifecycle and bounded shutdown |
| `internal/httpserver` | Chi routing, request IDs, request logging, recovery and HTTP deadlines |
| `internal/api` | OpenAPI-generated Chi registration, typed JSON and problem responses |
| `internal/admin` | Server-rendered templ status views and embedded dashboard assets |
| `internal/system` | Process start, version, uptime, readiness and startup publication |
| `internal/event` | Bounded process-local journal and atomic replay/subscription |
| `internal/realtime` | Local WebSocket delivery, heartbeat and connection draining |
| `mobile/src/core` | API origin, typed status requests and reconnectable event client |

REST and HTML adapters read the same system service directly. The WebSocket adapter has a bounded number of active connections. The journal stores an event before fan-out and disconnects subscribers when their queues fill. During shutdown readiness clears, subscriptions close, and HTTP and WebSocket connections drain within a deadline. Client connection lifetimes belong to the transport.

The Go module path is `github.com/soumajitgh/mobius/server`. The OpenAPI and JSON Schema contracts live in `api/`. Root Make targets keep generation and verification coordinated.

## Future boundaries

Reserve these responsibilities for later phases. Choose the database, agent engine, provider interfaces and execution isolation only when requirements are available.

- `session` owns durable conversation state, message submission and execution lifecycle. A future run must outlive client disconnection.
- `agent` owns orchestration and provider integration.
- `workspace` owns repositories, file access, authorization and path containment.
- `runtime` owns isolated execution and its privileges, filesystems, credentials, network and resource limits. Hostile multi-tenant workloads need isolation beyond containers alone. Keep runtime privileges and sockets away from the HTTP process.
- `approval` owns durable human authorization and audit history.
- `event` can gain a durable session journal with transactional sequencing and publication after persistence. Record and recover session events across server restarts.

Future session stream upgrades and replays require authentication and authorization. Write operations also require validation and idempotency where appropriate, and cookie-authenticated browser mutations need CSRF protection. Arbitrary shell execution belongs outside the control plane.
