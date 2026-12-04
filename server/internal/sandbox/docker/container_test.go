package docker

import (
	"context"
	"errors"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/mount"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestDockerResources(t *testing.T) {
	p, _, _ := providerFixture(t)
	p.memLimit, p.pidLimit, p.cpuLimit = false, false, false
	resources, err := p.resources(sandbox.ResourceLimits{})
	require.NoError(t, err)
	require.Zero(t, resources.NanoCPUs)
	require.Zero(t, resources.Memory)
	require.Nil(t, resources.PidsLimit)
	require.Equal(t, []*container.Ulimit{{Name: "nofile", Soft: 65_536, Hard: 65_536}}, resources.Ulimits)

	p.memLimit, p.pidLimit, p.cpuLimit = true, true, true
	resources, err = p.resources(sandbox.ResourceLimits{CPUMillicores: 2_000, MemoryBytes: 256 << 20, PIDsLimit: 128})
	require.NoError(t, err)
	require.Equal(t, int64(2_000_000_000), resources.NanoCPUs)
	require.Equal(t, int64(268_435_456), resources.Memory)
	require.NotNil(t, resources.PidsLimit)
	require.Equal(t, int64(128), *resources.PidsLimit)

	_, err = p.resources(sandbox.ResourceLimits{CPUMillicores: math.MaxInt64})
	require.ErrorIs(t, err, sandbox.ErrInvalidSpec)
}

func TestDockerResourcesRequireEngineSupport(t *testing.T) {
	for _, tc := range []struct {
		name    string
		limits  sandbox.ResourceLimits
		disable func(*Provider)
	}{
		{"CPU", sandbox.ResourceLimits{CPUMillicores: 500}, func(p *Provider) { p.cpuLimit = false }},
		{"memory", sandbox.ResourceLimits{MemoryBytes: 64 << 20}, func(p *Provider) { p.memLimit = false }},
		{"PIDs", sandbox.ResourceLimits{PIDsLimit: 32}, func(p *Provider) { p.pidLimit = false }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _, spec := providerFixture(t)
			tc.disable(p)
			spec.Resources = tc.limits
			_, err := p.Create(t.Context(), spec)
			require.ErrorIs(t, err, sandbox.ErrUnsupported)
		})
	}
}

func TestDockerCreateOptions(t *testing.T) {
	p, _, spec := providerFixture(t)
	flags, err := p.resources(sandbox.ResourceLimits{CPUMillicores: 2_000, MemoryBytes: 256 << 20, PIDsLimit: 128})
	require.NoError(t, err)
	opts := p.createOptions(spec, "image-digest", p.labels(spec, "fingerprint"), flags)

	require.Regexp(t, "^mobius-sandbox-[a-f0-9]{64}$", opts.Name)
	require.Equal(t, opts.Name, p.containerName(spec.ID))
	require.NotEqual(t, opts.Name, p.containerName("different-sandbox"))
	other := *p
	other.cfg.DeploymentID = "another-deployment"
	require.NotEqual(t, opts.Name, other.containerName(spec.ID))

	require.Equal(t, "linux", opts.Platform.OS)
	require.Equal(t, "amd64", opts.Platform.Architecture)
	require.Equal(t, "image-digest", opts.Config.Image)
	require.Equal(t, "10001:10001", opts.Config.User)
	require.Equal(t, "/workspace", opts.Config.WorkingDir)
	require.Equal(t, []string{"HOME=/home/mobius"}, opts.Config.Env)
	require.Equal(t, "SIGTERM", opts.Config.StopSignal)
	require.Equal(t, map[string]string{
		"mobius.managed": "true", "mobius.deployment.id": p.cfg.DeploymentID,
		"mobius.sandbox.id": spec.ID, "mobius.workspace.id": spec.WorkspaceID,
		"mobius.session.id": spec.SessionID, "mobius.generation": "1", "mobius.sandbox.spec-sha256": "fingerprint",
	}, opts.Config.Labels)

	host := opts.HostConfig
	require.Equal(t, flags, host.Resources)
	require.False(t, host.Privileged)
	require.Empty(t, host.CapAdd)
	require.Equal(t, []string{"ALL"}, host.CapDrop)
	require.Equal(t, []string{"no-new-privileges=true"}, host.SecurityOpt)
	require.False(t, host.AutoRemove)
	require.Equal(t, container.RestartPolicyDisabled, host.RestartPolicy.Name)
	require.NotNil(t, host.Init)
	require.True(t, *host.Init)
	require.Empty(t, host.Binds)
	require.Empty(t, host.VolumesFrom)
	require.Equal(t, storageMounts(spec.Storage), host.Mounts)
}

