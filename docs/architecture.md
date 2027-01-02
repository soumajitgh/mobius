# Mobius architecture

Mobius is a pnpm + Turborepo monorepo combining a Go control-plane API server (`apps/server`), a React web dashboard (`apps/web`), an Expo mobile app (`apps/mobile`), a Docusaurus documentation and marketing site (`apps/website`), and shared TypeScript packages (`packages/*`). Start with the [development guide](development.md) for setup and commands.

## Where a change belongs

| Responsibility | Location |
| --- | --- |
| Exported OpenAPI contract, TypeScript REST client, and WebSocket streams | `packages/api` (`packages/api/openapi.yaml`) |
| Shared TypeScript, ESLint, and Prettier workspace configs | `packages/{typescript,eslint,prettier}-config` |
| React web dashboard | `apps/web` |
| Expo mobile app | `apps/mobile` |
| Published marketing site, user docs, and generated API reference | `apps/website` |
| Go process entry points and CLI flags | `apps/server/cmd/{mobius,runner,migrate}` |
| Server wiring, startup hooks, recovery, and shutdown | `apps/server/internal/app` |
| One server feature module: logic, storage, and HTTP adapter (`httpapi/`) | `apps/server/internal/modules/{session,project,identity,preferences,harness,monitoring,system,gitprovider,llm,provider,push}` |
| Shared HTTP/OpenAPI kernel, Huma spec, pagination, idempotency, and middleware | `apps/server/internal/httpkit` |
| REST API router assembly, `Services`, OpenAPI contract export, and end-to-end API tests | `apps/server/internal/restapi` |
| Embedded web dashboard and API docs page | `apps/server/internal/webui` |
| Sandbox lifecycle, runner, and host communication protocol | `apps/server/internal/runtime` |
| Server configuration from the environment | `apps/server/internal/config` |
| SQLite connections, event journal, IDs, diffs, and encrypted storage | `apps/server/internal/platform` |
| Server SQLite schema and embedded migrations | [apps/server/migrations](../apps/server/migrations/README.md) |
| Container Dockerfiles and operational guides | [infra](../infra/README.md) |
| Store listings and brand media assets | `assets` |

## Server (`apps/server`)

A single Go module (`github.com/soumajitgh/mobius/apps/server`) builds the API server (`mobius`), the in-container sandbox runner (`mobius-runner`), and the standalone migration CLI (`mobius-migrate`). Builds with the `embedweb` tag, which releases use, also embed the web dashboard, and `webui` serves it at `/web`. Other builds serve only the API and the editor tunnel, so Go development needs no web build.

Package import boundaries are enforced by `TestImportBoundaries` in `apps/server/internal/app/architecture_test.go`:

- A module's core logic (`modules/<feature>`) never imports `httpkit`, `modules/*/httpapi`, `modules/*/editorproxy`, `restapi`, `webui`, `config`, or `app`. Only `modules/llm` imports `modules/llm/eino`.
- A module's HTTP adapter (`modules/<feature>/httpapi`, `modules/session/editorproxy`) imports `httpkit` and domain packages, never `app`, `restapi`, `webui`, or another module's HTTP adapter.
- `httpkit` core never imports `app`, `restapi`, `webui`, or `modules/*` (`httpkit/middleware` checks bearer auth via `modules/identity`).
- `restapi` assembles module routers and exports the OpenAPI contract, never importing `app`.
- `webui` and `platform` import no other layer.
- `runtime` (both `runtime/sandbox` and `runtime/runner`) never imports `modules/*`, `httpkit`, `restapi`, `webui`, `config`, or `app`; host and runner communicate exclusively through `runtime/protocol`.

### Packages

Each feature module under `apps/server/internal/modules/` owns its domain logic, storage, vendor adapters, and `httpapi/` handlers together. Shared infrastructure layers sit at the top of `apps/server/internal/`:

