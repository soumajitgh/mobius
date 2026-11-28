# Architecture

## Components

- `api/` owns the OpenAPI 3.0.3 document. API shape changes originate here. Pinned generators produce Go models and Chi registration code in `server/` and TypeScript types in `mobile/`.
- `server/` is one Go module. The command reads process configuration, constructs a structured logger and Chi router, and delegates the HTTP lifecycle to `internal/app`. `internal/httpapi` implements the generated interface and owns HTTP middleware.
- `mobile/` is one Expo Router app. `src/app` owns routes, `src/core` owns shared configuration and the typed fetch client, and `src/features/health` owns the home screen and status behavior.
- `infra/` documents the optional development PostgreSQL service defined in root `compose.yaml`. The API starts independently of the database.

## Request flow

Expo Router opens the home screen, which validates the configured API origin and makes a timed request through the shared client. Chi dispatches `GET /healthz` through the generated registration to the liveness handler. The screen renders the result and can retry a failed request. The handler responds with JSON `{"status":"ok"}` and reports HTTP process liveness. Reserve `/api/v1/` for future business endpoints.

Each component builds independently against checked-in bindings. Run `make generate-check` to verify that both bindings match the contract. As features arrive, put server feature code under `internal/modules/<feature>/` and mobile feature code under `src/features/<feature>/`. Introduce shared infrastructure only when code needs it.

The Go module path is `github.com/soumajitgh/mobius/server`.
