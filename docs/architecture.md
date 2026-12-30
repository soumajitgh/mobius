# Mobius architecture

A single Go module in `apps/server/` builds the API server, sandbox runner and migration CLI, and embeds SQLite migrations. The React web app (`apps/web/`), Expo mobile app (`apps/mobile/`), Docusaurus site (`apps/docs/`), and shared packages (`packages/*`) are orchestrated by pnpm workspaces and Turborepo. Start with the [development guide](development.md) for commands.

## Where a change belongs

| Responsibility | Location |
| --- | --- |
| Public OpenAPI contract, TypeScript API client and WebSocket streams | `packages/api` (`packages/api/openapi.yaml`) |
| Shared TypeScript, ESLint and Prettier configs | `packages/{typescript,eslint,prettier}-config` |
| React web dashboard | `apps/web` |
| Expo mobile app | `apps/mobile` |
| Published user and API documentation site | `apps/docs` |
| Process entry points and CLI flags | `apps/server/cmd/{mobius,runner,migrate}` |
| Construction, startup, recovery and shutdown | `apps/server/internal/app` |
| Accounts, projects, sessions, harness versions, tasks, monitoring and system status | `apps/server/internal/modules` |
| HTTP routing, middleware, JSON API, WebSocket streams and editor proxy | `apps/server/internal/transport` |
| Sandbox lifecycle, runner and host communication | `apps/server/internal/runtime` |
| Git providers, LLM profiles, generation and notifications | `apps/server/internal/integrations` |
| Configuration, SQLite connections, event journal, IDs, diffs and encrypted storage | `apps/server/internal/platform` |
| SQLite schema | [apps/server/migrations](../apps/server/migrations/README.md) |
| Container builds and operations | [infra](../infra/README.md) |
| Store & brand media assets | `assets` |

## From a request to a turn

A session request enters through the REST API or WebSocket streams. The transport parses input, verifies access and calls session operations on the session manager. The manager coordinates workspace preparation, container access and turns. The runner exchanges messages with the host over the runtime protocol. The session event log supplies replay and subscriptions.

The task service owns queue persistence, scheduling and admission. Its runtime interface lets the session manager validate ownership in the enqueue transaction. The final claim runs under the same lock as manual sends. A turn completion trigger records the task outcome in the event transaction. Keep the lock and transaction boundaries intact when changing either module.

Session files that share manager state remain one Go package. The agent package builds harness configuration and embeds the system prompt. The workspace package parses file listings and validates paths. Title and pull request generation use interfaces implemented by the LLM session agent. The application selects the implementations.

The harness module decides which installed version of OpenCode, Codex, Claude Code or Antigravity a session starts. It owns the catalogue, the update schedule and the switch back from a broken version. Sessions, the editor and CLI sign-ins ask it for a version and hold that version until they end, so an update never removes files in use. It installs through an interface that the sandbox lifecycle implements, and the application passes it the start request that sessions build. [Harness versions](../infra/README.md#harness-versions)

## Mobile

Expo Router files under `apps/mobile/src/app` select screens and parse route parameters. Each feature exposes its public API through `index.ts`. Use relative imports within a feature and its public entry point from another feature. Keep cross-feature exports small to avoid pulling screens into unrelated code.

The API client owns HTTP transport, token refresh and caching. Endpoint factories share the authenticated client. Provider composition lives in `core/providers`. Features own query invalidation and interaction state. Model selection is shared by settings and the session composer. Reusable application controls live in `shared/components`, and low-level primitives live in `shared/ui`.

## Decisions

- [Application boundaries](decisions/0001-modular-monolith.md)
- [API ownership](decisions/0002-api-contract.md)
- [Runner boundary](decisions/0003-sandbox-runtime.md)
- [Initial schema](decisions/0004-database-baseline.md)
