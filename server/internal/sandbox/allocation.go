package sandbox

import (
	"time"

	"github.com/google/uuid"
)

type AllocationStatus string

const (
	Reserved     AllocationStatus = "reserved"
	Provisioning AllocationStatus = "provisioning"
	Active       AllocationStatus = "active"
	Releasing    AllocationStatus = "releasing"
	Released     AllocationStatus = "released"
)

type ProfileSnapshot struct {
	Version          int
	ID               string
	Image            string
	Resources        ResourceLimits
	Network          NetworkPolicy
	StorageMode      StorageMode
	DeploymentID     string
	Platform         string
	Nofile           int64
	StopGrace        time.Duration
	CredentialSource string
}

type Allocation struct {
	ID              uuid.UUID
	SessionID       uuid.UUID
	WorkspaceID     uuid.UUID
	Generation      int64
	SandboxProvider string
	ProfileSnapshot ProfileSnapshot `gorm:"serializer:json"`
	Status          AllocationStatus
	ExternalID      *string
	RuntimeState    *RuntimeState
	CreatedAt       time.Time
	UpdatedAt       time.Time
	ReleasedAt      *time.Time
}

func (a Allocation) Spec() SandboxSpec {
	return SandboxSpec{
		ID: a.ID.String(), WorkspaceID: a.WorkspaceID.String(), SessionID: a.SessionID.String(), Generation: a.Generation,
		Image: a.ProfileSnapshot.Image, Resources: a.ProfileSnapshot.Resources, Network: a.ProfileSnapshot.Network,
		Storage: StorageConfig{
			Mode: a.ProfileSnapshot.StorageMode, WorkspaceRef: a.WorkspaceID.String(), SessionStateRef: a.SessionID.String(),
		},
	}
}
