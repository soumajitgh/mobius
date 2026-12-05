package docker

import (
	"context"
	"fmt"
	"path"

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

func (p *Provider) mounts(ctx context.Context, spec sandbox.SandboxSpec) ([]mount.Mount, error) {
	if spec.Storage.Mode == sandbox.ManagedDirectories {
		return p.managedMounts(spec)
	}
	if err := p.checkVolumes(ctx, spec); err != nil {
		return nil, err
	}
	return storageMounts(spec.Storage), nil
}

func (p *Provider) managedMounts(spec sandbox.SandboxSpec) ([]mount.Mount, error) {
	if p.cfg.ManagedStorageRoot == "" || !spec.HasManagedStorage() {
		return nil, fmt.Errorf("%w: Docker managed storage root or resource identities are invalid", sandbox.ErrInvalidSpec)
	}
	return []mount.Mount{
		{Type: mount.TypeBind, Source: path.Join(p.cfg.ManagedStorageRoot, "workspaces", spec.WorkspaceID),
			Target: workspacePath, BindOptions: &mount.BindOptions{Propagation: mount.PropagationRPrivate, NonRecursive: true}},
		{Type: mount.TypeBind, Source: path.Join(p.cfg.ManagedStorageRoot, "sessions", spec.SessionID),
			Target: sessionPath, BindOptions: &mount.BindOptions{Propagation: mount.PropagationRPrivate, NonRecursive: true}},
	}, nil
}

func (p *Provider) checkStartStorage(ctx context.Context, item container.InspectResponse) error {
	labels := item.Config.Labels
	spec := sandbox.SandboxSpec{WorkspaceID: labels[labelWorkspace], SessionID: labels[labelSession]}
	if labels[labelStorage] == string(sandbox.ManagedDirectories) {
		spec.Storage = sandbox.StorageConfig{Mode: sandbox.ManagedDirectories, WorkspaceRef: spec.WorkspaceID, SessionStateRef: spec.SessionID}
	} else {
		storage, err := attachedStorage(item)
		if err != nil {
			return err
		}
		spec.Storage = storage
	}
	return p.checkStorage(ctx, item, spec)
}

func (p *Provider) checkStorage(ctx context.Context, item container.InspectResponse, spec sandbox.SandboxSpec) error {
	if item.Config.Labels[labelStorage] != string(spec.Storage.Mode) {
		return fmt.Errorf("%w: Docker storage mode differs", sandbox.ErrConflict)
	}
	if spec.Storage.Mode == sandbox.ManagedDirectories {
		want, err := p.managedMounts(spec)
		if err != nil {
			return err
		}
		return checkManagedMounts(item, want)
	}
	storage, err := attachedStorage(item)
	if err != nil {
		return err
	}
	if storage != spec.Storage {
		return fmt.Errorf("%w: Docker container storage differs", sandbox.ErrConflict)
	}
	return p.checkVolumes(ctx, spec)
}

func checkManagedMounts(item container.InspectResponse, want []mount.Mount) error {
	if item.HostConfig == nil || len(item.HostConfig.Mounts) != len(want) || len(item.Mounts) != len(want) {
		return fmt.Errorf("%w: Docker container has unexpected managed mounts", sandbox.ErrPolicyViolation)
	}
	for _, expected := range want {
		var configured, attached bool
		for _, actual := range item.HostConfig.Mounts {
			configured = configured || (actual.Target == expected.Target && actual.Type == mount.TypeBind &&
				actual.Source == expected.Source && !actual.ReadOnly && actual.BindOptions != nil &&
				*actual.BindOptions == *expected.BindOptions)
		}
		for _, actual := range item.Mounts {
			attached = attached || (actual.Destination == expected.Target && actual.Type == mount.TypeBind &&
				actual.Source == expected.Source && actual.RW && actual.Propagation == mount.PropagationRPrivate)
		}
		if !configured || !attached {
			return fmt.Errorf("%w: Docker mount at %s differs from its assignment", sandbox.ErrPolicyViolation, expected.Target)
		}
	}
	return nil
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
