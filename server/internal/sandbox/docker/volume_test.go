package docker

import (
	"context"
	"errors"
	"testing"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestDockerRejectsManagedMountMismatch(t *testing.T) {
	p, _, spec := providerFixture(t)
	p.cfg.ManagedStorageRoot = "/srv/mobius"
	spec.WorkspaceID = uuid.NewString()
	spec.SessionID = uuid.NewString()
	spec.Storage = sandbox.StorageConfig{
		Mode: sandbox.ManagedDirectories, WorkspaceRef: spec.WorkspaceID, SessionStateRef: spec.SessionID,
	}
	want, err := p.managedMounts(spec)
	require.NoError(t, err)
	item := container.InspectResponse{HostConfig: &container.HostConfig{Mounts: want}}
	for _, entry := range want {
		item.Mounts = append(item.Mounts, container.MountPoint{
			Type: mount.TypeBind, Source: entry.Source, Destination: entry.Target, RW: true, Propagation: mount.PropagationRPrivate,
		})
	}
	require.NoError(t, checkManagedMounts(item, want))
	item.Mounts[1].Source = "/srv/mobius/sessions/" + uuid.NewString()
	require.ErrorIs(t, checkManagedMounts(item, want), sandbox.ErrPolicyViolation)
	spec.Storage.SessionStateRef = "../db"
	_, err = p.managedMounts(spec)
	require.ErrorIs(t, err, sandbox.ErrInvalidSpec)
}

func managedVolume(p *Provider, spec sandbox.SandboxSpec, name string) volume.Volume {
	labels := map[string]string{
		labelManaged: "true", labelDeployment: p.cfg.DeploymentID,
		labelWorkspace: spec.WorkspaceID, labelStorageRole: workspaceRole,
	}
	if name == spec.Storage.SessionStateRef {
		labels[labelStorageRole] = sessionRole
		labels[labelSession] = spec.SessionID
	}
	return volume.Volume{Name: name, Driver: "local", Scope: "local", Labels: labels}
}

func TestDockerStorageMountMapping(t *testing.T) {
	p, _, spec := providerFixture(t)
	require.Equal(t, []mount.Mount{
		{Type: mount.TypeVolume, Source: spec.Storage.WorkspaceRef, Target: "/workspace", VolumeOptions: &mount.VolumeOptions{NoCopy: true}},
		{Type: mount.TypeVolume, Source: spec.Storage.SessionStateRef, Target: "/home/mobius", VolumeOptions: &mount.VolumeOptions{NoCopy: true}},
	}, storageMounts(spec.Storage))

	item := inspectedContainer(p.createOptions(spec, spec.Image, nil, container.Resources{}))
	item.Mounts[0], item.Mounts[1] = item.Mounts[1], item.Mounts[0]
	got, err := attachedStorage(item)
	require.NoError(t, err)
	require.Equal(t, spec.Storage, got)
}

func TestDockerCreateRejectsStorageRefsBeforeCallingEngine(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*sandbox.StorageConfig)
	}{
		{"missing workspace", func(s *sandbox.StorageConfig) { s.WorkspaceRef = "" }},
		{"missing session", func(s *sandbox.StorageConfig) { s.SessionStateRef = "" }},
		{"host path", func(s *sandbox.StorageConfig) { s.WorkspaceRef = "/host/data" }},
		{"Docker socket", func(s *sandbox.StorageConfig) { s.SessionStateRef = "/var/run/docker.sock" }},
		{"same volume for both roles", func(s *sandbox.StorageConfig) { s.SessionStateRef = s.WorkspaceRef }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _, spec := providerFixture(t)
			tc.change(&spec.Storage)
			_, err := p.Create(t.Context(), spec)
			require.ErrorIs(t, err, sandbox.ErrInvalidSpec)
		})
	}
}

