# Working on Mobius

Mobius runs and reviews coding sessions from the web or a phone. `api/openapi.yaml` is the contract for the Go server (`server/`), the Expo app (`mobile/`) and the Docusaurus site (`website/`). Rules for all agents live here only.

[Read first](#read-first) · [Rules](#rules) · [Verify](#verify)

## Read first

| Doc | When |
| --- | --- |
| [`README.md`](README.md) | Setup, local run, instance admin |
| [`infra/README.md`](infra/README.md) | Compose, sandbox runner, storage, signing key |
| [`server/migrations/README.md`](server/migrations/README.md) | Database migrations |
| [`website/docs/api/index.md`](website/docs/api/index.md) | API behavior and conventions |
| [`website/docs/design/mobile.md`](website/docs/design/mobile.md) | Mobile UI |
| [`website/docs/design/web.md`](website/docs/design/web.md) | Web dashboard UI |
| [`website/STYLE_GUIDE.md`](website/STYLE_GUIDE.md) | Any page in `website/docs/` |
| [`website/doc-templates/`](website/doc-templates/) | New documentation page |
| [`server/internal/session/prompts/`](server/internal/session/prompts/) | Session agent runtime prompts |
| [`.github/pull_request_template.md`](.github/pull_request_template.md) | Pull requests |

## Rules

- Change the contract and implementation together, then run `make generate`.
- Never edit generated files (`website/docs/reference/`, `*_templ.go`, API bindings); change their source.
- Never invent behavior, defaults, limits or error codes. Verify against code.
- Update docs in the same change as the behavior they describe.
- Fix Vale errors reported after editing `website/docs/`. Without a hook, run `make docs-lint`.

## Verify

| Surface | Command |
| --- | --- |
| Mobile | `npm run typecheck && npm run lint && node --test tests/*.test.mjs` in `mobile/`, then test on a device |
| Server | `make test`; `make test-integration` for database or identity changes |
| Contract | `make generate-check` |
| Docs | `make docs-lint docs-build` |
| All | `make check` |
