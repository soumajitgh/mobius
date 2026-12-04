package docker

import (
	"context"
	"fmt"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

const (
	workspacePath    = "/workspace"
	sessionPath      = "/home/mobius"
	labelStorageRole = "mobius.storage.role"
	workspaceRole    = "workspace"
	sessionRole      = "session-state"
)

func storageMounts(storage sandbox.StorageConfig) []mount.Mount {
	return []mount.Mount{
		{Type: mount.TypeVolume, Source: storage.WorkspaceRef, Target: workspacePath, VolumeOptions: &mount.VolumeOptions{NoCopy: true}},
		{Type: mount.TypeVolume, Source: storage.SessionStateRef, Target: sessionPath, VolumeOptions: &mount.VolumeOptions{NoCopy: true}},
	}
}

func (p *Provider) checkVolumes(ctx context.Context, spec sandbox.SandboxSpec) error {
	for _, ref := range []struct {
		name, role string
	}{
		{spec.Storage.WorkspaceRef, workspaceRole},
		{spec.Storage.SessionStateRef, sessionRole},
	} {
		result, err := p.engine.VolumeInspect(ctx, ref.name, client.VolumeInspectOptions{})
		if err != nil {
			return engineError(ctx, "inspect "+ref.role+" volume", err)
		}
		v := result.Volume
		if v.Name != ref.name || v.Driver != "local" || v.Scope != "local" || len(v.Options) != 0 ||
			v.Labels[labelManaged] != "true" || v.Labels[labelDeployment] != p.cfg.DeploymentID ||
			v.Labels[labelStorageRole] != ref.role || v.Labels[labelWorkspace] != spec.WorkspaceID ||
			(ref.role == sessionRole && v.Labels[labelSession] != spec.SessionID) {
			return fmt.Errorf("%w: Docker %s volume ownership or driver settings differ", sandbox.ErrPolicyViolation, ref.role)
		}
	}
	return nil
}

func attachedStorage(item container.InspectResponse) (sandbox.StorageConfig, error) {
	if len(item.Mounts) != 2 {
		return sandbox.StorageConfig{}, fmt.Errorf("%w: Docker container has unexpected mounts", sandbox.ErrPolicyViolation)
	}
	var storage sandbox.StorageConfig
	for _, mounted := range item.Mounts {
		if mounted.Type != mount.TypeVolume || mounted.Driver != "local" || !mounted.RW || mounted.Name == "" {
			return sandbox.StorageConfig{}, fmt.Errorf("%w: Docker container has an unexpected mount", sandbox.ErrPolicyViolation)
		}
		switch mounted.Destination {
		case workspacePath:
			storage.WorkspaceRef = mounted.Name
		case sessionPath:
			storage.SessionStateRef = mounted.Name
		}
	}
	if storage.WorkspaceRef == "" || storage.SessionStateRef == "" || storage.WorkspaceRef == storage.SessionStateRef {
		return sandbox.StorageConfig{}, fmt.Errorf("%w: Docker container is missing assigned mounts", sandbox.ErrPolicyViolation)
	}
	return storage, nil
}
