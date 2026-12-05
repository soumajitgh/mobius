package sandbox

import "time"

// SandboxSpec describes a sandbox to create. The caller assigns a fresh ID for
// each generation and keeps that ID and specification when retrying creation.
type SandboxSpec struct {
	ID          string
	WorkspaceID string
	SessionID   string
	Generation  int64

	Image     string
	Resources ResourceLimits
	Storage   StorageConfig
	Network   NetworkPolicy
}

type ResourceLimits struct {
	CPUMillicores int64
	MemoryBytes   int64
	PIDsLimit     int64
}

// StorageConfig identifies existing persistent storage assigned to the sandbox.
// Both references are opaque names that providers resolve to managed storage.
type StorageConfig struct {
	WorkspaceRef    string
	SessionStateRef string
	// Empty selects the original named-volume contract.
	Mode StorageMode `json:",omitempty"`
}

type StorageMode string

const ManagedDirectories StorageMode = "managed-directories"

type NetworkPolicy string

const (
	// NetworkDisabled denies external network access.
	NetworkDisabled NetworkPolicy = "disabled"
	// NetworkPrivate permits the private control-plane connection to a Runner.
	NetworkPrivate NetworkPolicy = "private"
	// NetworkRestricted permits private connectivity and controlled external access.
	NetworkRestricted NetworkPolicy = "restricted"
)

type RuntimeState string

const (
	StateCreated RuntimeState = "created"
	StateRunning RuntimeState = "running"
	StateStopped RuntimeState = "stopped"
	StateUnknown RuntimeState = "unknown"
)

// Runtime reports provider-observed infrastructure state.
type Runtime struct {
	ID         string
	ExternalID string
	Provider   string
	State      RuntimeState
	Endpoint   string // Empty when a private endpoint cannot be verified.
	CreatedAt  time.Time
	StartedAt  *time.Time
}
