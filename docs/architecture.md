# Architecture

Mobius uses one Go module and one public-facing server listener. A parent Chi router mounts the admin dashboard, generated REST handlers, and WebSocket upgrade. The Expo app remains an independent npm package. The server stores identity data in a local SQLite database through GORM.

| Package | Responsibility |
| --- | --- |
| `cmd/mobius` | Signal context, process configuration and structured logging |
| `cmd/migrate` | Explicit Goose migration commands |
| `internal/config` | Environment parsing and validation |
| `internal/app` | Construction, startup connectivity, listener lifecycle and bounded shutdown |
| `internal/database` | SQLite file setup, connection settings and startup check |
| `internal/httpserver` | Chi routing, request logging, HTTP deadlines and WebSocket delivery |
| `internal/httpserver/middleware` | Request guards and shared HTTP helpers |
| `internal/api` | OpenAPI-generated Chi registration, typed JSON and problem responses |
| `internal/admin` | Dashboard routes, cookie authentication, templ views and embedded assets |
| `internal/identity` | Shared sign-in, sessions, onboarding, account management and validation |
| `internal/identity/sqlite` | GORM-backed identity store and transactions |
| `internal/system` | Process start, version, uptime, readiness and startup publication |
| `internal/event` | Bounded process-local journal and atomic replay/subscription |
| `mobile/src/core` | API origin, typed status requests and reconnectable event client |

The REST API and dashboard are sibling packages that call the same system and identity services. The dashboard owns its npm package, templates and browser assets. The API owns its JSON types and maps them to service inputs and results.

The WebSocket adapter has a bounded number of active connections. The journal stores an event before fan-out and disconnects subscribers when their queues fill. During shutdown readiness clears, subscriptions close, and HTTP and WebSocket connections drain within a deadline. Client connection lifetimes belong to the transport.

The application opens SQLite and applies [embedded Goose migrations](../server/migrations/README.md) before starting its HTTP listener. The identity package defines the repository interface and `identity/sqlite` implements it. SQLite uses WAL journaling, foreign-key enforcement, and a single pooled connection. Each data directory belongs to one Mobius server. Status and event data live in memory.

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

SQLite stores accounts, sessions, refresh history and bootstrap state. Role changes and account disablement revoke sessions transactionally. Future private resources must store an owner ID and constrain every read and mutation by the authenticated principal, including administrator requests. Agent runtimes also require execution-level isolation.
