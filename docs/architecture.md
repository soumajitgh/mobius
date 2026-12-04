# Architecture

Mobius uses one Go module. The control plane uses one HTTP listener. A parent Chi router mounts the admin dashboard, generated REST handlers, and WebSocket upgrade. The Expo app remains an independent npm package. The Compose development server connects to PostgreSQL through GORM.

| Package | Responsibility |
| --- | --- |
| `cmd/mobius` | Signal context, process configuration and structured logging |
| `cmd/migrate` | Explicit Goose migration commands |
| `cmd/runner`, `runner` | Standalone sandbox executable, configuration, and bounded shutdown |
| `runner/process` | Linux subprocess lifecycle, standard I/O, exit reporting, and process-group cleanup |
| `runner/protocol`, `runner/server`, `runner/client` | Private Runner contract, authenticated HTTP API, and control-plane client |
| `internal/sandbox`, `internal/sandbox/docker` | Sandbox policy, Runner provisioning and identity verification, and Docker infrastructure |
| `internal/config` | Environment parsing and validation |
| `internal/app` | Construction, startup connectivity, listener lifecycle and bounded shutdown |
| `internal/database` | PostgreSQL connection setup and startup connectivity check |
| `internal/httpserver` | Chi routing, request logging, HTTP deadlines and WebSocket delivery |
| `internal/httpserver/middleware` | Request guards and shared HTTP helpers |
| `internal/api` | OpenAPI-generated Chi registration, typed JSON and problem responses |
| `internal/admin` | Dashboard routes, cookie authentication, templ views and embedded assets |
| `internal/identity` | Shared sign-in, sessions, onboarding, account management and validation |
| `internal/identity/postgres` | GORM-backed identity store and transactions |
| `internal/system` | Process start, version, uptime, readiness and startup publication |
| `internal/event` | Bounded process-local journal and atomic replay/subscription |
| `mobile/src/core` | API origin, typed status requests and reconnectable event client |

The REST API and dashboard are sibling packages that call the same system and identity services. The dashboard owns its npm package, templates and browser assets. The API owns its JSON types and maps them to service inputs and results.

The WebSocket adapter has a bounded number of active connections. The journal stores an event before fan-out and disconnects subscribers when their queues fill. During shutdown readiness clears, subscriptions close, and HTTP and WebSocket connections drain within a deadline. Client connection lifetimes belong to the transport.

The application verifies PostgreSQL connectivity before opening the HTTP listener and closes the connection pool on exit. The identity package defines the repository interface and `identity/postgres` implements it. Goose applies versioned SQL from [`server/migrations`](../server/migrations/README.md) at startup before the HTTP listener opens. Status and event data live in memory.

The Go module path is `github.com/soumajitgh/mobius/server`. The OpenAPI and JSON Schema contracts live in `api/`. Root Make targets keep generation and verification coordinated.

The Runner lives in the execution plane and has its own private listener inside the sandbox. The Sandbox service creates and starts the container, polls Runner readiness, and verifies runtime identity before returning a provisioned sandbox. The Docker provider owns private endpoint discovery and generation credentials. The Runner uses the Go standard library, Chi, and Linux system call bindings from `golang.org/x/sys/unix`.

The Runner owns one Linux process supervisor and starts it idle. A managed child runs with the sandbox identity, an explicit environment, and separate stdin, stdout, and stderr pipes. A child exit is recorded independently of group cleanup, and uncertain cleanup prevents reuse of the supervisor. On Runner shutdown the supervisor terminates the managed group while the private HTTP server drains. Docker init reaps orphaned children, and Docker teardown owns processes outside the managed group.

## Future boundaries

Reserve these responsibilities for later phases. Choose persistence schemas, the agent engine, provider interfaces and execution isolation when requirements are available.

- `session` owns durable conversation state, message submission and execution lifecycle. A future run must outlive client disconnection.
- `agent` owns orchestration and provider integration.
- `workspace` owns repositories, file access, authorization and path containment.
- `runtime` owns isolated execution and its privileges, filesystems, credentials, network and resource limits. Hostile multi-tenant workloads need isolation beyond containers alone. Keep runtime privileges and sockets away from the HTTP process.
- `approval` owns durable human authorization and audit history.
- `event` can gain a durable session journal with transactional sequencing and publication after persistence. Record and recover session events across server restarts.

Future session stream upgrades and replays require authentication and authorization. Write operations also require validation and idempotency where appropriate, and cookie-authenticated browser mutations need CSRF protection. Arbitrary shell execution belongs outside the control plane.

PostgreSQL stores accounts, sessions, refresh history and bootstrap state. Role changes and account disablement revoke sessions transactionally. Future private resources must store an owner ID and constrain every read and mutation by the authenticated principal, including administrator requests. Agent runtimes also require execution-level isolation.
