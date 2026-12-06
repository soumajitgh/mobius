package sandbox

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
)

const testImage = "redis:7.4-alpine"

func TestDockerSandbox(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_DOCKER") != "1" {
		t.Skip("run make test-sandbox to test against Docker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()

	root := t.TempDir()
	workspace := filepath.Join(root, "workspace")
	check(t, os.Mkdir(workspace, 0o700))
	sandboxes, err := NewDocker(ctx, root)
	check(t, err)
	t.Cleanup(func() { check(t, sandboxes.Close()) })
	docker := sandboxes.client

	if _, err := docker.ImageInspect(ctx, testImage); errdefs.IsNotFound(err) {
		pull, err := docker.ImagePull(ctx, testImage, client.ImagePullOptions{})
		check(t, err)
		check(t, pull.Wait(ctx))
	} else {
		check(t, err)
	}

	t.Run("lifecycle", func(t *testing.T) {
		name := filepath.Base(filepath.Dir(root)) + "-mobius-test"
		info, err := sandboxes.Create(ctx, Config{
			Name:          name,
			Image:         testImage,
			WorkspacePath: "workspace",
			Env:           map[string]string{"SANDBOX_TEST": "a=b"},
		})
		cleanupContainer(t, docker, info.ID)
		check(t, err)
		if info.ID == "" || info.Name != name || info.Image != testImage || info.Status != StatusCreated || info.CreatedAt.IsZero() {
			t.Fatalf("unexpected create result: %+v", info)
		}

		raw, err := docker.ContainerInspect(ctx, info.ID, client.ContainerInspectOptions{})
		check(t, err)
		config, host := raw.Container.Config, raw.Container.HostConfig
		if host.NanoCPUs != 2e9 || host.Memory != 2<<30 || host.MemorySwap != 2<<30 || host.PidsLimit == nil || *host.PidsLimit != 512 {
			t.Fatalf("unexpected resource limits: %+v", host.Resources)
		}
		if host.NetworkMode != "bridge" || host.RestartPolicy.Name != container.RestartPolicyDisabled ||
			host.Privileged || host.AutoRemove || host.PublishAllPorts || len(host.PortBindings) != 0 ||
			len(host.CapAdd) != 0 || !slices.Equal(host.CapDrop, []string{"ALL"}) ||
			!slices.Contains(host.SecurityOpt, "no-new-privileges") {
			t.Fatalf("unexpected host configuration: %+v", host)
		}
		uid, gid, ok := strings.Cut(config.User, ":")
		if !ok || uid == "" || uid == "0" || gid == "" || gid == "0" || config.WorkingDir != "/workspace" ||
			config.Labels["mobius.managed"] != "true" || !slices.Contains(config.Env, "SANDBOX_TEST=a=b") {
			t.Fatalf("unexpected container configuration: %+v", config)
		}
		mounts := host.Mounts
		realWorkspace, err := filepath.EvalSymlinks(workspace)
		check(t, err)
		if len(mounts) != 1 || len(host.Binds) != 0 || mounts[0].Type != mount.TypeBind || mounts[0].Source != realWorkspace ||
			mounts[0].Target != "/workspace" || mounts[0].ReadOnly || mounts[0].BindOptions == nil || !mounts[0].BindOptions.NonRecursive {
			t.Fatalf("unexpected mounts: %+v", mounts)
		}

		check(t, sandboxes.Start(ctx, info.ID))
		assertStatus(t, ctx, sandboxes, info.ID, StatusRunning)
		if err := sandboxes.Remove(ctx, info.ID); !errdefs.IsConflict(err) {
			t.Fatalf("remove running sandbox: got %v, want conflict", err)
		}
		marker := filepath.Join(workspace, "marker")
		check(t, os.WriteFile(marker, []byte("persistent workspace"), 0o644))
		copyWorkspaceMarker(t, ctx, docker, info.ID, "first-copy")

		check(t, sandboxes.Stop(ctx, info.ID))
		check(t, sandboxes.Stop(ctx, info.ID))
		assertStatus(t, ctx, sandboxes, info.ID, StatusStopped)
		check(t, sandboxes.Start(ctx, info.ID))
		assertStatus(t, ctx, sandboxes, info.ID, StatusRunning)
		copyWorkspaceMarker(t, ctx, docker, info.ID, "second-copy")
		check(t, sandboxes.Stop(ctx, info.ID))

		check(t, sandboxes.Remove(ctx, info.ID))
		check(t, sandboxes.Remove(ctx, info.ID))
		check(t, sandboxes.Stop(ctx, info.ID))
		if _, err := sandboxes.Inspect(ctx, info.ID); !errdefs.IsNotFound(err) {
			t.Fatalf("inspect removed sandbox: got %v, want not found", err)
		}
		if err := sandboxes.Start(ctx, info.ID); !errdefs.IsNotFound(err) {
			t.Fatalf("start removed sandbox: got %v, want not found", err)
		}
		for _, file := range []string{"marker", "first-copy", "second-copy"} {
			got, err := os.ReadFile(filepath.Join(workspace, file))
			check(t, err)
			if string(got) != "persistent workspace" {
				t.Errorf("workspace file %q contains %q", file, got)
			}
		}
	})

	t.Run("custom limits", func(t *testing.T) {
		const memory = 128 << 20
		info, err := sandboxes.Create(ctx, Config{Image: testImage, WorkspacePath: workspace, CPUs: 0.5, MemoryBytes: memory})
		cleanupContainer(t, docker, info.ID)
		check(t, err)
		raw, err := docker.ContainerInspect(ctx, info.ID, client.ContainerInspectOptions{})
		check(t, err)
		limits := raw.Container.HostConfig.Resources
		if limits.NanoCPUs != 5e8 || limits.Memory != memory || limits.MemorySwap != memory {
			t.Fatalf("unexpected resource limits: %+v", limits)
		}
		check(t, sandboxes.Remove(ctx, info.ID))
	})

	t.Run("ownership and invalid IDs", func(t *testing.T) {
		unmanaged, err := docker.ContainerCreate(ctx, client.ContainerCreateOptions{Image: testImage})
		check(t, err)
		cleanupContainer(t, docker, unmanaged.ID)
		for _, id := range []string{unmanaged.ID, "", unmanaged.ID[:12]} {
			_, inspectErr := sandboxes.Inspect(ctx, id)
			for operation, err := range map[string]error{
				"inspect": inspectErr, "start": sandboxes.Start(ctx, id), "stop": sandboxes.Stop(ctx, id), "remove": sandboxes.Remove(ctx, id),
			} {
				want := "invalid Docker container ID"
				if id == unmanaged.ID {
					want = "not managed by Mobius"
				}
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("%s %q: got %v, want %q", operation, id, err, want)
				}
			}
		}
		raw, err := docker.ContainerInspect(ctx, unmanaged.ID, client.ContainerInspectOptions{})
		check(t, err)
		if raw.Container.State.Status != container.StateCreated {
			t.Fatalf("unmanaged container state changed to %s", raw.Container.State.Status)
		}
	})

	t.Run("workspace validation", func(t *testing.T) {
		outside := t.TempDir()
		check(t, os.Symlink(outside, filepath.Join(root, "escape")))
		check(t, os.Mkdir(filepath.Join(root, "read-only"), 0o500))
		check(t, os.WriteFile(filepath.Join(root, "file"), nil, 0o600))
		for _, path := range []string{"", ".", outside, "escape", "read-only", "file", "missing"} {
			if info, err := sandboxes.Create(ctx, Config{Image: testImage, WorkspacePath: path}); err == nil {
				cleanupContainer(t, docker, info.ID)
				t.Errorf("accepted invalid workspace %q", path)
			}
		}
	})
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func assertStatus(t *testing.T, ctx context.Context, sandboxes Sandbox, id string, want Status) {
	t.Helper()
	info, err := sandboxes.Inspect(ctx, id)
	check(t, err)
	if info.Status != want {
		t.Fatalf("sandbox %q status = %s, want %s", id, info.Status, want)
	}
}

func cleanupContainer(t *testing.T, docker *client.Client, id string) {
	t.Helper()
	if id == "" {
		return
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, err := docker.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true, RemoveVolumes: true})
		if err != nil && !errdefs.IsNotFound(err) {
			t.Errorf("clean up test container %s: %v", id, err)
		}
	})
}

func copyWorkspaceMarker(t *testing.T, ctx context.Context, docker *client.Client, id, destination string) {
	t.Helper()
	exec, err := docker.ExecCreate(ctx, id, client.ExecCreateOptions{
		AttachStderr: true,
		Cmd:          []string{"cp", "/workspace/marker", filepath.Join("/workspace", destination)},
	})
	check(t, err)
	stream, err := docker.ExecAttach(ctx, exec.ID, client.ExecAttachOptions{})
	check(t, err)
	defer stream.Close()
	output, err := io.ReadAll(stream.Reader)
	check(t, err)
	result, err := docker.ExecInspect(ctx, exec.ID, client.ExecInspectOptions{})
	check(t, err)
	if result.Running || result.ExitCode != 0 {
		t.Fatalf("copy workspace marker: running=%v exit=%d output=%q", result.Running, result.ExitCode, output)
	}
}
