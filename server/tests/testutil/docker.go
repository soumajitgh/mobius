//go:build integration

package testutil

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const dockerDeploymentLabel = "mobius.deployment.id"

type DockerFixture struct {
	Provider        sandbox.Provider
	DeploymentID    string
	Image           string
	WorkspaceRef    string
	SessionStateRef string
	Config          config.DockerSandbox
	Engine          *client.Client
	Platform        ocispec.Platform
}

// NewDockerFixture owns a unique deployment on the selected local Engine. The
// Mobius image is shared and must have been prepared by make build-sandbox.
func NewDockerFixture[P interface {
	sandbox.Provider
	Close() error
}](t *testing.T, open func(context.Context, config.DockerSandbox) (P, error)) *DockerFixture {
	t.Helper()
	id := "mobius-it-" + uuid.NewString()
	settings := map[string]string{"MOBIUS_SANDBOX_DEPLOYMENT_ID": id}
	for _, key := range []string{"MOBIUS_DOCKER_HOST", "MOBIUS_SANDBOX_IMAGE", "MOBIUS_SANDBOX_PLATFORM"} {
		if value := os.Getenv(key); value != "" {
			settings[key] = value
		}
	}
	cfg, err := config.LoadDockerSandbox(func(key string) (string, bool) {
		value, ok := settings[key]
		return value, ok
	})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	provider, err := open(ctx, cfg)
	require.NoError(t, err, "cannot initialize Docker provider on %s", cfg.Host)
	t.Cleanup(func() { assert.NoError(t, provider.Close()) })

	engine, err := client.New(client.WithHost(cfg.Host))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, engine.Close()) })
	platform := ocispec.Platform{OS: "linux", Architecture: strings.TrimPrefix(cfg.Platform, "linux/")}
	_, err = engine.ImageInspect(ctx, cfg.Image, client.ImageInspectWithPlatform(&platform))
	require.NoError(t, err, "prepare %s for %s with make build-sandbox", cfg.Image, cfg.Platform)
	f := &DockerFixture{Provider: provider, DeploymentID: id, Image: cfg.Image, Config: cfg, Engine: engine, Platform: platform}
	t.Cleanup(func() { f.cleanup(t) })
	return f
}

func (f *DockerFixture) Labels() map[string]string {
	return map[string]string{dockerDeploymentLabel: f.DeploymentID, "mobius.test.fixture": "true"}
}

func (f *DockerFixture) NewSpec(t *testing.T) sandbox.SandboxSpec {
	t.Helper()
	id := uuid.NewString()
	prefix := f.DeploymentID + "-" + id
	spec := sandbox.SandboxSpec{
		ID: id, WorkspaceID: "workspace-" + id, SessionID: "session-" + id,
		Generation: 1, Image: f.Image, Network: sandbox.NetworkDisabled,
		Storage: sandbox.StorageConfig{WorkspaceRef: prefix + "-workspace", SessionStateRef: prefix + "-session"},
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for _, entry := range []struct{ name, role string }{
		{spec.Storage.WorkspaceRef, "workspace"}, {spec.Storage.SessionStateRef, "session-state"},
	} {
		labels := f.Labels()
		labels["mobius.managed"] = "true"
		labels["mobius.workspace.id"] = spec.WorkspaceID
		labels["mobius.session.id"] = spec.SessionID
		labels["mobius.storage.role"] = entry.role
		_, err := f.Engine.VolumeCreate(ctx, client.VolumeCreateOptions{Name: entry.name, Driver: "local", Labels: labels})
		require.NoError(t, err)
	}

	// The storage provisioner owns volume initialization. Only this temporary
	// helper runs as root, with access limited to the two test volumes.
	init, err := f.Engine.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: prefix + "-volume-init", Platform: &f.Platform,
		Config: &container.Config{
			Image: f.Image, User: "0:0", Cmd: []string{"chown", "10001:10001", "/workspace", "/home/mobius"},
			Labels: f.Labels(),
		},
		HostConfig: &container.HostConfig{
			NetworkMode: "none", CapDrop: []string{"ALL"}, CapAdd: []string{"CHOWN"},
			SecurityOpt: []string{"no-new-privileges=true"},
			Mounts: []mount.Mount{
				{Type: mount.TypeVolume, Source: spec.Storage.WorkspaceRef, Target: "/workspace", VolumeOptions: &mount.VolumeOptions{NoCopy: true}},
				{Type: mount.TypeVolume, Source: spec.Storage.SessionStateRef, Target: "/home/mobius", VolumeOptions: &mount.VolumeOptions{NoCopy: true}},
			},
		},
	})
	require.NoError(t, err)
	_, err = f.Engine.ContainerStart(ctx, init.ID, client.ContainerStartOptions{})
	require.NoError(t, err)
	require.Zero(t, f.Wait(t, ctx, init.ID), "volume initialization exit status")
	_, err = f.Engine.ContainerRemove(ctx, init.ID, client.ContainerRemoveOptions{})
	require.NoError(t, err)
	if f.WorkspaceRef == "" {
		f.WorkspaceRef, f.SessionStateRef = spec.Storage.WorkspaceRef, spec.Storage.SessionStateRef
	}
	return spec
}

