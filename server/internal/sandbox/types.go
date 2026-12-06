package sandbox

import "time"

type Config struct {
	Name  string
	Image string
	// WorkspacePath is an existing directory, absolute or relative to the workspace root.
	WorkspacePath string
	Env           map[string]string
	// Zero CPU and memory limits select the provider defaults.
	CPUs        float64
	MemoryBytes int64
}

type Info struct {
	ID        string
	Name      string
	Image     string
	Status    Status
	CreatedAt time.Time
}

type Status string

const (
	StatusCreated Status = "created"
	StatusRunning Status = "running"
	StatusStopped Status = "stopped"
	StatusFailed  Status = "failed"
	StatusUnknown Status = "unknown"
)