func TestDockerRejectsUnsafeContainerConfiguration(t *testing.T) {
	p, _, spec := providerFixture(t)
	valid := func() container.InspectResponse {
		return inspectedContainer(p.createOptions(spec, spec.Image, p.labels(spec, "fingerprint"), container.Resources{}))
	}
	require.NoError(t, checkIsolation(valid()))

	for _, tc := range []struct {
		name   string
		change func(*container.InspectResponse)
	}{
		{"missing host config", func(item *container.InspectResponse) { item.HostConfig = nil }},
		{"missing config", func(item *container.InspectResponse) { item.Config = nil }},
		{"root user", func(item *container.InspectResponse) { item.Config.User = "0:0" }},
		{"unexpected working directory", func(item *container.InspectResponse) { item.Config.WorkingDir = "/" }},
		{"privileged", func(item *container.InspectResponse) { item.HostConfig.Privileged = true }},
		{"added capability", func(item *container.InspectResponse) { item.HostConfig.CapAdd = []string{"NET_ADMIN"} }},
		{"capabilities not dropped", func(item *container.InspectResponse) { item.HostConfig.CapDrop = nil }},
		{"missing no new privileges", func(item *container.InspectResponse) { item.HostConfig.SecurityOpt = nil }},
		{"missing init", func(item *container.InspectResponse) { item.HostConfig.Init = nil }},
		{"init disabled", func(item *container.InspectResponse) { *item.HostConfig.Init = false }},
		{"automatic removal", func(item *container.InspectResponse) { item.HostConfig.AutoRemove = true }},
		{"automatic restart", func(item *container.InspectResponse) {
			item.HostConfig.RestartPolicy.Name = container.RestartPolicyAlways
		}},
		{"host PID namespace", func(item *container.InspectResponse) { item.HostConfig.PidMode = "host" }},
		{"host IPC namespace", func(item *container.InspectResponse) { item.HostConfig.IpcMode = "host" }},
		{"devices exposed", func(item *container.InspectResponse) { item.HostConfig.Devices = []container.DeviceMapping{{}} }},
		{"device requests", func(item *container.InspectResponse) { item.HostConfig.DeviceRequests = []container.DeviceRequest{{}} }},
		{"arbitrary host mount", func(item *container.InspectResponse) { item.HostConfig.Binds = []string{"/host/data:/workspace"} }},
		{"Docker socket mount", func(item *container.InspectResponse) {
			item.HostConfig.Binds = []string{"/var/run/docker.sock:/var/run/docker.sock"}
		}},
		{"volumes inherited", func(item *container.InspectResponse) { item.HostConfig.VolumesFrom = []string{"other-container"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			item := valid()
			tc.change(&item)
			require.ErrorIs(t, checkIsolation(item), sandbox.ErrPolicyViolation)
		})
	}
}

func TestDockerRuntimeState(t *testing.T) {
	p, _, _ := providerFixture(t)
	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 10, time.UTC)
	startedAt := createdAt.Add(time.Second)
	for _, tc := range []struct {
		name  string
		state *container.State
		want  sandbox.RuntimeState
	}{
		{"created", &container.State{Status: container.StateCreated, StartedAt: time.Time{}.Format(time.RFC3339Nano)}, sandbox.StateCreated},
		{"running", &container.State{Status: container.StateRunning, StartedAt: startedAt.Format(time.RFC3339Nano)}, sandbox.StateRunning},
		{"exited", &container.State{Status: container.StateExited}, sandbox.StateStopped},
		{"dead", &container.State{Status: container.StateDead}, sandbox.StateStopped},
		{"restarting", &container.State{Status: container.StateRestarting, Running: true, Restarting: true}, sandbox.StateUnknown},
		{"paused", &container.State{Status: container.StatePaused, Running: true, Paused: true}, sandbox.StateUnknown},
		{"removing", &container.State{Status: container.StateRemoving}, sandbox.StateUnknown},
		{"future state", &container.State{Status: "future", Running: true}, sandbox.StateUnknown},
		{"missing state", nil, sandbox.StateUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime, err := p.runtime(container.InspectResponse{
				ID: "daemon-id", Created: createdAt.Format(time.RFC3339Nano), State: tc.state,
				Config: &container.Config{Labels: map[string]string{labelSandbox: "sandbox-1"}},
			})
			require.NoError(t, err)
			want := sandbox.Runtime{ID: "sandbox-1", ExternalID: "daemon-id", Provider: "docker", State: tc.want, CreatedAt: createdAt}
			if tc.want == sandbox.StateRunning {
				want.StartedAt = &startedAt
			}
			require.Equal(t, want, *runtime)
		})
	}
}