```text
app/           composition root: DI wiring, adapters, startup, and shutdown
config/        settings from the environment
httpkit/       Huma OpenAPI spec, Operation/Register, Problem, pagination, idempotency, middleware/
restapi/       top-level router assembly, Services, OpenAPI Contract(), and API integration tests
webui/         web dashboard of release builds, and the API docs page
runtime/       sandbox/, runner/, and the protocol/ between them
platform/      SQLite, events, IDs, diffs, and encrypted storage
modules/       feature modules:
  identity/    auth, pairing, recovery, account, sqlite/, httpapi/
  preferences/ user_settings storage and transactional preference updates
  project/     projects, host workspaces, httpapi/
  session/     sessions, host, turns, eventlog, attachments/, terminal/, browser/, editor/, editorproxy/, task/ (+ httpapi/), harnessconfig/, workspace/, httpapi/
  gitprovider/ Git connections, token sealing, github/, gitlab/, gitea/, httpapi/
  llm/         profiles, models, authsessions/, filestore/, eino/, drafts/, providers/, httpapi/
  provider/    unified Git+LLM provider catalog and connection facade, httpapi/
  harness/     harness version catalog, updates, fallback, httpapi/
  monitoring/  host/container metrics collector, series, httpapi/
  push/        Expo push notification delivery
  system/      readiness/uptime status, sandbox image catalog, httpapi/
```

Nest subpackages inside the module they belong to, such as `modules/llm/providers`, `modules/gitprovider/github`, or `modules/session/terminal`.

Each module's `httpapi/` package mounts its typed Huma operations onto `httpkit.Group` and owns its request/response DTOs. `restapi/router.go` mounts every module's routes and WebSockets, and `restapi/services.go` lists what the assembled router needs from `app`.

### From a request to a turn

A session request enters through the versioned REST API (`/api/v1/*`) or WebSocket streams (`/api/v1/sessions/{sessionId}/stream`, `/browser/stream`). The API validates input, checks Bearer authentication and CORS/origin policy, and delegates to the session manager. The manager coordinates workspace preparation, Docker container lifecycle, and agent turns. The runner executes inside each sandbox container and exchanges messages with the host over `runtime/protocol`. The session event log supplies replay and live subscriptions.

The task service owns queue persistence, scheduling, and host admission control. Its runtime interface lets the session manager validate ownership in the enqueue transaction, and the final claim runs under the same lock as manual sends. A turn completion trigger records the task outcome in the event transaction. Keep the lock and transaction boundaries intact when changing either feature.

Session files that share core lifecycle/turn state remain in `modules/session`. Independent stateful subsystems own their own packages and locks under `modules/session/`: `attachments/`, `terminal/`, `browser/`, `editor/`, `editorproxy/`, `task/` (with its own `httpapi/`), `harnessconfig/` (builds harness configuration and embeds the system prompt), and `workspace/` (parses file listings and validates paths). Title and pull request generation use interfaces implemented by `modules/llm/drafts`, adapted and wired in `app`.

The `harness` feature selects which installed version of OpenCode, Codex, Claude Code, or Antigravity a session starts. It owns `catalog.json`, automatic update scheduling, and fallback from broken versions. Sessions, the OpenVSCode editor, and CLI logins acquire a version and hold it until exit so updates never delete binaries in use. [Harness versions](../infra/README.md#harness-versions)

## Web dashboard (`apps/web`)

The web app is a React + Vite SPA consuming `@mobius/api`. It lives under `/web`: `base` in `vite.config.ts` and `DashboardPath` in `apps/server/internal/webui` must match. File-based TanStack Router routes under `apps/web/src/routes/` stay thin and delegate to feature modules under `apps/web/src/features/`. Each feature exposes cross-feature imports through its `index.ts`. Shared primitives live in `src/components/ui/` and transport/query setup lives in `src/lib/`.

## Mobile app (`apps/mobile`)

Expo Router files under `apps/mobile/src/app` select screens and parse route parameters. Each feature exposes its public API through `index.ts`. Use relative imports within a feature and import other features only through their public entry point (enforced by `apps/mobile/tests/architecture.test.mjs`). Keep cross-feature exports small.

The API client owns HTTP transport, single-flight token refresh, and caching. Provider composition lives in `src/core/providers`. Features own query invalidation and interaction state. Reusable controls live in `src/shared/components`, and low-level primitives live in `src/shared/ui`. Local SQLite schema and Drizzle migrations live in `apps/mobile/drizzle/`.

## Decisions

- [Application boundaries](decisions/0001-modular-monolith.md)
- [API ownership](decisions/0002-api-contract.md)
- [Runner boundary](decisions/0003-sandbox-runtime.md)
- [Initial schema](decisions/0004-database-baseline.md)
