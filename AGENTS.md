# Working in Mobius

- Keep one Go module in `server/`, one Expo npm package in `mobile/`, and a separate npm package in `server/internal/admin/` for the dashboard assets. See [Architecture](docs/architecture.md).
- `app` wires dependencies. `httpserver` mounts HTTP adapters. `api` and `admin` read shared `system` status. `system` publishes to `event`, and `realtime` consumes it. Keep Chi, templ, REST DTOs and mobile types out of the core.
- Use the root Makefile. Run `make setup` for locked dependencies and `make check` for verification. Document unavailable checks.
- Keep the VitePress site and its locked npm package in `docs/`. Follow the [documentation-writer skill](.agents/skills/documentation-writer/SKILL.md) when editing the site. Use `make docs` to preview changes as you edit.
- Edit `api/openapi.yaml` for REST and `api/events/event.schema.json` for the event contract. Use `make generate` to update checked-in Go and TypeScript bindings, templ Go, CSS and the local HTMX distribution. Keep lockfiles and distribution notices tracked. Treat generated artifacts as machine-owned. Run `make generate-check` before any build that regenerates them.
- Keep local environments, credentials, build outputs and generated native projects out of Git. Treat `EXPO_PUBLIC_*` as public. See [Development](docs/development.md).
- Keep this phase to boilerplate and a generic status/connectivity demo. Never execute arbitrary shell commands inside the control-plane process. Product workflows, agents, execution, auth, persistence, deployments and release decisions require separate scope.
