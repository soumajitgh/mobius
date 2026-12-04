//go:build sandbox_integration

package docker

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

func TestDockerProvider(t *testing.T) {
	deployment := "mobius-test-" + uuid.NewString()
	cfg, err := config.LoadDockerSandbox(func(key string) (string, bool) {
		if key == "MOBIUS_SANDBOX_DEPLOYMENT_ID" {
			return deployment, true
		}
		return os.LookupEnv(key)
	})
	must(t, err)
	cfg.Limits = sandbox.ResourceLimits{}
	p, err := New(t.Context(), cfg)
	must(t, err)
	t.Cleanup(func() { must(t, p.Close()) })
	engine := p.engine.(*client.Client)
	registry := new(sandbox.Registry)
	must(t, registry.Register(p))
	service, err := sandbox.NewService(registry, cfg.Policy(), cfg.Timeout, nil)
	must(t, err)

	spec := sandbox.SandboxSpec{
		ID: "first", WorkspaceID: "workspace", SessionID: "session", Generation: 1,
		Image: cfg.Image,
		Storage: sandbox.StorageConfig{
			WorkspaceRef: deployment + "-workspace", SessionStateRef: deployment + "-session",
		},
	}

	// These failures must leave both the container and missing volumes absent.
	restricted := spec
	restricted.Network = sandbox.NetworkRestricted
	_, err = service.Create(t.Context(), p.Name(), restricted)
	wantError(t, err, sandbox.ErrUnsupported)
	_, err = service.Create(t.Context(), p.Name(), spec)
	wantError(t, err, sandbox.ErrNotFound)
	_, err = engine.VolumeInspect(t.Context(), spec.Storage.WorkspaceRef, client.VolumeInspectOptions{})
	if !errdefs.IsNotFound(err) {
		t.Fatalf("expected missing volume to remain absent, got %v", err)
	}
	_, err = p.Inspect(t.Context(), spec.ID)
	wantError(t, err, sandbox.ErrNotFound)

	prepareVolumes(t, p, engine, spec)
	t.Cleanup(func() { destroyFixture(t, p, spec.ID) })
	wrongRole := spec
	wrongRole.Storage.WorkspaceRef, wrongRole.Storage.SessionStateRef =
		spec.Storage.SessionStateRef, spec.Storage.WorkspaceRef
	_, err = service.Create(t.Context(), p.Name(), wrongRole)
	wantError(t, err, sandbox.ErrPolicyViolation)

	foreign, err := engine.ContainerCreate(t.Context(), client.ContainerCreateOptions{
		Name: p.containerName("foreign"), Image: cfg.Image, Platform: &p.platform,
		HostConfig: &container.HostConfig{NetworkMode: "none"},
		Config:     &container.Config{Labels: map[string]string{labelManaged: "true", labelDeployment: "other"}},
	})
	must(t, err)
	t.Cleanup(func() { removeFixtureContainer(t, engine, foreign.ID) })
	foreignSpec := spec
	foreignSpec.ID = "foreign"
	_, err = service.Create(t.Context(), p.Name(), foreignSpec)
	wantError(t, err, sandbox.ErrConflict)
	wantError(t, p.Start(t.Context(), foreignSpec.ID), sandbox.ErrPolicyViolation)
	wantError(t, p.Stop(t.Context(), foreignSpec.ID), sandbox.ErrPolicyViolation)
	wantError(t, p.Destroy(t.Context(), foreignSpec.ID), sandbox.ErrPolicyViolation)
	item, err := p.inspectContainer(t.Context(), foreign.ID)
	must(t, err)
	if item.State.Status != container.StateCreated {
		t.Fatalf("foreign container was modified: %s", item.State.Status)
	}

	const attempts = 4
	var (
		wait    sync.WaitGroup
		created [attempts]*sandbox.Runtime
		fail    [attempts]error
	)
	for i := range attempts {
		wait.Go(func() { created[i], fail[i] = service.Create(t.Context(), p.Name(), spec) })
	}
	wait.Wait()
	for i, r := range created {
		must(t, fail[i])
		if r.State != sandbox.StateCreated || r.ExternalID == "" || r.ExternalID != created[0].ExternalID ||
			r.ID != spec.ID || r.Endpoint != "" || r.StartedAt != nil || r.CreatedAt.IsZero() {
			t.Fatalf("unexpected create result: %+v", r)
		}
	}
	runtimes, err := service.List(t.Context(), p.Name())
	must(t, err)
	if len(runtimes) != 1 || runtimes[0].ExternalID != created[0].ExternalID {
		t.Fatalf("unexpected inventory: %+v", runtimes)
	}
	conflict := spec
	conflict.Generation++
	_, err = service.Create(t.Context(), p.Name(), conflict)
	wantError(t, err, sandbox.ErrConflict)

	must(t, service.Stop(t.Context(), p.Name(), spec.ID))
	must(t, service.Start(t.Context(), p.Name(), spec.ID))
	must(t, service.Start(t.Context(), p.Name(), spec.ID))
	running, err := service.Inspect(t.Context(), p.Name(), spec.ID)
	must(t, err)
	if running.State != sandbox.StateRunning || running.StartedAt == nil {
		t.Fatalf("unexpected running state: %+v", running)
	}
	execCheck(t, engine, running.ExternalID, `
		test "$(id -u):$(id -g)" = 10001:10001
		test "$(ulimit -Sn):$(ulimit -Hn)" = "$1:$1"
		test "$(ip -o link show up | cut -d: -f2 | xargs)" = lo
		test -z "$(ip route show default)"
		test -z "$(ip -6 route show default)"
		test ! -S /var/run/docker.sock
		grep -Eq '^CapEff:[[:space:]]+0+$' /proc/self/status
		grep -Eq '^NoNewPrivs:[[:space:]]+1$' /proc/self/status
		python3 --version
		node --version
		npm --version
		git --version
		curl --version
		touch /workspace/workspace-marker /home/mobius/session-marker
	`, "sandbox-check", strconv.FormatInt(cfg.Nofile, 10))
	must(t, service.Stop(t.Context(), p.Name(), spec.ID))
	must(t, service.Stop(t.Context(), p.Name(), spec.ID))
	stopped, err := service.Inspect(t.Context(), p.Name(), spec.ID)
	must(t, err)
	if stopped.State != sandbox.StateStopped || stopped.ExternalID != running.ExternalID {
		t.Fatalf("unexpected stopped state: %+v", stopped)
	}
	must(t, service.Start(t.Context(), p.Name(), spec.ID))
	must(t, service.Destroy(t.Context(), p.Name(), spec.ID))
	must(t, service.Destroy(t.Context(), p.Name(), spec.ID))
	_, err = service.Inspect(t.Context(), p.Name(), spec.ID)
	wantError(t, err, sandbox.ErrNotFound)

	replacement := spec
	replacement.ID = "replacement"
	replacement.Generation++
	replacement.Resources = sandbox.ResourceLimits{CPUMillicores: 250, MemoryBytes: 64 << 20, PIDsLimit: 32}
	t.Cleanup(func() { destroyFixture(t, p, replacement.ID) })
	next, err := service.Create(t.Context(), p.Name(), replacement)
	must(t, err)
	if next.ExternalID == running.ExternalID {
		t.Fatal("replacement reused the original Docker ID")
	}
	must(t, service.Start(t.Context(), p.Name(), replacement.ID))
	execCheck(t, engine, next.ExternalID, `
		test -f /workspace/workspace-marker
		test -f /home/mobius/session-marker
		if test -f /sys/fs/cgroup/memory.max; then
			test "$(cat /sys/fs/cgroup/memory.max)" = 67108864
			test "$(cat /sys/fs/cgroup/pids.max)" = 32
			read quota period </sys/fs/cgroup/cpu.max
			test "$((quota * 4))" -eq "$period"
		fi
	`)
	must(t, service.Destroy(t.Context(), p.Name(), replacement.ID))

	t.Run("recover a create after its response is interrupted", func(t *testing.T) {
		interrupted := spec
		interrupted.ID = "interrupted"
		t.Cleanup(func() { destroyFixture(t, p, interrupted.ID) })
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		engine, err := client.New(client.WithHost(cfg.Host), client.WithHTTPResponseHook(func(response *http.Response) {
			if response.StatusCode == http.StatusCreated && strings.HasSuffix(response.Request.URL.Path, "/containers/create") {
				cancel()
			}
		}))
		must(t, err)
		t.Cleanup(func() { must(t, engine.Close()) })
		fault := *p
		fault.engine = engine
		_, err = fault.Create(ctx, interrupted)
		wantError(t, err, context.Canceled)
		existing, err := p.Inspect(t.Context(), interrupted.ID)
		must(t, err)
		retry, err := p.Create(t.Context(), interrupted)
		must(t, err)
		if retry.ExternalID != existing.ExternalID {
			t.Fatal("retry allocated a second container")
		}
	})

	unavailable := cfg
	unavailable.Host = "unix://" + filepath.Join(t.TempDir(), "missing.sock")
	_, err = New(t.Context(), unavailable)
	wantError(t, err, sandbox.ErrUnavailable)
	offline, err := client.New(client.WithHost(unavailable.Host))
	must(t, err)
	t.Cleanup(func() { must(t, offline.Close()) })
	disconnected := *p
	disconnected.engine = offline
	wantError(t, disconnected.Destroy(t.Context(), spec.ID), sandbox.ErrUnavailable)
}

