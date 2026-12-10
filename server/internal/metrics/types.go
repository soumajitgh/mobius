// Package metrics samples host and sandbox resource usage and keeps a
// multi-resolution history of it for the monitoring dashboard. It depends on
// small source interfaces only; adapters for Docker live with the sandbox code.
package metrics

import (
	"context"
	"time"
)

// Host is one host sample. Percentages are shares of all cores, 0–100.
type Host struct {
	// Source names the machine the numbers describe, such as "macOS host".
	Source string
	CPU    float64
	User   float64
	System float64
	// Other is interrupt handling and hypervisor steal time.
	Other float64
	Cores []float64

	MemTotal uint64
	// MemUsed excludes reclaimable cache: Total minus Available.
	MemUsed   uint64
	MemCache  uint64
	SwapTotal uint64
	SwapUsed  uint64

	Load1, Load5, Load15 float64

	// Disk describes the file system that holds the Mobius data directory.
	DiskTotal uint64
	DiskUsed  uint64
}

// Sandbox is one sample of a running session sandbox.
type Sandbox struct {
	ProjectID   string
	SessionID   string
	ContainerID string
	// Status is Docker's human-readable state, such as "Up 3 hours".
	Status string
	// Warm is false for a container's first sample, before rates exist.
	Warm bool
	// CPU is the share of the sandbox CPU limit in use, 0–100.
	CPU      float64
	Cores    float64
	CPULimit float64
	MemUsed  uint64
	MemLimit uint64
	PIDs     uint64
	PIDLimit uint64
	// Rates in bytes per second.
	NetRx, NetTx, DiskRead, DiskWrite float64
}

// Snapshot is the most recent collection pass.
type Snapshot struct {
	At time.Time
	// Host is nil until the host has been sampled twice or when it is unreadable.
	Host      *Host
	Sandboxes []Sandbox
	// DockerErr reports that the container engine could not be queried.
	DockerErr bool
}

// Runtime is a running sandbox container.
type Runtime struct {
	ProjectID   string
	SessionID   string
	ContainerID string
	Status      string
}

// Counters are cumulative container counters from one stats read.
type Counters struct {
	Read       time.Time
	CPUNanos   uint64
	OnlineCPUs uint32
	MemUsed    uint64
	MemLimit   uint64
	PIDs       uint64
	PIDLimit   uint64
	NetRx      uint64
	NetTx      uint64
	DiskRead   uint64
	DiskWrite  uint64
}

// Containers lists running sandboxes and reads their counters.
type Containers interface {
	Running(context.Context) ([]Runtime, error)
	Stats(ctx context.Context, containerID string) (Counters, error)
}

// Event marks a session's sandbox starting or stopping.
type Event struct {
	At        time.Time
	SessionID string
	Kind      string
}

const (
	EventStarted = "started"
	EventStopped = "stopped"
)
