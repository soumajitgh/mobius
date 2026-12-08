// Package sandbox manages the infrastructure owned by a Mobius project.
package sandbox

import (
	"context"
	"time"
)

type Sandbox struct {
	Stage            string
	ProfileID        string
	RepositoryCommit string
	LastError        string
	ValidationJSON   string
	ProvisionedAt    string
	RepairAttempts   int
	ID               string
	ProjectID        string
	BaseImageID      string
	ImageID          string
	ImageTag         string
	ContainerID      string
	Status           SandboxStatus
	Health           SandboxHealth
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Building reports whether the record shows a build in progress, which may
// belong to another process such as the CLI.
func (s Sandbox) Building() bool { return activeStage(s.Stage) }

type SandboxStatus string

const (
	Pending      SandboxStatus = "pending"
	Provisioning SandboxStatus = "provisioning"
	Ready        SandboxStatus = "ready"
	Running      SandboxStatus = "running"
	Stopped      SandboxStatus = "stopped"
	Failed       SandboxStatus = "failed"
)

type SandboxHealth string

const (
	Unknown   SandboxHealth = "unknown"
	Healthy   SandboxHealth = "healthy"
	Unhealthy SandboxHealth = "unhealthy"
)

type Manager interface {
	Initialize(ctx context.Context, projectID string) (*Sandbox, error)
	Get(ctx context.Context, projectID string) (*Sandbox, error)
	EnsureRunning(ctx context.Context, projectID string) error
	Stop(ctx context.Context, projectID string) error
	Restart(ctx context.Context, projectID string) error
	Remove(ctx context.Context, projectID string) error
	HealthCheck(ctx context.Context, projectID string) error
}
