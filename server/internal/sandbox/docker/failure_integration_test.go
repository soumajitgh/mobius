//go:build integration

package docker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

var errResponseLost = errors.New("test transport lost response")

// The wrapper delegates to the real Engine except at the selected fault.
type faultEngine struct {
	engineClient
	create  func(context.Context, client.ContainerCreateOptions) (client.ContainerCreateResult, error)
	inspect func(context.Context, string, client.ContainerInspectOptions) (client.ContainerInspectResult, error)
	start   func(context.Context, string, client.ContainerStartOptions) (client.ContainerStartResult, error)
	remove  func(context.Context, string, client.ContainerRemoveOptions) (client.ContainerRemoveResult, error)
}

func (e faultEngine) ContainerCreate(ctx context.Context, opts client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
	if e.create != nil {
		return e.create(ctx, opts)
	}
	return e.engineClient.ContainerCreate(ctx, opts)
}

func (e faultEngine) ContainerInspect(ctx context.Context, id string, opts client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	if e.inspect != nil {
		return e.inspect(ctx, id, opts)
	}
	return e.engineClient.ContainerInspect(ctx, id, opts)
}

func (e faultEngine) ContainerStart(ctx context.Context, id string, opts client.ContainerStartOptions) (client.ContainerStartResult, error) {
	if e.start != nil {
		return e.start(ctx, id, opts)
	}
	return e.engineClient.ContainerStart(ctx, id, opts)
}

func (e faultEngine) ContainerRemove(ctx context.Context, id string, opts client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	if e.remove != nil {
		return e.remove(ctx, id, opts)
	}
	return e.engineClient.ContainerRemove(ctx, id, opts)
}

func TestDockerFailureRecovery(t *testing.T) {
	t.Run("unreachable Engine", func(t *testing.T) {
		f := dockerFixture(t)
		cfg := f.Config
		// Keep the absent socket below the Unix address length limit on macOS.
		dir, err := os.MkdirTemp("/tmp", "mobius-docker-")
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, os.Remove(dir)) })
		cfg.Host = "unix://" + filepath.Join(dir, "no-engine.sock")
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		p, err := New(ctx, cfg)
		require.ErrorIs(t, err, sandbox.ErrUnavailable)
		require.Nil(t, p)
		engine, err := client.New(client.WithHost(cfg.Host))
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, engine.Close()) })
		disconnected := *f.Provider.(*Provider)
		disconnected.engine = engine
		require.ErrorIs(t, disconnected.Destroy(ctx, "still-unknown"), sandbox.ErrUnavailable)
	})

	t.Run("missing image", func(t *testing.T) {
		f := dockerFixture(t)
		spec := f.NewSpec(t)
		cfg := f.Config
		cfg.Image = "mobius-sandbox-missing:" + f.DeploymentID
		spec.Image = cfg.Image
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		p, err := New(ctx, cfg)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, p.Close()) })
		_, err = p.Create(ctx, spec)
		require.ErrorIs(t, err, sandbox.ErrNotFound)
		requireDockerInventory(t, f)
		requireDockerVolumes(t, f, spec.Storage)
	})

	t.Run("ambiguous create is recovered by retry", func(t *testing.T) {
		f := dockerFixture(t)
		spec := f.NewSpec(t)
		p := *f.Provider.(*Provider)
		var createdID string
		p.engine = faultEngine{engineClient: f.Engine, create: func(ctx context.Context, opts client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
			result, err := f.Engine.ContainerCreate(ctx, opts)
			require.NoError(t, err)
			require.Empty(t, createdID, "a retry must reuse the existing container")
			createdID = result.ID
			return client.ContainerCreateResult{}, errResponseLost
		}}
		_, err := p.Create(t.Context(), spec)
		require.ErrorIs(t, err, sandbox.ErrUnavailable)
		require.ErrorIs(t, err, errResponseLost)
		require.NotEmpty(t, createdID)
		requireDockerInventory(t, f, createdID)
		retry, err := p.Create(t.Context(), spec)
		require.NoError(t, err)
		require.Equal(t, createdID, retry.ExternalID)
		requireDockerInventory(t, f, createdID)
		require.NoError(t, p.Destroy(t.Context(), spec.ID))
		requireDockerInventory(t, f)
		requireDockerVolumes(t, f, spec.Storage)
	})

	t.Run("confirmed bad create is cleaned up", func(t *testing.T) {
		f := dockerFixture(t)
		spec := f.NewSpec(t)
		p := *f.Provider.(*Provider)
		var createdID string
		p.engine = faultEngine{
			engineClient: f.Engine,
			create: func(ctx context.Context, opts client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
				result, err := f.Engine.ContainerCreate(ctx, opts)
				createdID = result.ID
				return result, err
			},
			inspect: func(ctx context.Context, ref string, opts client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
				result, err := f.Engine.ContainerInspect(ctx, ref, opts)
				if err == nil && ref == createdID {
					// Change the reply only, leaving the actual container unprivileged.
					result.Container.HostConfig.Privileged = true
				}
				return result, err
			},
		}
		_, err := p.Create(t.Context(), spec)
		require.ErrorIs(t, err, sandbox.ErrPolicyViolation)
		require.NotEmpty(t, createdID)
		requireDockerInventory(t, f)
		requireDockerVolumes(t, f, spec.Storage)
	})

	t.Run("failed start leaves runtime inspectable", func(t *testing.T) {
		f := dockerFixture(t)
		spec := f.NewSpec(t)
		runtime := createDockerSandbox(t, f, spec, false)
		p := *f.Provider.(*Provider)
		p.engine = faultEngine{engineClient: f.Engine, start: func(_ context.Context, id string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
			require.Equal(t, runtime.ExternalID, id)
			return client.ContainerStartResult{}, errdefs.ErrFailedPrecondition
		}}
		require.ErrorIs(t, p.Start(t.Context(), spec.ID), sandbox.ErrInvalidState)
		status, err := p.Inspect(t.Context(), spec.ID)
		require.NoError(t, err)
		require.Equal(t, sandbox.StateCreated, status.State)
		require.NoError(t, p.Destroy(t.Context(), spec.ID))
		requireDockerInventory(t, f)
		requireDockerVolumes(t, f, spec.Storage)
	})

	t.Run("unexpected exit and external removal", func(t *testing.T) {
		f := dockerFixture(t)
		spec := f.NewSpec(t)
		runtime := createDockerSandbox(t, f, spec, true)
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		_, err := f.Engine.ContainerKill(ctx, runtime.ExternalID, client.ContainerKillOptions{Signal: "SIGKILL"})
		require.NoError(t, err)
		require.NotZero(t, f.Wait(t, ctx, runtime.ExternalID))
		stopped, err := f.Provider.Inspect(ctx, spec.ID)
		require.NoError(t, err)
		require.Equal(t, sandbox.StateStopped, stopped.State)
		_, err = f.Engine.ContainerRemove(ctx, runtime.ExternalID, client.ContainerRemoveOptions{})
		require.NoError(t, err)
		_, err = f.Provider.Inspect(ctx, spec.ID)
		require.ErrorIs(t, err, sandbox.ErrNotFound)
		require.NoError(t, f.Provider.Destroy(ctx, spec.ID))
		requireDockerInventory(t, f)
		requireDockerVolumes(t, f, spec.Storage)
	})

	for _, lostResponse := range []bool{false, true} {
		name := "partial destroy resumes at removal"
		if lostResponse {
			name = "ambiguous destroy confirms absence"
		}
		t.Run(name, func(t *testing.T) {
			f := dockerFixture(t)
			spec := f.NewSpec(t)
			runtime := createDockerSandbox(t, f, spec, true)
			p := *f.Provider.(*Provider)
			var attempts int
			p.engine = faultEngine{engineClient: f.Engine, remove: func(ctx context.Context, id string, opts client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
				require.Equal(t, runtime.ExternalID, id)
				require.False(t, opts.RemoveVolumes)
				attempts++
				if attempts == 1 {
					if lostResponse {
						_, err := f.Engine.ContainerRemove(ctx, id, opts)
						require.NoError(t, err)
					}
					return client.ContainerRemoveResult{}, errResponseLost
				}
				require.False(t, lostResponse, "confirmed absence needs no second remove")
				return f.Engine.ContainerRemove(ctx, id, opts)
			}}
			require.ErrorIs(t, p.Destroy(t.Context(), spec.ID), errResponseLost)
			if lostResponse {
				requireDockerInventory(t, f)
			} else {
				require.Equal(t, container.StateExited, inspectDocker(t, f, runtime.ExternalID).State.Status)
			}
			require.NoError(t, p.Destroy(t.Context(), spec.ID))
			require.NoError(t, p.Destroy(t.Context(), spec.ID))
			requireDockerInventory(t, f)
			requireDockerVolumes(t, f, spec.Storage)
		})
	}

	t.Run("lookup deadline", func(t *testing.T) {
		f := dockerFixture(t)
		spec := f.NewSpec(t)
		p := *f.Provider.(*Provider)
		p.engine = faultEngine{engineClient: f.Engine, inspect: func(ctx context.Context, _ string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
			<-ctx.Done()
			return client.ContainerInspectResult{}, ctx.Err()
		}}
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		_, err := p.Create(ctx, spec)
		require.ErrorIs(t, err, context.DeadlineExceeded)
		requireDockerInventory(t, f)
	})
}