func TestDockerRuntimeRejectsMalformedTimestamps(t *testing.T) {
	p, _, spec := providerFixture(t)
	item := inspectedContainer(p.createOptions(spec, spec.Image, p.labels(spec, "fingerprint"), container.Resources{}))
	item.State.StartedAt = "malformed"
	_, err := p.runtime(item)
	require.ErrorIs(t, err, sandbox.ErrUnavailable)
	item.Created = "malformed"
	_, err = p.runtime(item)
	require.ErrorIs(t, err, sandbox.ErrUnavailable)
}

func TestDockerCreateResolvesEngineNameConflict(t *testing.T) {
	t.Run("matching container becomes visible on retry", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			stubCreate(t, p, engine, spec)
			create, inspect := engine.create, engine.inspect
			engine.create = func(ctx context.Context, options client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
				_, err := create(ctx, options)
				require.NoError(t, err)
				return client.ContainerCreateResult{}, errdefs.ErrConflict
			}
			var calls int
			engine.inspect = func(ctx context.Context, ref string) (client.ContainerInspectResult, error) {
				calls++
				if calls == 2 {
					return client.ContainerInspectResult{}, errdefs.ErrNotFound
				}
				return inspect(ctx, ref)
			}
			runtime, err := p.Create(t.Context(), spec)
			require.NoError(t, err)
			require.Equal(t, dockerID, runtime.ExternalID)
			require.Equal(t, 3, calls)
		})
	})

	for _, tc := range []struct {
		name   string
		want   error
		cancel bool
	}{
		{"name stays reserved", sandbox.ErrConflict, false},
		{"parent cancels", context.Canceled, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p, engine, spec := providerFixture(t)
				stubCreate(t, p, engine, spec)
				parent, cancel := context.WithCancel(t.Context())
				defer cancel()
				engine.create = func(context.Context, client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
					if tc.cancel {
						cancel()
					}
					return client.ContainerCreateResult{}, errdefs.ErrConflict
				}
				runtime, err := p.Create(parent, spec)
				require.ErrorIs(t, err, tc.want)
				require.Nil(t, runtime)
				if !tc.cancel {
					require.ErrorIs(t, err, errdefs.ErrConflict)
				}
			})
		})
	}
}

