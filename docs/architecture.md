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
| Accounts, projects, sessions, harness versions, tasks, monitoring, and system status | `apps/server/internal/modules` |
| HTTP routing, CORS/auth middleware, JSON API, WebSocket streams, and editor proxy | `apps/server/internal/transport` |
| Sandbox lifecycle, runner, and host communication protocol | `apps/server/internal/runtime` |
| Git providers, LLM profiles, title/PR generation, and push notifications | `apps/server/internal/integrations` |
| Configuration, SQLite connections, event journal, IDs, diffs, and encrypted storage | `apps/server/internal/platform` |
| Server SQLite schema and embedded migrations | [apps/server/migrations](../apps/server/migrations/README.md) |
| Container Dockerfiles and operational guides | [infra](../infra/README.md) |
| Store listings and brand media assets | `assets` |

## Server (`apps/server`)

A single Go module (`github.com/soumajitgh/mobius/apps/server`) builds the API server (`mobius`), the in-container sandbox runner (`mobius-runner`), and the standalone migration CLI (`mobius-migrate`). Builds with the `embedweb` tag, which releases use, also embed the web dashboard, and `transport/spa` serves it at `/web`. Other builds serve only the API and the editor tunnel, so Go development needs no web build.

Package import boundaries are enforced by `TestImportBoundaries` in `apps/server/internal/app/architecture_test.go`:

- `modules` never import `transport`, `app`, or `integrations/llm/eino`.
- `platform` never imports `modules`, `transport`, or `app`.
- `transport/api` and `transport/editor` stay independent of each other; `app` and `httpserver` wire them together.
- `runtime/runner` never imports `modules` or `transport`; host and runner communicate exclusively through `runtime/protocol`.

### From a request to a turn

A session request enters through the versioned REST API (`/api/v1/*`) or WebSocket streams (`/api/v1/sessions/{sessionId}/stream`, `/browser/stream`). The transport validates input, checks Bearer authentication and CORS/origin policy, and delegates to the session manager. The manager coordinates workspace preparation, Docker container lifecycle, and agent turns. The runner executes inside each sandbox container and exchanges messages with the host over `runtime/protocol`. The session event log supplies replay and live subscriptions.

The task service owns queue persistence, scheduling, and host admission control. Its runtime interface lets the session manager validate ownership in the enqueue transaction, and the final claim runs under the same lock as manual sends. A turn completion trigger records the task outcome in the event transaction. Keep the lock and transaction boundaries intact when changing either module.

Session files that share manager state remain in one Go package. The `session/agent` package builds harness configuration and embeds the system prompt. The `session/workspace` package parses file listings and validates paths. Title and pull request generation use interfaces implemented by `integrations/llm/sessionagent`, wired in `app`.

The `harness` module selects which installed version of OpenCode, Codex, Claude Code, or Antigravity a session starts. It owns `catalog.json`, automatic update scheduling, and fallback from broken versions. Sessions, the OpenVSCode editor, and CLI logins acquire a version and hold it until exit so updates never delete binaries in use. [Harness versions](../infra/README.md#harness-versions)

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