func TestDockerProviderReinitialization(t *testing.T) {
	f := dockerFixture(t)
	spec := f.NewSpec(t)
	runtime := createDockerSandbox(t, f, spec, true)
	workspaceToken, sessionToken := uuid.NewString(), uuid.NewString()
	writeVolumeMarkers(t, f, runtime.ExternalID, workspaceToken, sessionToken)
	require.NoError(t, f.Provider.(*Provider).Close())
	require.Equal(t, container.StateRunning, inspectDocker(t, f, runtime.ExternalID).State.Status)
	requireDockerVolumes(t, f, spec.Storage)

	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	second, err := New(ctx, f.Config)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, second.Close()) })
	list, err := second.List(ctx)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, runtime.ExternalID, list[0].ExternalID)
	status, err := second.Inspect(ctx, spec.ID)
	require.NoError(t, err)
	require.Equal(t, sandbox.StateRunning, status.State)
	require.Equal(t, runtime.ExternalID, status.ExternalID)
	require.NoError(t, second.Stop(ctx, spec.ID))
	require.NoError(t, second.Destroy(ctx, spec.ID))
	_, err = second.Inspect(ctx, spec.ID)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	requireDockerVolumes(t, f, spec.Storage)

	replacement := spec
	replacement.ID = "replacement-" + spec.ID
	replacement.Generation++
	recovered, err := second.Create(ctx, replacement)
	require.NoError(t, err)
	require.NoError(t, second.Start(ctx, replacement.ID))
	requireVolumeMarkers(t, f, recovered.ExternalID, workspaceToken, sessionToken)
	require.NoError(t, second.Destroy(ctx, replacement.ID))
	requireDockerInventory(t, f)
	requireDockerVolumes(t, f, spec.Storage)
}
