//go:build integration

package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestDockerSecurityManagedStorage(t *testing.T) {
	callerName := os.Getenv("MOBIUS_RUNNER_TEST_CALLER")
	if callerName == "" && runtime.GOOS != "linux" {
		t.Skip("run via make test-sandbox-security for a caller on the private Docker network")
	}
	fixture := dockerFixture(t)
	provider := fixture.Provider.(*Provider)
	caller := &runnerTestCaller{Provider: provider, engine: fixture.Engine, name: callerName}
	registry := new(sandbox.Registry)
	require.NoError(t, registry.Register(caller))
	service, err := sandbox.NewService(registry, fixture.Config.Policy(), 30*time.Second, nil)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()

	workspace := uuid.NewString()
	makeSpec := func() sandbox.SandboxSpec {
		id := uuid.NewString()
		return sandbox.SandboxSpec{
			ID: uuid.NewString(), WorkspaceID: workspace, SessionID: id, Generation: 1,
			Image: fixture.Image, Network: sandbox.NetworkPrivate,
			Storage: sandbox.StorageConfig{Mode: sandbox.ManagedDirectories, WorkspaceRef: workspace, SessionStateRef: id},
		}
	}
	first, second, unwritable := makeSpec(), makeSpec(), makeSpec()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, spec := range []sandbox.SandboxSpec{first, second, unwritable} {
			require.NoError(t, caller.disconnect(ctx, spec.ID))
		}
	})

	// The fixture helper sees /managed. The Runner binds the same storage
	// through the daemon's path, outside Docker's own data root.
	base := os.Getenv("MOBIUS_SANDBOX_TEST_STORAGE")
	if base == "" {
		base, err = filepath.EvalSymlinks(t.TempDir())
		require.NoError(t, err)
	}
	provider.cfg.ManagedStorageRoot = path.Join(base, fixture.DeploymentID)
	storage := path.Join("/managed", fixture.DeploymentID)
	runInit := func(ctx context.Context, command ...string) {
		t.Helper()
		init, err := fixture.Engine.ContainerCreate(ctx, client.ContainerCreateOptions{
			Name: fixture.DeploymentID + "-bind-init", Platform: &fixture.Platform,
			Config: &container.Config{Image: fixture.Image, User: "0:0", Labels: fixture.Labels(), Cmd: command},
			HostConfig: &container.HostConfig{
				NetworkMode: "none",
				Mounts:      []mount.Mount{{Type: mount.TypeBind, Source: base, Target: "/managed"}},
			},
		})
		require.NoError(t, err)
		_, err = fixture.Engine.ContainerStart(ctx, init.ID, client.ContainerStartOptions{})
		require.NoError(t, err)
		require.Zero(t, fixture.Wait(t, ctx, init.ID))
		_, err = fixture.Engine.ContainerRemove(ctx, init.ID, client.ContainerRemoveOptions{})
		require.NoError(t, err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		runInit(ctx, "rm", "-rf", "--", storage)
	})
	runInit(ctx, "install", "-d", "-o", "10001", "-g", "10001", "-m", "0770",
		path.Join(storage, "workspaces", workspace), path.Join(storage, "sessions", first.SessionID),
		path.Join(storage, "sessions", second.SessionID))

	// The daemon refuses to create a missing leaf. Once it exists, the
	// authenticated Runner reports if its actual operating-system user can write.
	_, err = service.Provision(ctx, provider.Name(), unwritable)
	require.ErrorIs(t, err, sandbox.ErrInvalidSpec)
	runInit(ctx, "install", "-d", "-m", "0555", path.Join(storage, "sessions", unwritable.SessionID))
	_, err = service.Provision(ctx, provider.Name(), unwritable)
	require.ErrorContains(t, err, "Runner cannot write its workspace or session mount")

	firstBox, err := service.Provision(ctx, provider.Name(), first)
	var detail dockerError
	if errors.As(err, &detail) {
		t.Logf("Docker rejected the test configuration: %v", detail.cause)
	}
	require.NoError(t, err)
	require.Equal(t, sandbox.StateRunning, firstBox.State)
	writeMarker := func(target string) {
		t.Helper()
		var archive bytes.Buffer
		w := tar.NewWriter(&archive)
		require.NoError(t, w.WriteHeader(&tar.Header{Name: "marker", Size: 1, Mode: 0o644}))
		_, err := io.WriteString(w, "x")
		require.NoError(t, err)
		require.NoError(t, w.Close())
		_, err = fixture.Engine.CopyToContainer(ctx, firstBox.ExternalID, client.CopyToContainerOptions{DestinationPath: target, Content: &archive})
		require.NoError(t, err)
	}
	writeMarker(workspacePath)
	writeMarker(sessionPath)
	require.NoError(t, caller.DestroyRunner(ctx, first, firstBox))

	secondBox, err := service.Provision(ctx, provider.Name(), second)
	require.NoError(t, err)
	item := inspectDocker(t, fixture, secondBox.ExternalID)
	require.Len(t, item.Mounts, 2)
	sources := make(map[string]string, len(item.Mounts))
	for _, mounted := range item.Mounts {
		require.Equal(t, mount.TypeBind, mounted.Type)
		require.True(t, mounted.RW)
		sources[mounted.Destination] = mounted.Source
	}
	require.Equal(t, map[string]string{
		"/workspace":   path.Join(provider.cfg.ManagedStorageRoot, "workspaces", second.WorkspaceID),
		"/home/mobius": path.Join(provider.cfg.ManagedStorageRoot, "sessions", second.SessionID),
	}, sources)
	file, err := fixture.Engine.CopyFromContainer(ctx, secondBox.ExternalID, client.CopyFromContainerOptions{SourcePath: workspacePath + "/marker"})
	require.NoError(t, err)
	require.NoError(t, file.Content.Close())
	_, err = fixture.Engine.CopyFromContainer(ctx, secondBox.ExternalID, client.CopyFromContainerOptions{SourcePath: sessionPath + "/marker"})
	require.True(t, errdefs.IsNotFound(err), "expected the other session's state to be absent, got %v", err)
	require.NoError(t, caller.DestroyRunner(ctx, second, secondBox))

	first.ID = uuid.NewString()
	first.Generation++
	replacement, err := service.Provision(ctx, provider.Name(), first)
	require.NoError(t, err)
	file, err = fixture.Engine.CopyFromContainer(ctx, replacement.ExternalID, client.CopyFromContainerOptions{SourcePath: sessionPath + "/marker"})
	require.NoError(t, err)
	require.NoError(t, file.Content.Close())
	require.NoError(t, caller.DestroyRunner(ctx, first, replacement))
}
