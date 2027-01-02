# Working on Mobius

Mobius runs AI coding sessions on your own machines, from the web or a phone. [`packages/api/openapi.yaml`](packages/api/openapi.yaml) is the API contract. The typed operations in `apps/server/internal/modules/*/httpapi` (assembled in `apps/server/internal/restapi` via `apps/server/internal/httpkit`) generate it for the shared TypeScript client in `packages/api/`, the React web app in `apps/web/`, the Expo app in `apps/mobile/`, and the Docusaurus site in `apps/website/`. These rules apply to every agent.

## Code

Each server feature has one module folder in `apps/server/internal/modules/`, such as `modules/project`, owning its business logic, persistence, adapters, and `httpapi/` handlers (built on `internal/httpkit`). Keep module core packages free of HTTP imports, mount module routes in `restapi/router.go`, wire implementations and adapters in `app`, keep `runtime` independent of feature modules, and send host and runner messages through `runtime/protocol`. The [architecture](docs/architecture.md) explains package ownership. In the web and Expo apps, keep routes thin, expose cross-feature imports through each feature's `index.ts`, and keep `core` and `shared` independent of features. When a file starts handling several jobs, extract the independent behavior with its tests, and keep state and locking with the owning package.

Change the API in the Go operations and models, then run `make generate` (or `pnpm run generate`). Never edit generated files (`packages/api/openapi.yaml`, TypeScript API types, `apps/website/docs/reference/`); change their source. Add [SQL migrations](apps/server/migrations/README.md) after the baseline and never rewrite released ones. Never invent behavior, defaults, limits or error codes: verify them against the code.

## Docs

Update docs in the same change as the behavior they describe. Pages in `apps/website/docs/` follow the [style guide](apps/website/STYLE_GUIDE.md) and start from a [template](apps/website/doc-templates/). UI work follows the [mobile](apps/website/docs/design/mobile.md) and [web](apps/website/docs/design/web.md) design guides, and API work follows the [API conventions](apps/website/docs/api/index.md). Agent prompts live in [`modules/session/harnessconfig/prompts`](apps/server/internal/modules/session/harnessconfig/prompts/) and [`modules/llm/drafts/prompts`](apps/server/internal/modules/llm/drafts/prompts/).

## Verify and ship

Run `make check`, or the narrower [verification command](docs/development.md#verification) for what you changed, and test mobile changes on a device. Commit subjects follow Conventional Commits, and pull requests use the [template](.github/pull_request_template.md). [Releasing](docs/releasing.md) covers versions, and [infra](infra/README.md) and [self-hosting](docs/self-hosting.md) cover Compose, storage and server setup.
