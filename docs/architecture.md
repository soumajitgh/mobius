# Architecture

Mobius uses one Go module. The control plane uses one HTTP listener. A parent Chi router mounts the admin dashboard, generated REST handlers, and WebSocket upgrade. The Expo app is an independent npm package. The control plane stores identity data in a local SQLite database through GORM.

| Package | Responsibility |
| --- | --- |
| `cmd/mobius` | Signal context, process configuration and structured logging |
| `cmd/migrate` | Explicit Goose migration commands |
| `cmd/runner`, `runner` | Standalone sandbox executable, configuration, and bounded shutdown |
| `runner/process` | Linux subprocess lifecycle, standard I/O, exit reporting, and process-group cleanup |
| `runner/agent`, `runner/agent/acp`, `runner/agent/opencode` | Agent lifecycle, the bounded ACP transport, and the OpenCode adapter |
| `runner/event` | Durable Runner source events, turn receipts, acknowledgment, and replay |
| `runner/protocol`, `runner/server`, `runner/client` | Private Runner contract, authenticated HTTP API, and control-plane client |
| `internal/agent` | Static agent image resolution and deployment profile wiring |
| `internal/sandbox`, `internal/sandbox/docker` | Sandbox policy, Runner provisioning and identity verification, and Docker infrastructure |
| `internal/config` | Environment parsing and validation |
| `internal/app` | Construction, startup connectivity, listener lifecycle and bounded shutdown |
| `internal/database` | Data directory creation, SQLite connection setup, and startup verification |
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

One server owns the data directory and one SQLite connection shared by GORM and Goose. At startup the server creates the directory layout, verifies the database and applies the embedded migrations before opening HTTP. It drains HTTP and WebSocket activity before closing the pool. The identity package defines the repository interface, and `identity/sqlite` implements it. Status and control-plane events live in memory. [Writing SQL migrations](../server/migrations/README.md)

The Go module path is `github.com/soumajitgh/mobius/server`. The OpenAPI and JSON Schema contracts live in `api/`. Root Make targets keep generation and verification coordinated.

The Runner lives in the execution plane and has its own private listener inside the sandbox. The Sandbox service creates and starts the container, polls Runner readiness, and verifies runtime identity before returning a provisioned sandbox. The Docker provider owns private endpoint discovery and generation credentials. The Runner uses Chi for its private API, the ACP Go SDK for the coding agent, and `coder/websocket` for the event stream.

The Runner owns one Linux process supervisor and starts it idle. A managed child runs with the sandbox identity, an explicit environment, and separate stdin, stdout, and stderr pipes. A child exit is recorded independently of group cleanup, and uncertain cleanup prevents reuse of the supervisor. On Runner shutdown the supervisor terminates the managed group while the private HTTP server drains. Docker init reaps orphaned children, and Docker teardown owns processes outside the managed group.

### Agent-specific sandbox images

Accepted. `infra/sandbox/base.Dockerfile` owns the Runner, common tools, non-root user, and sandbox directories. `infra/sandbox/opencode.Dockerfile` extends it with checksum-pinned OpenCode and managed configuration. Each future agent gets its own derivative. The static registry resolves the selected agent to an approved image in `SandboxSpec` before provisioning. The Sandbox service and provider consume the resolved image and retain their existing ownership, storage, network, and resource policies.

The OpenCode image uses one ACP session and one active turn per Runner. OpenCode owns its native history on the session-state volume. The Runner durably records turn acceptance before returning a receipt and assigns source sequences to normalized events. A private WebSocket replays unacknowledged events and follows live activity. Consumers acknowledge a contiguous cursor only after persistence. Canonical session sequencing and the public journal are separate control-plane responsibilities.

## Future boundaries

Reserve these responsibilities for later phases. Choose persistence schemas, the agent engine, provider interfaces and execution isolation when requirements are available.

- `session` owns durable conversation state, message submission and execution lifecycle. A future run must outlive client disconnection.
- `agent` owns orchestration and provider integration.
- `workspace` owns repositories, file access, authorization and path containment.
- `runtime` owns isolated execution and its privileges, filesystems, credentials, network and resource limits. Hostile multi-tenant workloads need isolation beyond containers alone. Keep runtime privileges and sockets away from the HTTP process.
- `approval` owns durable human authorization and audit history.
- `event` can gain a durable session journal with transactional sequencing and publication after persistence. Record and recover session events across server restarts.

Future session stream upgrades and replays require authentication and authorization. Write operations also require validation and idempotency where appropriate, and cookie-authenticated browser mutations need CSRF protection. Arbitrary shell execution belongs outside the control plane.

SQLite stores accounts, sign-in sessions, refresh history, and bootstrap state. Role changes and account disablement revoke sessions transactionally. Future private resources must store an owner ID and constrain every read and mutation by the authenticated principal, including administrator requests. Agent runtimes also require execution-level isolation.
