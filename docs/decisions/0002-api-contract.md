# Share one public API contract

The Go operations and models in `apps/server/internal/modules/*/httpapi` (assembled in `apps/server/internal/restapi` via `apps/server/internal/httpkit`) define the public API. [Huma](https://huma.rocks) reads requests with them and describes them as OpenAPI. `make generate` exports that description to `packages/api/openapi.yaml`, which the TypeScript types and the API reference use. The file stays in Git so that reviews show contract changes, and a test fails when it does not match the routes. OpenAPI cannot describe WebSockets, so their frames are schemas listed under `x-websockets`.

SystemEvent accepts future types. SystemStartedEvent specifies the known version 1 payload, with examples. Clients skip unknown types and versions. Keep the private runner protocol in the Go runtime tree.
