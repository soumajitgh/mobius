# Development

Follow the [quick start](../README.md#quick-start) for prerequisites and a first run. For an existing development database, read the [conversion guide](../apps/server/migrations/README.md#pre-launch-databases) before starting the new binary.

## Local setup

`make dev-backend` runs the Go API server on the host with Air hot reload. It stores SQLite under `.mobius/` in the checkout unless you set `MOBIUS_DATA_DIR` to another absolute path. With `APP_ENV=development`, optionally set `MOBIUS_DEV_ROOT_EMAIL` and `MOBIUS_DEV_ROOT_PASSWORD` to sync the root administrator into the database on startup.

`make dev-web` runs the React web dashboard (`apps/web`) with Vite, proxying `/api` and `/editor` to the local API server.

`make dev-compose` starts the API server and sandbox runner with Compose Watch, which rebuilds them when their inputs change. Compose reads the root `.env` and keeps the SQLite database in a named volume. [Compose development and storage](../infra/README.md)

Set `EXPO_PUBLIC_API_URL` in `apps/mobile/.env` and run `make dev-mobile` in a second terminal. Use `make help` for targets, `make build-backend` for `apps/server/bin/mobius`, `make build-web` for `apps/web/dist`, and `make backend-image` for the local container build. Server configuration, HTTPS and administration are in [Self-hosting](self-hosting.md).

The Docusaurus site in `apps/docs/` generates the API reference from `packages/api/openapi.yaml` on every build. Run `make docs` to work on it locally, and `make docs-build` to check the static site before pushing.

## Adding an endpoint

1. Describe the operation and its responses in [the contract](../packages/api/openapi.yaml). Update the corresponding public guide in `apps/docs/docs/api`.
2. Implement the operation in the owning server module. Map requests and responses in the transport. Add tests beside the Go code.
3. Run `make generate` (or `pnpm run generate`). Use the resulting typed client in `packages/api` or a mobile endpoint factory and expose the behavior from the owning feature.
4. Run `make generate-check` and `make architecture-check`. New generated output paths must be tracked for the generation check.

## Verification

| Change | From the repository root |
| --- | --- |
| Server | `make server-check && make test` |
| Identity and SQLite | `make test-integration` and `make vuln` |
| Web dashboard and API client | `pnpm --filter @mobius/api fmt:check lint typecheck build && pnpm --filter @mobius/web fmt:check lint typecheck build` |
| Android and iOS | `pnpm --filter @mobius/mobile typecheck && pnpm --filter @mobius/mobile lint && make build-mobile`, then test on a device |
| Mobile behavior | `pnpm --filter @mobius/mobile test` |
| Documentation | `make docs-build` |
| Repository | `make check` |
| Bundled harness versions | `make harness-catalog`, then `make test-sandbox` |
| Docker integration | `make test-sandbox` and `make test-browser` on a development Docker host |

## Commits and CI

Write commit subjects as [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/), such as `fix(mobile): keep the queue order after a refresh`. Release Please reads them to choose the next version and write the changelog, and merge commits keep every commit of a pull request on `main`. `pnpm install` (and `make setup`) installs the Lefthook commit message hook automatically; run `make hooks` to install it alone. The hook runs [`scripts/check-commits.sh`](../scripts/check-commits.sh); run `bash scripts/check-commits.sh origin/main HEAD` to check a whole branch.

Pull requests run no CI, to save compute, so run `make check` or the narrower command for your change before you merge. [`ci.yml`](../.github/workflows/ci.yml) runs the checks of `make check` on each push to `main`, and by hand from the Actions tab on any branch. It skips the server, mobile or documentation jobs when a change touches none of their files, as listed in [`changed-areas.sh`](../scripts/changed-areas.sh); a change to the contract, the Makefile or `.nvmrc` runs all of them. **Release beta** requires its final **CI passed** job on `main`. x64 jobs run on Sengi's smallest runner, `sengi-basic-2-ubuntu-2404` (2 vCPU, 8 GB), and arm64 image builds run on GitHub's `ubuntu-24.04-arm`, because [Sengi](https://sengi.run) has no arm64 runners. To move x64 jobs to GitHub-hosted runners, set the repository variable `RUNNER_X64`, for example to `ubuntu-24.04`.

The Android emulator can reach a host server at `10.0.2.2`. Use a reachable private origin in `apps/mobile/.env` and restart Expo after changing it. Keep private credentials out of Expo public variables.