func prepareVolumes(t *testing.T, p *Provider, engine *client.Client, spec sandbox.SandboxSpec) {
	t.Helper()
	for role, name := range map[string]string{workspaceRole: spec.Storage.WorkspaceRef, sessionRole: spec.Storage.SessionStateRef} {
		_, err := engine.VolumeCreate(t.Context(), client.VolumeCreateOptions{
			Name: name, Driver: "local",
			Labels: map[string]string{
				labelManaged: "true", labelDeployment: p.cfg.DeploymentID, labelStorageRole: role,
				labelWorkspace: spec.WorkspaceID, labelSession: spec.SessionID,
			},
		})
		must(t, err)
		t.Cleanup(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			_, err := engine.VolumeRemove(ctx, name, client.VolumeRemoveOptions{})
			must(t, err)
		})
	}
	fixture, err := engine.ContainerCreate(t.Context(), client.ContainerCreateOptions{
		Image: p.cfg.Image, Platform: &p.platform,
		Config: &container.Config{
			User: "0:0", Cmd: []string{"chown", sandboxUser, workspacePath, sessionPath},
		},
		HostConfig: &container.HostConfig{NetworkMode: "none", Mounts: storageMounts(spec.Storage)},
	})
	must(t, err)
	defer removeFixtureContainer(t, engine, fixture.ID)
	_, err = engine.ContainerStart(t.Context(), fixture.ID, client.ContainerStartOptions{})
	must(t, err)
	wait := engine.ContainerWait(t.Context(), fixture.ID, client.ContainerWaitOptions{})
	select {
	case err := <-wait.Error:
		must(t, err)
	case status := <-wait.Result:
		if status.StatusCode != 0 {
			t.Fatalf("preparing storage exited with %d", status.StatusCode)
		}
	case <-t.Context().Done():
		t.Fatal(t.Context().Err())
	}
}

