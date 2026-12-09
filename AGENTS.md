# Working in Mobius

- Keep one Go module in `server/`, one Expo npm package in `mobile/`, and a separate npm package in `server/internal/web/` for the dashboard assets. See [Architecture](docs/docs/development/architecture.md).
- `app` wires dependencies. `httpserver` mounts HTTP adapters. `api` and `admin` read shared `system` status. `system` publishes to `event`, and `realtime` consumes it. Keep Chi, templ, REST DTOs and mobile types out of the core.
- Use the root Makefile. Run `make setup` for locked dependencies and `make check` for verification. Document unavailable checks.
- Keep the Docusaurus site and its locked npm package in `docs/`, with doc pages in `docs/docs/` (served under `/docs`), the landing page in `docs/src/pages/`, and the sidebar in `docs/sidebars.ts`. Keep its theme aligned with the web dashboard palette and type. Use `make docs` to preview changes as you edit.
- Edit `api/openapi.yaml` for REST and `api/events/event.schema.json` for the event contract. Use `make generate` to update checked-in Go and TypeScript bindings, templ Go, CSS and the local HTMX distribution. Keep lockfiles and distribution notices tracked. Treat generated artifacts as machine-owned. Run `make generate-check` before any build that regenerates them.
- Keep local environments, credentials, build outputs and generated native projects out of Git. Treat `EXPO_PUBLIC_*` as public. See [Development](docs/docs/development/setup.md).
- Keep this phase to boilerplate and a generic status/connectivity demo. Never execute arbitrary shell commands inside the control-plane process. Product workflows, agents, execution, auth, persistence, deployments and release decisions require separate scope.
