# Development

Follow the [quick start](../README.md#quick-start) for prerequisites and local configuration. For an existing development database, read the [conversion guide](../server/migrations/README.md#pre-launch-databases) before starting the new binary.

## Adding an endpoint

1. Describe the operation and its responses in [the contract](../contract/openapi.yaml). Update the corresponding public guide in `website/docs/api`.
2. Implement the operation in the owning server module. Map requests and responses in the transport. Add tests beside the Go code.
3. Run `make generate`. Use the resulting typed client in a mobile endpoint factory and expose the behavior from the owning feature.
4. Run `make generate-check` and `make architecture-check`. New generated output paths must be tracked for the generation check.

## Verification

| Change | From the repository root |
| --- | --- |
| Server | `make test` |
| Identity and SQLite | `make test-integration` |
| Android and iOS | `make -C mobile typecheck lint build`, then test on a device |
| Mobile behavior | `cd mobile && node --test tests/*.test.mjs` |
| Dashboard | `make generate && make test` |
| Documentation | `make docs-build` |
| Repository | `make check` |
| Docker integration | `make test-sandbox` and `make test-browser` on a development Docker host |

## Commits and CI

Write commit subjects as [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/), such as `fix(mobile): keep the queue order after a refresh`. Release Please reads them to choose the next version and write the changelog, and merge commits keep every commit of a pull request on `main`. `make setup` installs the Lefthook commit message hook, pinned in `tools/go.mod`; run `make hooks` to install it alone. The hook runs [`scripts/check-commits.sh`](../scripts/check-commits.sh), and CI runs the same check on each pull request.

[`ci.yml`](../.github/workflows/ci.yml) runs the checks of `make check` on pull requests and on `main`. It skips the server, mobile or documentation jobs when a change touches none of their files, as listed in [`changed-areas.sh`](../scripts/changed-areas.sh); a change to the contract, the Makefile or `.nvmrc` runs all of them. Rulesets require only its final **CI passed** job. x64 jobs run on Sengi's smallest runner, `sengi-basic-2-ubuntu-2404` (2 vCPU, 8 GB), and arm64 image builds run on GitHub's `ubuntu-24.04-arm`, because [Sengi](https://sengi.run) has no arm64 runners. To move x64 jobs to GitHub-hosted runners, set the repository variable `RUNNER_X64`, for example to `ubuntu-24.04`.

The Android emulator can reach a host server at `10.0.2.2`. Use a reachable private origin in `mobile/.env` and restart Expo after changing it. Keep private credentials out of Expo public variables.
