//go:build integration

package docker

import (
	"context"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/tests/testutil"
	"github.com/stretchr/testify/require"
)

func TestDockerVolumePersistence(t *testing.T) {
	f := dockerFixture(t)
	spec := f.NewSpec(t)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	first := createDockerSandbox(t, f, spec, true)
	workspaceToken, sessionToken := uuid.NewString(), uuid.NewString()
	writeVolumeMarkers(t, f, first.ExternalID, workspaceToken, sessionToken)
	require.NoError(t, f.Provider.Stop(ctx, spec.ID))
	require.NoError(t, f.Provider.Start(ctx, spec.ID))
	requireVolumeMarkers(t, f, first.ExternalID, workspaceToken, sessionToken)
	require.NoError(t, f.Provider.Destroy(ctx, spec.ID))
	requireDockerVolumes(t, f, spec.Storage)

	replacement := spec
	replacement.ID = "replacement-" + spec.ID
	replacement.Generation++
	second := createDockerSandbox(t, f, replacement, true)
	require.NotEqual(t, first.ExternalID, second.ExternalID)
	requireVolumeMarkers(t, f, second.ExternalID, workspaceToken, sessionToken)

	require.NoError(t, f.Provider.Destroy(ctx, replacement.ID))
	requireDockerInventory(t, f)
	requireDockerVolumes(t, f, spec.Storage)
}

func TestDockerMissingVolume(t *testing.T) {
	for _, role := range []string{workspaceRole, sessionRole} {
		t.Run(role, func(t *testing.T) {
			f := dockerFixture(t)
			spec := f.NewSpec(t)
			ref := spec.Storage.WorkspaceRef
			if role == sessionRole {
				ref = spec.Storage.SessionStateRef
			}
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			_, err := f.Engine.VolumeRemove(ctx, ref, client.VolumeRemoveOptions{})
			require.NoError(t, err)
			_, err = f.Provider.Create(ctx, spec)
			require.ErrorIs(t, err, sandbox.ErrNotFound)
			_, err = f.Engine.VolumeInspect(ctx, ref, client.VolumeInspectOptions{})
			require.True(t, errdefs.IsNotFound(err), "missing volume was recreated: %v", err)
			requireDockerInventory(t, f)
		})
	}
}

func writeVolumeMarkers(t *testing.T, f *testutil.DockerFixture, id, workspaceToken, sessionToken string) {
	t.Helper()
	runDocker(t, f, id, "sh", "-ec", `
		test "$(id -u)" = 10001
		umask 077
		printf '%s' "$1" > /workspace/persistence-marker
		printf '%s' "$2" > /home/mobius/persistence-marker
	`, "write-test-markers", workspaceToken, sessionToken)
}

func requireVolumeMarkers(t *testing.T, f *testutil.DockerFixture, id, workspaceToken, sessionToken string) {
	t.Helper()
	require.Equal(t, workspaceToken, runDocker(t, f, id, "cat", "/workspace/persistence-marker"))
	require.Equal(t, sessionToken, runDocker(t, f, id, "cat", "/home/mobius/persistence-marker"))
}

func requireDockerVolumes(t *testing.T, f *testutil.DockerFixture, storage sandbox.StorageConfig) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for _, ref := range []string{storage.WorkspaceRef, storage.SessionStateRef} {
		result, err := f.Engine.VolumeInspect(ctx, ref, client.VolumeInspectOptions{})
		require.NoError(t, err)
		require.Equal(t, ref, result.Volume.Name)
		require.Equal(t, f.DeploymentID, result.Volume.Labels[labelDeployment])
	}
}
