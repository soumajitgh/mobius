# Development

Follow the [quick start](../README.md#quick-start) for prerequisites and a first run. For an existing pre-launch database, read the [conversion guide](../apps/server/migrations/README.md#pre-launch-databases) before starting the server.

## Local setup

`make setup` verifies your local toolchain, downloads Go modules, runs `pnpm install --frozen-lockfile` (which also installs the Lefthook commit hook via `prepare`), and copies `.env.example` to `.env` when it is missing.

Every app reads that one `.env` in the repository root. The prefix names the app that uses a variable: `MOBIUS_SERVER_*` for the API server, `MOBIUS_WEB_*` for the dashboard and `MOBIUS_MOBILE_*` for the mobile app. Process environment variables take precedence. The dashboard and mobile builds include the values of their own variables, so keep private credentials in `MOBIUS_SERVER_*`.

- **`make dev`** starts the Go API server (`apps/server`) and the React web dashboard (`apps/web`) together in one terminal via Turborepo. Go serves the API, `/editor`, and proxies `/` and `/web` to Vite (`MOBIUS_SERVER_DEV_WEB_URL=http://localhost:5173`) so you open `http://127.0.0.1:8080` on one origin just like a packaged release, while keeping Vite HMR and Air hot reload.
- **`make dev-server`** runs only the Go API server (`apps/server`) on `http://127.0.0.1:8080` with Air hot reload. Outside production it serves Swagger UI at `/docs` and the OpenAPI document at `/openapi.json`; to call operations that need a token, sign in with `POST /api/v1/auth/login` and paste `access_token` under **Authorize**. It stores SQLite and credentials under `.mobius/` unless `MOBIUS_SERVER_DATA_DIR` is set to another absolute path. In `MOBIUS_SERVER_APP_ENV=development`, loopback browser origins (`localhost`, `127.0.0.1`, `[::1]`) are allowed automatically for CORS and WebSocket upgrades; you can also set `MOBIUS_SERVER_DEV_ROOT_EMAIL` and `MOBIUS_SERVER_DEV_ROOT_PASSWORD` to sync a development administrator on startup.
- **`make dev-web`** starts only the React web dashboard (`apps/web`) on `http://localhost:5173/web/`. By default Vite proxies `/api` and `/editor` to `http://localhost:8080` (`MOBIUS_WEB_API_PROXY_TARGET`). Set `MOBIUS_WEB_API_BASE_URL` to talk to a remote API server directly.
- **`make dev-compose`** starts the API server and sandbox runner with Docker Compose Watch. Compose reads the root `.env` and stores SQLite in a named volume. See [infra/README.md](../infra/README.md).
- **`make dev-mobile`** starts Expo Metro for `apps/mobile`. Set `MOBIUS_MOBILE_API_URL` in `.env` (use `10.0.2.2` for the Android emulator or a reachable LAN IP for a physical device) and restart Expo after changing it. Metro passes `MOBIUS_MOBILE_*` variables to the app under Expo's `EXPO_PUBLIC_` prefix.
- **`make docs`** generates the API reference from `packages/api/openapi.yaml` and starts the Docusaurus site (`apps/website`).

Run `make help` for all Make targets, or use Turborepo directly via `pnpm run <task>` (`build`, `dev`, `lint`, `typecheck`, `test`, `fmt`, `fmt:check`, `generate`, `clean`).

## Adding or changing an endpoint

1. Implement the business logic in the feature module under `apps/server/internal/modules/`, such as `apps/server/internal/modules/project/`.
2. In the module's `httpapi/` package (such as `apps/server/internal/modules/project/httpapi/`), add request and response types and write a typed handler mounted with `httpkit.Register`. Mount a new module's routes in `apps/server/internal/restapi/router.go`, and add any new dependencies to `Services` in `apps/server/internal/restapi/services.go`. The `httpkit.Operation` value holds the operation ID, tag, summary, description and responses. Struct tags such as `doc`, `maxLength`, `pattern` and `example` document fields; give request fields an `example`. The server enforces the tags of query parameters, except `pattern`. Handlers enforce patterns and the limits of body fields. Add Go tests alongside the code, and update the matching guide in `apps/website/docs/api/`.
3. Run `make generate` (or `pnpm run generate`) to export [`packages/api/openapi.yaml`](../packages/api/openapi.yaml) and regenerate `@mobius/api` types (`packages/api/src/generated.ts`).
4. Expose new operations in `packages/api/src/endpoints/` and consume them from `apps/web` or `apps/mobile`.
5. Run `make generate-check`. Every generated output must be tracked by Git for drift checking.

## Verification

| Change | From the repository root |
| --- | --- |
| Full repository | `make check` |
| API server | `make server-check && make test && make vuln` |
| API integration tests | `make test-integration` |
| Embedded web dashboard | `make build-release`, or `make backend-image` for the container |
| Shared API client & web dashboard | `pnpm --filter @mobius/api fmt:check && pnpm --filter @mobius/api lint && pnpm --filter @mobius/api typecheck && pnpm --filter @mobius/web... build` |
| Mobile app | `pnpm --filter @mobius/mobile fmt:check && pnpm --filter @mobius/mobile lint && pnpm --filter @mobius/mobile typecheck && pnpm --filter @mobius/mobile test` |
| Docs & marketing site | `make docs-build` |
| Formatting, lint & typecheck across all workspaces | `pnpm run fmt:check && pnpm run lint && pnpm run typecheck` |
| Bundled harness versions | `make harness-catalog` |

## Commits and CI

Write commit subjects as [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/), such as `fix(mobile): keep the queue order after a refresh`. Release Please reads them to choose the next version and write changelogs. `pnpm install` installs the Lefthook `commit-msg` hook automatically (or run `make hooks`); it executes [`scripts/check-commits.sh`](../scripts/check-commits.sh). Run `bash scripts/check-commits.sh origin/main HEAD` to check an entire branch.

Pull requests run slim, high-frequency checks in [`.github/workflows/pr.yml`](../.github/workflows/pr.yml): Conventional Commit validation (`scripts/check-commits.sh`) plus changed-area static checks, generated-file drift checks, Go unit and integration tests (`apps/server/tests/integration`), mobile tests, and docs builds via [`scripts/changed-areas.sh`](../scripts/changed-areas.sh). Same-repo PRs run in a single job on the Dokploy self-hosted runner (`[self-hosted, linux, mobius]`, bounded for 2 vCPU / 2 GB RAM), while external fork PRs run on GitHub-hosted `ubuntu-24.04`. Run [`.github/workflows/runner-test.yml`](../.github/workflows/runner-test.yml) manually to verify the self-hosted runner host prerequisites before routing jobs to it.

[`.github/workflows/ci.yml`](../.github/workflows/ci.yml) runs the full suite (including web and mobile production bundles and `expo-doctor`) on every push to `main` (and manually via `workflow_dispatch`), skipping untouched areas. **Release beta** requires the final **CI passed** job on `main`. Docker, release, and `main` x64 jobs run on Sengi's `sengi-basic-2-ubuntu-2404` runner (override with the `RUNNER_X64` repository variable), and arm64 image builds run on `ubuntu-24.04-arm`.

Security automation runs on GitHub-hosted `ubuntu-24.04` runners: [`.github/workflows/dependency-review.yml`](../.github/workflows/dependency-review.yml) checks pull requests for newly introduced vulnerable dependencies, [`.github/workflows/security.yml`](../.github/workflows/security.yml) runs `govulncheck` (`make vuln`) and Trivy container image scans (uploading SARIF to GitHub Code Scanning), [`.github/workflows/sandbox-base.yml`](../.github/workflows/sandbox-base.yml) scans newly published sandbox images with Trivy, and [`.github/dependabot.yml`](../.github/dependabot.yml) opens weekly grouped dependency updates for Go, pnpm/npm, Docker, and GitHub Actions. See [`SECURITY.md`](../SECURITY.md) for supported versions and vulnerability reporting.
