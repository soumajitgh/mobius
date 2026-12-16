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

The Android emulator can reach a host server at `10.0.2.2`. Use a reachable private origin in `mobile/.env` and restart Expo after changing it. Keep private credentials out of Expo public variables.