func TestDockerCreateCleansUpOnlyConfirmedUnusableContainer(t *testing.T) {
	outage := errors.New("engine disconnected")
	for _, tc := range []struct {
		name                  string
		change                func(*container.InspectResponse)
		createErr, inspectErr error
		cleanup               bool
		cleanupErr, want      error
	}{
		{name: "engine rejects create", createErr: errdefs.ErrInvalidArgument, want: sandbox.ErrInvalidSpec},
		{name: "uncertain post-create inspection", inspectErr: outage, want: sandbox.ErrUnavailable},
		{name: "ID mismatch", change: func(item *container.InspectResponse) { item.ID = "other" }, want: sandbox.ErrPolicyViolation},
		{name: "ownership mismatch", change: func(item *container.InspectResponse) {
			item.Config.Labels[labelDeployment] = "foreign"
		}, want: sandbox.ErrPolicyViolation},
		{name: "fingerprint mismatch", change: func(item *container.InspectResponse) {
			item.Config.Labels[labelSpec] = "other"
		}, want: sandbox.ErrConflict},
		{name: "assigned storage differs", change: func(item *container.InspectResponse) {
			item.Mounts[0].Name = "other-workspace"
		}, want: sandbox.ErrConflict},
		{name: "privileged container", change: func(item *container.InspectResponse) {
			item.HostConfig.Privileged = true
		}, cleanup: true, want: sandbox.ErrPolicyViolation},
		{name: "mount mismatch already gone", change: func(item *container.InspectResponse) {
			item.Mounts[0].Type = mount.TypeBind
		}, cleanup: true, cleanupErr: errdefs.ErrNotFound, want: sandbox.ErrPolicyViolation},
		{name: "CPU limit ignored and cleanup fails", change: func(item *container.InspectResponse) {
			item.HostConfig.NanoCPUs = 0
		}, cleanup: true, cleanupErr: outage, want: sandbox.ErrUnsupported},
		{name: "memory limit ignored", change: func(item *container.InspectResponse) {
			item.HostConfig.Memory = 0
		}, cleanup: true, want: sandbox.ErrUnsupported},
		{name: "PID limit ignored", change: func(item *container.InspectResponse) {
			item.HostConfig.PidsLimit = nil
		}, cleanup: true, want: sandbox.ErrUnsupported},
		{name: "PID limit differs", change: func(item *container.InspectResponse) {
			limit := int64(31)
			item.HostConfig.PidsLimit = &limit
		}, cleanup: true, want: sandbox.ErrUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			spec.Resources = sandbox.ResourceLimits{CPUMillicores: 500, MemoryBytes: 64 << 20, PIDsLimit: 32}
			item := stubCreate(t, p, engine, spec)
			create, inspect := engine.create, engine.inspect
			engine.create = func(ctx context.Context, options client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
				if tc.createErr != nil {
					return client.ContainerCreateResult{}, tc.createErr
				}
				result, err := create(ctx, options)
				if tc.change != nil {
					tc.change(item)
				}
				return result, err
			}
			engine.inspect = func(ctx context.Context, ref string) (client.ContainerInspectResult, error) {
				if ref == dockerID && tc.inspectErr != nil {
					return client.ContainerInspectResult{}, tc.inspectErr
				}
				return inspect(ctx, ref)
			}
			if tc.cleanup {
				var removed int
				engine.remove = func(_ context.Context, id string, options client.ContainerRemoveOptions) error {
					removed++
					require.Equal(t, dockerID, id)
					require.Equal(t, client.ContainerRemoveOptions{}, options, "cleanup must preserve volumes and avoid forced removal")
					return tc.cleanupErr
				}
				t.Cleanup(func() { require.Equal(t, 1, removed) })
			}
			runtime, err := p.Create(t.Context(), spec)
			require.Nil(t, runtime)
			require.ErrorIs(t, err, tc.want)
			if tc.cleanupErr == outage {
				require.ErrorIs(t, err, outage)
				require.ErrorIs(t, err, sandbox.ErrUnavailable)
			} else {
				require.NotErrorIs(t, err, sandbox.ErrNotFound)
			}
			if tc.inspectErr != nil {
				engine.inspect = inspect
				engine.create, engine.image = nil, nil
				recovered, err := p.Create(t.Context(), spec)
				require.NoError(t, err)
				require.Equal(t, dockerID, recovered.ExternalID)
			}
		})
	}
}

func TestDockerStartStatesAndErrors(t *testing.T) {
	for _, tc := range []struct {
		name      string
		state     *container.State
		start     bool
		engineErr error
		want      error
	}{
		{name: "created", state: &container.State{Status: container.StateCreated}, start: true},
		{name: "exited", state: &container.State{Status: container.StateExited}, start: true},
		{name: "already running", state: &container.State{Status: container.StateRunning}},
		{name: "missing state", want: sandbox.ErrUnavailable},
		{name: "paused", state: &container.State{Status: container.StatePaused}, want: sandbox.ErrInvalidState},
		{name: "restarting", state: &container.State{Status: container.StateRestarting}, want: sandbox.ErrInvalidState},
		{name: "removing", state: &container.State{Status: container.StateRemoving}, want: sandbox.ErrInvalidState},
		{name: "dead", state: &container.State{Status: container.StateDead}, want: sandbox.ErrInvalidState},
		{name: "engine unavailable", state: &container.State{Status: container.StateCreated}, start: true,
			engineErr: errors.New("connection refused"), want: sandbox.ErrUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			item := stubExisting(t, p, engine, spec)
			item.State = tc.state
			if tc.start {
				var calls int
				engine.start = func(_ context.Context, id string) error {
					calls++
					require.Equal(t, dockerID, id)
					return tc.engineErr
				}
				t.Cleanup(func() { require.Equal(t, 1, calls) })
			}
			require.ErrorIs(t, p.Start(t.Context(), spec.ID), tc.want)
		})
	}
}

func TestDockerStartRechecksIsolationAndStorage(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*container.InspectResponse, *fakeEngine)
		want   error
	}{
		{"foreign network mode", func(item *container.InspectResponse, _ *fakeEngine) { item.HostConfig.NetworkMode = "bridge" }, sandbox.ErrPolicyViolation},
		{"unexpected mount", func(item *container.InspectResponse, _ *fakeEngine) { item.Mounts = nil }, sandbox.ErrPolicyViolation},
		{"assigned volume went missing", func(_ *container.InspectResponse, engine *fakeEngine) {
			engine.volume = func(context.Context, string) (client.VolumeInspectResult, error) {
				return client.VolumeInspectResult{}, errdefs.ErrNotFound
			}
		}, sandbox.ErrNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			tc.change(stubExisting(t, p, engine, spec), engine)
			require.ErrorIs(t, p.Start(t.Context(), spec.ID), tc.want)
		})
	}
}

