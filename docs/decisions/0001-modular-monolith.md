# Keep one Go module

The REST API, editor proxy and background tasks share session state and transactions. Keep them in one process and compose their dependencies in `internal/app`. Give each feature one folder in `apps/server/internal` for its logic, and keep all HTTP handlers in `internal/restapi`. A new transport can reuse a feature through a consumer-defined interface. Move code into a separate Go package when it can own its state or operate on explicit inputs.