func execCheck(t *testing.T, engine *client.Client, id, script string, args ...string) {
	t.Helper()
	command, err := engine.ExecCreate(t.Context(), id, client.ExecCreateOptions{
		Cmd: append([]string{"sh", "-exc", script}, args...), AttachStdout: true, AttachStderr: true,
	})
	must(t, err)
	output, err := engine.ExecAttach(t.Context(), command.ID, client.ExecAttachOptions{})
	must(t, err)
	defer output.Close()
	var logs bytes.Buffer
	_, err = stdcopy.StdCopy(&logs, &logs, output.Reader)
	must(t, err)
	result, err := engine.ExecInspect(t.Context(), command.ID, client.ExecInspectOptions{})
	must(t, err)
	if result.Running || result.ExitCode != 0 {
		t.Fatalf("sandbox assertion failed with exit code %d: %s\n%s", result.ExitCode, script, &logs)
	}
}

func removeFixtureContainer(t *testing.T, engine *client.Client, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_, err := engine.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true})
	must(t, err)
}

func destroyFixture(t *testing.T, p *Provider, id string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), p.cfg.Timeout)
	defer cancel()
	must(t, p.Destroy(ctx, id))
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		var engineErr dockerError
		if errors.As(err, &engineErr) {
			t.Logf("Engine error: %v", engineErr.cause)
		}
		t.Fatal(err)
	}
}

func wantError(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
}
