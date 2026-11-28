# Working in Mobius

- Keep one Go module in `server/` and one npm package in `mobile/`. Use the component boundaries in [Architecture](docs/architecture.md).
- Use the root `Makefile` as the developer interface. Run `make setup` for locked dependencies and `make check` for verification. Test behavior changes at their component entry points. Document unavailable checks.
- Change API shape in `api/openapi.yaml` and run `make generate`. Keep both generated bindings and dependency lockfiles tracked. Generated bindings are machine-owned.
- Keep local environments, credentials, build outputs and generated native projects out of Git. Treat `EXPO_PUBLIC_*` values as public. See [Development](docs/development.md).
- Keep this bootstrap scoped to liveness, mobile connectivity, tooling and local infrastructure. Defer product features, database integration, deployment, publishing, signing, app registration and licensing decisions.
