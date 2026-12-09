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
| `internal/web` | Dashboard routes, cookie authentication, templ views and embedded assets |
| `internal/identity` | Shared sign-in, sessions, onboarding, account management and validation |
| `internal/identity/sqlite` | GORM-backed identity store and transactions |
| `internal/project` | Project metadata, setup instructions and persistent workspace directories |
| `internal/gitprovider` | Owner-scoped Git provider access tokens and repository credentials |
| `internal/sandbox` | Project-owned sandbox records, lifecycle and recovery |
| `internal/sandbox/docker` | Docker Engine image, container, execution and health operations |
| `internal/session` | Project sessions: records in SQLite, and worktree and harness startup in the project sandbox |
| `internal/runner` | The in-sandbox runner: health API, builder commands, and session worktrees and harness startup over OpenCode ACP |
| `internal/runner/protocol` | Messages the server and the runner exchange for sessions |
| `internal/system` | Process start, version, uptime, readiness and startup publication |
| `internal/event` | Bounded process-local journal and atomic replay/subscription |
| `mobile/src/core` | API origin, typed status requests and reconnectable event client |

The REST API and dashboard are sibling packages that call the same system and identity services. The dashboard owns its npm package, templates and browser assets. The API owns its JSON types and maps them to service inputs and results.

The WebSocket adapter has a bounded number of active connections. The journal stores an event before fan-out and disconnects subscribers when their queues fill. During shutdown readiness clears, subscriptions close, and HTTP and WebSocket connections drain within a deadline. Client connection lifetimes belong to the transport.

The application opens SQLite and applies [embedded Goose migrations](https://github.com/soumajitgh/mobius/blob/main/server/migrations/README.md) before starting its HTTP listener. The identity package defines the repository interface and `identity/sqlite` implements it. SQLite uses WAL journaling, foreign-key enforcement, and a single pooled connection. Each data directory belongs to one Mobius server. Status and event data live in memory.

The Go module path is `github.com/soumajitgh/mobius/server`. The OpenAPI and JSON Schema contracts live in `api/`. Root Make targets keep generation and verification coordinated.

## Future boundaries

Reserve these responsibilities for later phases. Choose persistence schemas, the agent engine, provider interfaces and execution isolation when requirements are available.

- `session` owns session records, worktrees and harness startup; see [Sessions](../features/sessions.md). Conversation state, message submission and the turn lifecycle come next. A future turn must outlive client disconnection.
- `agent` owns orchestration and provider integration.
- Future workspace services can add repository checkout and authorized file access to the project-owned workspace.
- Future execution services can use the sandbox lifecycle to manage task execution and scoped credential delivery.
- `approval` owns durable human authorization and audit history.
- `event` can gain a durable session journal with transactional sequencing and publication after persistence. Record and recover session events across server restarts.

Future session stream upgrades and replays require authentication and authorization. Write operations also require validation and idempotency where appropriate, and cookie-authenticated browser mutations need CSRF protection. Arbitrary shell execution belongs outside the control plane.

SQLite records the sole account in the instance state. On upgrade, the migration selects the earliest active administrator and archives the other accounts, including their sessions. Existing resources retain their account IDs. A development root email change updates the existing owner’s email while preserving its ID.