func TestDockerCreateRejectsMissingVolumes(t *testing.T) {
	for _, missingRole := range []string{workspaceRole, sessionRole} {
		t.Run(missingRole, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			engine.inspect = func(_ context.Context, id string) (client.ContainerInspectResult, error) {
				require.Equal(t, p.containerName(spec.ID), id)
				return client.ContainerInspectResult{}, errdefs.ErrNotFound
			}
			var seen []string
			engine.volume = func(_ context.Context, name string) (client.VolumeInspectResult, error) {
				seen = append(seen, name)
				current := managedVolume(p, spec, name)
				if current.Labels[labelStorageRole] == missingRole {
					return client.VolumeInspectResult{}, errdefs.ErrNotFound
				}
				return client.VolumeInspectResult{Volume: current}, nil
			}
			_, err := p.Create(t.Context(), spec)
			require.ErrorIs(t, err, sandbox.ErrNotFound)
			want := []string{spec.Storage.WorkspaceRef}
			if missingRole == sessionRole {
				want = append(want, spec.Storage.SessionStateRef)
			}
			require.Equal(t, want, seen)
			// The fake permits inspection only. Volume creation is outside the provider's client interface.
		})
	}
}

func TestDockerRejectsForeignOrUnsafeVolumes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*volume.Volume)
	}{
		{"unexpected name", func(v *volume.Volume) { v.Name = "other-volume" }},
		{"unexpected driver", func(v *volume.Volume) { v.Driver = "other-driver" }},
		{"nonlocal scope", func(v *volume.Volume) { v.Scope = "global" }},
		{"driver options", func(v *volume.Volume) { v.Options = map[string]string{"device": "/host/data"} }},
		{"unmanaged", func(v *volume.Volume) { delete(v.Labels, labelManaged) }},
		{"foreign deployment", func(v *volume.Volume) { v.Labels[labelDeployment] = "other-deployment" }},
		{"wrong role", func(v *volume.Volume) { v.Labels[labelStorageRole] = workspaceRole }},
		{"foreign workspace", func(v *volume.Volume) { v.Labels[labelWorkspace] = "other-workspace" }},
		{"foreign session", func(v *volume.Volume) { v.Labels[labelSession] = "other-session" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			engine.volume = func(_ context.Context, name string) (client.VolumeInspectResult, error) {
				v := managedVolume(p, spec, name)
				if name == spec.Storage.SessionStateRef {
					tc.change(&v)
				}
				return client.VolumeInspectResult{Volume: v}, nil
			}
			require.ErrorIs(t, p.checkVolumes(t.Context(), spec), sandbox.ErrPolicyViolation)
		})
	}

	p, engine, spec := providerFixture(t)
	outage := errors.New("engine unavailable")
	engine.volume = func(context.Context, string) (client.VolumeInspectResult, error) {
		return client.VolumeInspectResult{}, outage
	}
	err := p.checkVolumes(t.Context(), spec)
	require.ErrorIs(t, err, sandbox.ErrUnavailable)
	require.ErrorIs(t, err, outage)
}

func TestDockerRejectsUnexpectedAttachedStorage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*container.InspectResponse)
	}{
		{"missing mount", func(item *container.InspectResponse) { item.Mounts = item.Mounts[:1] }},
		{"bind mount", func(item *container.InspectResponse) { item.Mounts[0].Type = mount.TypeBind }},
		{"unexpected driver", func(item *container.InspectResponse) { item.Mounts[0].Driver = "other" }},
		{"read-only", func(item *container.InspectResponse) { item.Mounts[0].RW = false }},
		{"unnamed volume", func(item *container.InspectResponse) { item.Mounts[0].Name = "" }},
		{"repeated destination", func(item *container.InspectResponse) { item.Mounts[1].Destination = item.Mounts[0].Destination }},
		{"wrong destination", func(item *container.InspectResponse) { item.Mounts[0].Destination = "/other" }},
		{"shared volume", func(item *container.InspectResponse) { item.Mounts[1].Name = item.Mounts[0].Name }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _, spec := providerFixture(t)
			item := inspectedContainer(p.createOptions(spec, spec.Image, nil, container.Resources{}))
			tc.change(&item)
			_, err := attachedStorage(item)
			require.ErrorIs(t, err, sandbox.ErrPolicyViolation)
		})
	}
}