func (f *DockerFixture) Wait(t *testing.T, ctx context.Context, id string) int64 {
	t.Helper()
	wait := f.Engine.ContainerWait(ctx, id, client.ContainerWaitOptions{})
	select {
	case err := <-wait.Error:
		t.Fatalf("wait for container %s: %v", id, err)
	case status := <-wait.Result:
		require.Nil(t, status.Error)
		return status.StatusCode
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	return -1
}

func (f *DockerFixture) cleanup(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	filter := make(client.Filters).Add("label", dockerDeploymentLabel+"="+f.DeploymentID)
	containerOpts := client.ContainerListOptions{All: true, Filters: filter}
	networkOpts := client.NetworkListOptions{Filters: filter}
	volumeOpts := client.VolumeListOptions{Filters: filter}

	boxes, err := f.Engine.ContainerList(ctx, containerOpts)
	if assert.NoError(t, err, "list test-owned containers for cleanup") {
		for _, box := range boxes.Items {
			if assert.Equal(t, f.DeploymentID, box.Labels[dockerDeploymentLabel]) {
				_, err := f.Engine.ContainerRemove(ctx, box.ID, client.ContainerRemoveOptions{Force: true})
				assert.NoError(t, absentOK(err), "remove test-owned container %s", box.ID)
			}
		}
	}
	networks, err := f.Engine.NetworkList(ctx, networkOpts)
	if assert.NoError(t, err, "list test-owned networks for cleanup") {
		for _, network := range networks.Items {
			if assert.Equal(t, f.DeploymentID, network.Labels[dockerDeploymentLabel]) {
				_, err := f.Engine.NetworkRemove(ctx, network.ID, client.NetworkRemoveOptions{})
				assert.NoError(t, absentOK(err), "remove test-owned network %s", network.ID)
			}
		}
	}
	volumes, err := f.Engine.VolumeList(ctx, volumeOpts)
	if assert.NoError(t, err, "list test-owned volumes for cleanup") {
		for _, volume := range volumes.Items {
			if assert.Equal(t, f.DeploymentID, volume.Labels[dockerDeploymentLabel]) {
				_, err := f.Engine.VolumeRemove(ctx, volume.Name, client.VolumeRemoveOptions{})
				assert.NoError(t, absentOK(err), "remove test-owned volume %s", volume.Name)
			}
		}
	}
	boxes, err = f.Engine.ContainerList(ctx, containerOpts)
	assert.NoError(t, err)
	assert.Empty(t, boxes.Items, "test-owned containers left after cleanup")
	networks, err = f.Engine.NetworkList(ctx, networkOpts)
	assert.NoError(t, err)
	assert.Empty(t, networks.Items, "test-owned networks left after cleanup")
	volumes, err = f.Engine.VolumeList(ctx, volumeOpts)
	assert.NoError(t, err)
	assert.Empty(t, volumes.Items, "test-owned volumes left after cleanup")
}

func absentOK(err error) error {
	if errdefs.IsNotFound(err) {
		return nil
	}
	return err
}
