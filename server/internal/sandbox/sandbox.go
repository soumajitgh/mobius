package sandbox

import "context"

// Sandbox manages the lifecycle of isolated workspaces. Lifecycle methods take
// the full ID returned by Create. Stop and Remove succeed if that ID is absent.
type Sandbox interface {
	Create(ctx context.Context, config Config) (Info, error)
	Start(ctx context.Context, id string) error
	Stop(ctx context.Context, id string) error
	Inspect(ctx context.Context, id string) (Info, error)
	Remove(ctx context.Context, id string) error
}
