# Share one public API contract

The Go bindings, TypeScript bindings and API reference use `packages/api/openapi.yaml`. SystemEvent accepts future types. SystemStartedEvent specifies the known version 1 payload and example. Clients skip unknown types and versions. Keep the private runner protocol in the Go runtime tree.
