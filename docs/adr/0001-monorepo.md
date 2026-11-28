# ADR 0001 — Component-based monorepo

**Status:** Accepted

Mobius keeps `server/` and `mobile/` as top-level components, following the component-oriented layout used by Ente. `api/` holds the HTTP contract. Each component uses its native dependency manager and build tooling. Root GNU Make coordinates shared developer workflows.

An `apps/` layout with a workspace orchestrator would support larger collections of JavaScript packages and build graphs. Today there is one npm package and one independent Go module, so direct component commands cover the build graph. Separate repositories would offer independent access and release controls but make atomic API and client changes more involved.

A shared repository keeps API changes, both generated bindings and supporting tests in one review. It requires both toolchains for cross-component checks. Component-specific builds still have narrow inputs and separate dependency caches.

[Ente repository](https://github.com/ente/ente)