func TestDockerStopUsesGracePeriodAndIsIdempotent(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state *container.State
		stop  bool
	}{
		{"running", &container.State{Status: container.StateRunning}, true},
		{"unknown state", nil, true},
		{"created", &container.State{Status: container.StateCreated}, false},
		{"exited", &container.State{Status: container.StateExited}, false},
		{"dead", &container.State{Status: container.StateDead}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			item := stubExisting(t, p, engine, spec)
			item.State = tc.state
			if tc.stop {
				var calls int
				engine.stop = func(_ context.Context, id string, options client.ContainerStopOptions) error {
					calls++
					require.Equal(t, dockerID, id)
					require.NotNil(t, options.Timeout)
					require.Equal(t, 30, *options.Timeout)
					return nil
				}
				t.Cleanup(func() { require.Equal(t, 1, calls) })
			}
			require.NoError(t, p.Stop(t.Context(), spec.ID))
		})
	}
}

func TestDockerDestroyStopsBeforeRemovingAndPreservesVolumes(t *testing.T) {
	outage := errors.New("connection refused")
	for _, tc := range []struct {
		name                                 string
		inspectErr, stopErr, removeErr, want error
		calls                                []string
	}{
		{name: "running container", calls: []string{"stop", "remove"}},
		{name: "missing runtime", inspectErr: errdefs.ErrNotFound},
		{name: "inspection unavailable", inspectErr: outage, want: sandbox.ErrUnavailable},
		{name: "disappears during stop", stopErr: errdefs.ErrNotFound, calls: []string{"stop"}},
		{name: "stop unavailable", stopErr: outage, want: sandbox.ErrUnavailable, calls: []string{"stop"}},
		{name: "disappears during remove", removeErr: errdefs.ErrNotFound, calls: []string{"stop", "remove"}},
		{name: "remove unavailable", removeErr: outage, want: sandbox.ErrUnavailable, calls: []string{"stop", "remove"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			item := stubExisting(t, p, engine, spec)
			item.State.Status = container.StateRunning
			if tc.inspectErr != nil {
				engine.inspect = func(context.Context, string) (client.ContainerInspectResult, error) {
					return client.ContainerInspectResult{}, tc.inspectErr
				}
			}
			engine.volume = nil
			var calls []string
			engine.stop = func(_ context.Context, id string, options client.ContainerStopOptions) error {
				calls = append(calls, "stop")
				require.Equal(t, dockerID, id)
				require.NotNil(t, options.Timeout)
				require.Equal(t, 30, *options.Timeout)
				return tc.stopErr
			}
			engine.remove = func(_ context.Context, id string, options client.ContainerRemoveOptions) error {
				calls = append(calls, "remove")
				require.Equal(t, dockerID, id)
				require.Equal(t, client.ContainerRemoveOptions{}, options)
				return tc.removeErr
			}
			require.ErrorIs(t, p.Destroy(t.Context(), spec.ID), tc.want)
			require.Equal(t, tc.calls, calls)
		})
	}
}

func TestDockerOperationsRejectEmptyIDAndReportMissingRuntime(t *testing.T) {
	p, engine, spec := providerFixture(t)
	_, err := p.Inspect(t.Context(), "")
	require.ErrorIs(t, err, sandbox.ErrInvalidSpec)
	require.ErrorIs(t, p.Start(t.Context(), ""), sandbox.ErrInvalidSpec)
	require.ErrorIs(t, p.Stop(t.Context(), ""), sandbox.ErrInvalidSpec)
	require.ErrorIs(t, p.Destroy(t.Context(), ""), sandbox.ErrInvalidSpec)

	engine.inspect = func(_ context.Context, id string) (client.ContainerInspectResult, error) {
		require.Equal(t, p.containerName(spec.ID), id)
		return client.ContainerInspectResult{}, errdefs.ErrNotFound
	}
	_, err = p.Inspect(t.Context(), spec.ID)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	require.ErrorIs(t, p.Start(t.Context(), spec.ID), sandbox.ErrNotFound)
	require.ErrorIs(t, p.Stop(t.Context(), spec.ID), sandbox.ErrNotFound)
}
