//go:build integration

package docker

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestDockerSecurity(t *testing.T) {
	secret := uuid.NewString()
	t.Setenv("MOBIUS_INTEGRATION_TEST_SECRET", secret)
	t.Setenv("MOBIUS_SECRET_TOKEN", secret)
	f := dockerFixture(t)
	own, other := f.NewSpec(t), f.NewSpec(t)
	first := createDockerSandbox(t, f, own, true)
	second := createDockerSandbox(t, f, other, true)
	writeVolumeMarkers(t, f, second.ExternalID, uuid.NewString(), uuid.NewString())

	item := inspectDocker(t, f, first.ExternalID)
	require.NoError(t, checkIsolation(item))
	require.False(t, item.HostConfig.Privileged)
	require.False(t, item.HostConfig.AutoRemove)
	require.True(t, item.HostConfig.RestartPolicy.IsNone())
	require.Equal(t, []string{"ALL"}, item.HostConfig.CapDrop)
	require.Empty(t, item.HostConfig.CapAdd)
	require.Contains(t, item.HostConfig.SecurityOpt, "no-new-privileges=true")
	require.NotNil(t, item.HostConfig.Init)
	require.True(t, *item.HostConfig.Init)
	require.False(t, item.HostConfig.PidMode.IsHost())
	require.False(t, item.HostConfig.IpcMode.IsHost())
	require.False(t, item.HostConfig.NetworkMode.IsHost())
	require.Empty(t, item.HostConfig.Devices)
	require.Empty(t, item.HostConfig.DeviceRequests)
	require.Empty(t, item.HostConfig.Binds)
	require.Empty(t, item.HostConfig.VolumesFrom)
	storage, err := attachedStorage(item)
	require.NoError(t, err)
	require.Equal(t, own.Storage, storage)
	for _, env := range item.Config.Env {
		require.NotContains(t, env, "MOBIUS_INTEGRATION_TEST_SECRET")
		require.NotContains(t, env, "MOBIUS_SECRET_TOKEN")
		require.NotContains(t, env, secret)
	}

	runDocker(t, f, first.ExternalID, "sh", "-ec", `
		test "$(id -u)" = 10001
		test "$(id -g)" = 10001
		test "$(pwd)" = /workspace
		test "$HOME" = /home/mobius
		grep -Eq '^CapEff:[[:space:]]+0+$' /proc/self/status
		grep -Eq '^NoNewPrivs:[[:space:]]+1$' /proc/self/status
		test "$(cat /proc/1/comm)" = docker-init
		test ! -e /run/docker.sock
		test ! -e /var/run/docker.sock
		test ! -e /workspace/persistence-marker
		test ! -e /home/mobius/persistence-marker
		test -z "${MOBIUS_INTEGRATION_TEST_SECRET+x}"
		test -z "${MOBIUS_SECRET_TOKEN+x}"
		touch /workspace/own-marker /home/mobius/own-marker
	`)
	runDocker(t, f, second.ExternalID, "sh", "-ec", `
		test ! -e /workspace/own-marker
		test ! -e /home/mobius/own-marker
	`)
}

func TestDockerOwnership(t *testing.T) {
	a, b := dockerFixture(t), dockerFixture(t)
	specA, specB := a.NewSpec(t), b.NewSpec(t)
	own := createDockerSandbox(t, a, specA, true)
	foreign := createDockerSandbox(t, b, specB, true)
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	list, err := a.Provider.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, own.ExternalID, list[0].ExternalID)
	require.NoError(t, a.Provider.Destroy(ctx, specB.ID))
	require.Equal(t, container.StateRunning, inspectDocker(t, b, foreign.ExternalID).State.Status)

	network, err := b.Engine.NetworkCreate(ctx, b.DeploymentID+"-bridge", client.NetworkCreateOptions{
		Driver: "bridge", Internal: true, Labels: b.Labels(),
	})
	require.NoError(t, err)
	foreignVolume := specA
	foreignVolume.ID = "foreign-volume-" + specA.ID
	foreignVolume.Storage = specB.Storage
	_, err = a.Provider.Create(ctx, foreignVolume)
	require.ErrorIs(t, err, sandbox.ErrPolicyViolation)
	requireDockerVolumes(t, b, specB.Storage)

	provider := a.Provider.(*Provider)
	foreignSpec := specB
	foreignSpec.ID = "foreign-" + specA.ID
	foreignLabels := b.Provider.(*Provider).labels(foreignSpec, "fixture")
	for _, tc := range []struct {
		id     string
		labels map[string]string
	}{
		{id: foreignSpec.ID, labels: foreignLabels},
		{id: "unmanaged-" + specA.ID, labels: a.Labels()},
	} {
		collider, err := b.Engine.ContainerCreate(ctx, client.ContainerCreateOptions{
			Name: provider.containerName(tc.id), Platform: &b.Platform,
			Config:     &container.Config{Image: b.Image, Labels: tc.labels},
			HostConfig: &container.HostConfig{NetworkMode: "none"},
		})
		require.NoError(t, err)
		conflict := specA
		conflict.ID = tc.id
		after := func() {
			t.Helper()
			item := inspectDocker(t, b, collider.ID)
			require.Equal(t, collider.ID, item.ID)
			require.Equal(t, container.StateCreated, item.State.Status)
			for key, want := range tc.labels {
				require.Equal(t, want, item.Config.Labels[key])
			}
		}
		_, err = a.Provider.Create(ctx, conflict)
		require.ErrorIs(t, err, sandbox.ErrConflict)
		after()
		_, err = a.Provider.Inspect(ctx, tc.id)
		require.ErrorIs(t, err, sandbox.ErrPolicyViolation)
		after()
		require.ErrorIs(t, a.Provider.Start(ctx, tc.id), sandbox.ErrPolicyViolation)
		after()
		require.ErrorIs(t, a.Provider.Stop(ctx, tc.id), sandbox.ErrPolicyViolation)
		after()
		require.ErrorIs(t, a.Provider.Destroy(ctx, tc.id), sandbox.ErrPolicyViolation)
		after()
	}
	list, err = a.Provider.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, own.ExternalID, list[0].ExternalID)
	result, err := b.Engine.NetworkInspect(ctx, network.ID, client.NetworkInspectOptions{})
	require.NoError(t, err)
	require.Equal(t, b.DeploymentID, result.Network.Labels[labelDeployment])
}
