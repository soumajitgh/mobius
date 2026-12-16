# Working on Mobius

Mobius runs and reviews coding sessions from the web or a phone. `contract/openapi.yaml` is the contract for the Go server (`server/`), the Expo app (`mobile/`) and the Docusaurus site (`website/`). Rules for all agents live here only.

[Read first](#read-first) · [Rules](#rules) · [Verify](#verify)

## Read first

| Doc | When |
| --- | --- |
| [`docs/architecture.md`](docs/architecture.md) | Package ownership and dependencies |
| [`README.md`](README.md) | What Mobius is and the user quick start |
| [`docs/development.md`](docs/development.md) | Development setup, commits and CI |
| [`docs/self-hosting.md`](docs/self-hosting.md) | Server configuration, HTTPS and administration |
| [`infra/README.md`](infra/README.md) | Compose, sandbox runner, storage, signing key |
| [`server/migrations/README.md`](server/migrations/README.md) | Database migrations |
| [`website/docs/api/index.md`](website/docs/api/index.md) | API behavior and conventions |
| [`website/docs/design/mobile.md`](website/docs/design/mobile.md) | Mobile UI |
| [`website/docs/design/web.md`](website/docs/design/web.md) | Web dashboard UI |
| [`website/STYLE_GUIDE.md`](website/STYLE_GUIDE.md) | Any page in `website/docs/` |
| [`website/doc-templates/`](website/doc-templates/) | New documentation page |
| [`server/internal/modules/session/agent/prompts/`](server/internal/modules/session/agent/prompts/) | Session agent runtime prompts |
| [`server/internal/integrations/llm/sessionagent/prompts/`](server/internal/integrations/llm/sessionagent/prompts/) | Title and pull request prompts |
| [`.github/pull_request_template.md`](.github/pull_request_template.md) | Pull requests |
| [`docs/releasing.md`](docs/releasing.md) | Versions, releases and release workflows |

## Rules

- Keep Go business logic in `server/internal/modules`. Wire implementations in `app`. Keep API and web handlers independent and use `runtime/protocol` for host and runner messages.
- Keep Expo routes thin. Expose cross-feature imports through each feature’s `index.ts`. Keep `core` and `shared` independent of features.
- Extract independent behavior and its tests when a file grows to handle multiple jobs. Keep state and locking with the owning package.
- Add new SQL migrations after the baseline. Never rewrite released migrations.
- Change the contract and implementation together, then run `make generate`.
- Never edit generated files (`website/docs/reference/`, `*_templ.go`, API bindings); change their source.
- Never invent behavior, defaults, limits or error codes. Verify against code.
- Update docs in the same change as the behavior they describe.

## Verify

| Surface | Command |
| --- | --- |
| Boundaries | `make architecture-check` |
| Mobile | `npm run typecheck && npm run lint && node --test tests/*.test.mjs` in `mobile/`, then test on a device |
| Server | `make test`; `make test-integration` for database or identity changes |
| Contract | `make generate-check` |
| Docs | `make docs-build` |
| All | `make check` |
