package sandbox

import "context"

// Provider manages infrastructure for one Mobius deployment. It marks managed
// resources with the configured deployment ID, managed flag, sandbox ID,
// workspace ID, session ID, and generation. It verifies deployment ownership and
// sandbox identity before changes and scopes reads to managed runtimes.
//
// Implementations enforce non-root execution and deny privileged execution,
// arbitrary host mounts, and access to host control interfaces. They attach
// only the assigned managed storage, use the approved image, apply all resource
// limits and the requested network policy, and keep application secrets out of
// the runtime. They return ErrUnsupported when an isolation requirement cannot
// be enforced.
//
// Implementations must support concurrent calls, honor context cancellation,
// and translate infrastructure errors to this package's errors. Use ErrNotFound
// for confirmed absence and ErrUnavailable for a backend outage. Operation IDs
// always refer to SandboxSpec.ID. External IDs are opaque to callers.
type Provider interface {
	// Name returns the provider's stable registry name.
	Name() string

	// Create provisions a runtime without starting it. Concurrent or repeated
	// calls with the same ID and matching spec return the existing runtime.
	// A conflicting identity or spec returns ErrConflict.
	Create(ctx context.Context, spec SandboxSpec) (*Runtime, error)
	// Start succeeds if the runtime is already running.
	Start(ctx context.Context, id string) error
	// Stop succeeds if the runtime is already stopped and preserves its storage.
	Stop(ctx context.Context, id string) error
	// Destroy removes compute and succeeds if the managed runtime is confirmed
	// absent. It preserves attached persistent storage.
	Destroy(ctx context.Context, id string) error

	// Inspect returns the current state and, when verified, a private endpoint.
	Inspect(ctx context.Context, id string) (*Runtime, error)
	List(ctx context.Context) ([]Runtime, error)
}
