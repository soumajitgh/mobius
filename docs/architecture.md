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
| One server feature: its logic, storage, and HTTP API | `apps/server/internal/{session,project,identity,harness,task,monitoring,system,gitprovider,llm,push}` |
| HTTP router, CORS/auth middleware, shared REST helpers, API docs page, and embedded dashboard | `apps/server/internal/transport` |
| Sandbox lifecycle, runner, and host communication protocol | `apps/server/internal/runtime` |
| Server configuration from the environment | `apps/server/internal/config` |
| SQLite connections, event journal, IDs, diffs, and encrypted storage | `apps/server/internal/platform` |
| Server SQLite schema and embedded migrations | [apps/server/migrations](../apps/server/migrations/README.md) |
| Container Dockerfiles and operational guides | [infra](../infra/README.md) |
| Store listings and brand media assets | `assets` |

## Server (`apps/server`)

A single Go module (`github.com/soumajitgh/mobius/apps/server`) builds the API server (`mobius`), the in-container sandbox runner (`mobius-runner`), and the standalone migration CLI (`mobius-migrate`). Builds with the `embedweb` tag, which releases use, also embed the web dashboard, and `transport/spa` serves it at `/web`. Other builds serve only the API and the editor tunnel, so Go development needs no web build.

Package import boundaries are enforced by `TestImportBoundaries` in `apps/server/internal/app/architecture_test.go`:

- A feature's business logic never imports `transport`, `config`, `app`, or an API package. Only `llm` imports `llm/eino`.
- A feature's API package uses only `transport/rest` and `transport/middleware` from `transport`. It may use other features' API packages, for shared types.
- The API packages and the editor proxy in `session/editor` stay independent of each other; `transport/httpserver` mounts them together.
- `transport/rest` never imports a feature, and `platform` never imports another layer.
- `runtime/runner` never imports a feature or `transport`; host and runner communicate exclusively through `runtime/protocol`.

### Feature folders

Every folder in `apps/server/internal` is a feature, except `app`, `config`, `transport`, `runtime`, and `platform`. A feature with REST operations has the same shape:

```text
project/              business logic and storage
└─ projectapi/        request and response types, routes, and handlers
```

The API package is separate because the authentication middleware and the configuration use features themselves, so one package would import itself. `gitprovider` names its API package `gitapi`. The Tasks operations live in `session/sessionapi`, because the session manager serves the queue, and `push` has none.

### From a request to a turn

A session request enters through the versioned REST API (`/api/v1/*`) or WebSocket streams (`/api/v1/sessions/{sessionId}/stream`, `/browser/stream`). The transport validates input, checks Bearer authentication and CORS/origin policy, and delegates to the session manager. The manager coordinates workspace preparation, Docker container lifecycle, and agent turns. The runner executes inside each sandbox container and exchanges messages with the host over `runtime/protocol`. The session event log supplies replay and live subscriptions.

The task service owns queue persistence, scheduling, and host admission control. Its runtime interface lets the session manager validate ownership in the enqueue transaction, and the final claim runs under the same lock as manual sends. A turn completion trigger records the task outcome in the event transaction. Keep the lock and transaction boundaries intact when changing either feature.

Session files that share manager state remain in one Go package. The `session/harnessconfig` package builds harness configuration and embeds the system prompt. The `session/workspace` package parses file listings and validates paths. Title and pull request generation use interfaces implemented by `llm/drafts`, wired in `app`.

The `harness` feature selects which installed version of OpenCode, Codex, Claude Code, or Antigravity a session starts. It owns `catalog.json`, automatic update scheduling, and fallback from broken versions. Sessions, the OpenVSCode editor, and CLI logins acquire a version and hold it until exit so updates never delete binaries in use. [Harness versions](../infra/README.md#harness-versions)

## Web dashboard (`apps/web`)

The web app is a React + Vite SPA consuming `@mobius/api`. It lives under `/web`: `base` in `vite.config.ts` and `Prefix` in `transport/spa` must match. File-based TanStack Router routes under `apps/web/src/routes/` stay thin and delegate to feature modules under `apps/web/src/features/`. Each feature exposes cross-feature imports through its `index.ts`. Shared primitives live in `src/components/ui/` and transport/query setup lives in `src/lib/`.

## Mobile app (`apps/mobile`)

Expo Router files under `apps/mobile/src/app` select screens and parse route parameters. Each feature exposes its public API through `index.ts`. Use relative imports within a feature and import other features only through their public entry point (enforced by `apps/mobile/tests/architecture.test.mjs`). Keep cross-feature exports small.

The API client owns HTTP transport, single-flight token refresh, and caching. Provider composition lives in `src/core/providers`. Features own query invalidation and interaction state. Reusable controls live in `src/shared/components`, and low-level primitives live in `src/shared/ui`. Local SQLite schema and Drizzle migrations live in `apps/mobile/drizzle/`.

## Decisions

- [Application boundaries](decisions/0001-modular-monolith.md)
- [API ownership](decisions/0002-api-contract.md)
- [Runner boundary](decisions/0003-sandbox-runtime.md)
- [Initial schema](decisions/0004-database-baseline.md)
