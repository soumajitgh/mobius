package docker

import (
	"context"
	"errors"
	"maps"
	"testing"
	"testing/synctest"
	"time"

	"github.com/containerd/errdefs"
	dockerspec "github.com/moby/docker-image-spec/specs-go/v1"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

const (
	dockerID   = "daemon-container-id"
	imageID    = "sha256:image-id"
	repoDigest = "example.invalid/sandbox@sha256:index-digest"
)

func providerFixture(t *testing.T) (*Provider, *fakeEngine, sandbox.SandboxSpec) {
	t.Helper()
	cfg, err := loadSandboxConfig(nil)
	require.NoError(t, err)
	engine := &fakeEngine{t: t}
	p := &Provider{
		engine: engine, cfg: cfg, platform: ocispec.Platform{OS: "linux", Architecture: "amd64"},
		cpuLimit: true, memLimit: true, pidLimit: true,
	}
	spec := sandbox.SandboxSpec{
		ID: "sandbox-1", WorkspaceID: "workspace-1", SessionID: "session-1", Generation: 1,
		Image: cfg.Image, Network: sandbox.NetworkDisabled,
		Storage: sandbox.StorageConfig{WorkspaceRef: "workspace-data", SessionStateRef: "session-state"},
	}
	return p, engine, spec
}

func inspectedContainer(options client.ContainerCreateOptions) container.InspectResponse {
	cfg, host := *options.Config, *options.HostConfig
	cfg.Labels = maps.Clone(cfg.Labels)
	item := container.InspectResponse{
		ID: dockerID, Name: "/" + options.Name, Created: "2026-01-01T00:00:00Z",
		Config: &cfg, HostConfig: &host, State: &container.State{Status: container.StateCreated},
	}
	for _, mounted := range options.HostConfig.Mounts {
		item.Mounts = append(item.Mounts, container.MountPoint{
			Type: mounted.Type, Name: mounted.Source, Destination: mounted.Target, Driver: "local", RW: true,
		})
	}
	return item
}

func stubCreate(t *testing.T, p *Provider, engine *fakeEngine, spec sandbox.SandboxSpec) *container.InspectResponse {
	t.Helper()
	item := new(container.InspectResponse)
	engine.inspect = func(_ context.Context, ref string) (client.ContainerInspectResult, error) {
		require.Contains(t, []string{p.containerName(spec.ID), dockerID}, ref)
		if item.ID == "" {
			return client.ContainerInspectResult{}, errdefs.ErrNotFound
		}
		return client.ContainerInspectResult{Container: *item}, nil
	}
	engine.volume = func(_ context.Context, name string) (client.VolumeInspectResult, error) {
		require.Contains(t, []string{spec.Storage.WorkspaceRef, spec.Storage.SessionStateRef}, name)
		return client.VolumeInspectResult{Volume: managedVolume(p, spec, name)}, nil
	}
	engine.image = func(_ context.Context, name string, options ...client.ImageInspectOption) (client.ImageInspectResult, error) {
		require.Equal(t, spec.Image, name)
		require.Len(t, options, 1)
		return client.ImageInspectResult{InspectResponse: image.InspectResponse{
			ID: imageID, RepoDigests: []string{repoDigest}, Os: "linux", Architecture: "amd64",
			Config: &dockerspec.DockerOCIImageConfig{},
		}}, nil
	}
	engine.create = func(_ context.Context, options client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
		*item = inspectedContainer(options)
		return client.ContainerCreateResult{ID: dockerID}, nil
	}
	return item
}

func stubExisting(t *testing.T, p *Provider, engine *fakeEngine, spec sandbox.SandboxSpec) *container.InspectResponse {
	t.Helper()
	item := inspectedContainer(p.createOptions(spec, spec.Image, p.labels(spec, "fingerprint"), container.Resources{}))
	engine.inspect = func(_ context.Context, ref string) (client.ContainerInspectResult, error) {
		require.Equal(t, p.containerName(spec.ID), ref)
		return client.ContainerInspectResult{Container: item}, nil
	}
	engine.volume = func(_ context.Context, name string) (client.VolumeInspectResult, error) {
		require.Contains(t, []string{spec.Storage.WorkspaceRef, spec.Storage.SessionStateRef}, name)
		return client.VolumeInspectResult{Volume: managedVolume(p, spec, name)}, nil
	}
	return &item
}

func TestDockerProviderProbesEngineAndClosesOnFailure(t *testing.T) {
	outage := errors.New("connection refused")
	for _, tc := range []struct {
		name, api, os          string
		pingErr, infoErr, want error
	}{
		{name: "ping failure", pingErr: outage, want: sandbox.ErrUnavailable},
		{name: "API too old", api: "1.48", want: sandbox.ErrUnsupported},
		{name: "info failure", api: "1.49", infoErr: outage, want: sandbox.ErrUnavailable},
		{name: "non Linux engine", api: "1.49", os: "windows", want: sandbox.ErrUnsupported},
		{name: "Linux engine", api: "1.49", os: "linux"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := loadSandboxConfig(map[string]string{"MOBIUS_SANDBOX_PLATFORM": "linux/arm64"})
			require.NoError(t, err)
			var closed int
			engine := &fakeEngine{t: t, close: func() error {
				closed++
				return nil
			}}
			engine.ping = func(ctx context.Context, options client.PingOptions) (client.PingResult, error) {
				require.True(t, options.NegotiateAPIVersion)
				require.NoError(t, ctx.Err())
				deadline, ok := ctx.Deadline()
				require.True(t, ok)
				require.LessOrEqual(t, time.Until(deadline), cfg.Timeout)
				return client.PingResult{APIVersion: tc.api}, tc.pingErr
			}
			if tc.api == "1.49" {
				engine.info = func(ctx context.Context) (client.SystemInfoResult, error) {
					require.NoError(t, ctx.Err())
					return client.SystemInfoResult{Info: system.Info{
						OSType: tc.os, CPUCfsQuota: true, CPUCfsPeriod: false, MemoryLimit: true, PidsLimit: true,
					}}, tc.infoErr
				}
			}

			p, err := newProvider(t.Context(), cfg, engine)
			require.ErrorIs(t, err, tc.want)
			if tc.want != nil {
				require.Nil(t, p)
				require.Equal(t, 1, closed)
				return
			}
			require.Zero(t, closed)
			require.Equal(t, "docker", p.Name())
			require.Equal(t, ocispec.Platform{OS: "linux", Architecture: "arm64"}, p.platform)
			require.False(t, p.cpuLimit, "CPU bounds require both quota and period support")
			require.True(t, p.memLimit)
			require.True(t, p.pidLimit)
			require.NoError(t, p.Close())
			require.Equal(t, 1, closed)
		})
	}
}

func TestDockerProviderCreatesAndReusesMatchingContainer(t *testing.T) {
	p, engine, spec := providerFixture(t)
	p.cfg.Limits = sandbox.ResourceLimits{CPUMillicores: 2_000, MemoryBytes: 256 << 20, PIDsLimit: 128}
	stubCreate(t, p, engine, spec)
	create := engine.create
	engine.create = func(ctx context.Context, opts client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
		require.Equal(t, repoDigest, opts.Config.Image)
		require.Equal(t, int64(2_000_000_000), opts.HostConfig.NanoCPUs)
		require.Equal(t, p.cfg.Limits.MemoryBytes, opts.HostConfig.Memory)
		require.NotNil(t, opts.HostConfig.PidsLimit)
		require.Equal(t, p.cfg.Limits.PIDsLimit, *opts.HostConfig.PidsLimit)
		require.Regexp(t, "^[a-f0-9]{64}$", opts.Config.Labels[labelSpec])
		return create(ctx, opts)
	}
	first, err := p.Create(t.Context(), spec)
	require.NoError(t, err)
	require.Equal(t, dockerID, first.ExternalID)
	require.Equal(t, spec.ID, first.ID)
	require.Equal(t, sandbox.StateCreated, first.State)

	engine.create, engine.image = nil, nil
	second, err := p.Create(t.Context(), spec)
	require.NoError(t, err)
	require.Equal(t, first, second)
	observed, err := p.Inspect(t.Context(), spec.ID)
	require.NoError(t, err)
	require.Equal(t, first, observed)

	for _, change := range []func(*sandbox.SandboxSpec){
		func(s *sandbox.SandboxSpec) { s.Generation++ },
		func(s *sandbox.SandboxSpec) { s.Resources.CPUMillicores = 1_000 },
	} {
		conflicting := spec
		change(&conflicting)
		_, err = p.Create(t.Context(), conflicting)
		require.ErrorIs(t, err, sandbox.ErrConflict)
	}
}

func TestDockerProviderChecksImageBeforeCreation(t *testing.T) {
	outage := errors.New("connection lost")
	for _, tc := range []struct {
		name            string
		change          func(*client.ImageInspectResult)
		engineErr, want error
	}{
		{name: "no repo digest", change: func(i *client.ImageInspectResult) { i.RepoDigests = nil }},
		{name: "image inspect fails", engineErr: outage, want: sandbox.ErrUnavailable},
		{name: "wrong OS", change: func(i *client.ImageInspectResult) { i.Os = "windows" }, want: sandbox.ErrInvalidSpec},
		{name: "wrong architecture", change: func(i *client.ImageInspectResult) { i.Architecture = "arm64" }, want: sandbox.ErrInvalidSpec},
		{name: "missing image ID", change: func(i *client.ImageInspectResult) { i.ID = "" }, want: sandbox.ErrInvalidSpec},
		{name: "missing image config", change: func(i *client.ImageInspectResult) { i.Config = nil }, want: sandbox.ErrInvalidSpec},
		{name: "implicit volume", change: func(i *client.ImageInspectResult) {
			i.Config.Volumes = map[string]struct{}{"/data": {}}
		}, want: sandbox.ErrPolicyViolation},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			stubCreate(t, p, engine, spec)
			inspectImage := engine.image
			engine.image = func(ctx context.Context, name string, opts ...client.ImageInspectOption) (client.ImageInspectResult, error) {
				if tc.engineErr != nil {
					return client.ImageInspectResult{}, tc.engineErr
				}
				result, err := inspectImage(ctx, name, opts...)
				tc.change(&result)
				return result, err
			}
			if tc.want != nil {
				engine.create = nil
			} else {
				create := engine.create
				engine.create = func(ctx context.Context, opts client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
					require.Equal(t, imageID, opts.Config.Image)
					return create(ctx, opts)
				}
			}
			_, err := p.Create(t.Context(), spec)
			require.ErrorIs(t, err, tc.want)
		})
	}
}

func TestDockerProviderProtectsUnmanagedContainers(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*container.InspectResponse)
	}{
		{"managed flag absent", func(item *container.InspectResponse) { delete(item.Config.Labels, labelManaged) }},
		{"foreign deployment", func(item *container.InspectResponse) { item.Config.Labels[labelDeployment] = "foreign" }},
		{"name mismatch", func(item *container.InspectResponse) { item.Name = "/other" }},
		{"sandbox mismatch", func(item *container.InspectResponse) { item.Config.Labels[labelSandbox] = "other" }},
		{"missing workspace", func(item *container.InspectResponse) { delete(item.Config.Labels, labelWorkspace) }},
		{"missing session", func(item *container.InspectResponse) { delete(item.Config.Labels, labelSession) }},
		{"malformed generation", func(item *container.InspectResponse) { item.Config.Labels[labelGeneration] = "bad" }},
		{"zero generation", func(item *container.InspectResponse) { item.Config.Labels[labelGeneration] = "0" }},
		{"missing fingerprint", func(item *container.InspectResponse) { delete(item.Config.Labels, labelSpec) }},
		{"missing Docker ID", func(item *container.InspectResponse) { item.ID = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			item := stubExisting(t, p, engine, spec)
			tc.change(item)
			engine.volume = nil
			_, err := p.Create(t.Context(), spec)
			require.ErrorIs(t, err, sandbox.ErrConflict)
			_, err = p.Inspect(t.Context(), spec.ID)
			require.ErrorIs(t, err, sandbox.ErrPolicyViolation)
			require.ErrorIs(t, p.Start(t.Context(), spec.ID), sandbox.ErrPolicyViolation)
			require.ErrorIs(t, p.Stop(t.Context(), spec.ID), sandbox.ErrPolicyViolation)
			require.ErrorIs(t, p.Destroy(t.Context(), spec.ID), sandbox.ErrPolicyViolation)
		})
	}
}

func TestDockerProviderListVerifiesOwnership(t *testing.T) {
	p, engine, spec := providerFixture(t)
	opts := p.createOptions(spec, spec.Image, p.labels(spec, "fingerprint"), container.Resources{})
	item := inspectedContainer(opts)
	foreign := maps.Clone(opts.Config.Labels)
	foreign[labelDeployment] = "foreign"
	engine.list = func(_ context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
		require.True(t, options.All)
		require.Equal(t, client.Filters{"label": {
			"mobius.managed=true": true, "mobius.deployment.id=" + p.cfg.DeploymentID: true,
		}}, options.Filters)
		return client.ContainerListResult{Items: []container.Summary{
			{ID: "foreign", Labels: foreign},
			{ID: "removed", Labels: opts.Config.Labels},
			{ID: "changed", Labels: opts.Config.Labels},
			{ID: dockerID, Labels: opts.Config.Labels},
		}}, nil
	}
	var inspected []string
	engine.inspect = func(_ context.Context, id string) (client.ContainerInspectResult, error) {
		inspected = append(inspected, id)
		switch id {
		case "removed":
			return client.ContainerInspectResult{}, errdefs.ErrNotFound
		case "changed":
			changed := item
			changed.ID = id
			changed.Config = &container.Config{Labels: foreign}
			return client.ContainerInspectResult{Container: changed}, nil
		default:
			require.Equal(t, dockerID, id)
			return client.ContainerInspectResult{Container: item}, nil
		}
	}
	rows, err := p.List(t.Context())
	require.NoError(t, err)
	require.Len(t, rows, 1)
	require.Equal(t, dockerID, rows[0].ExternalID)
	require.Equal(t, spec.ID, rows[0].ID)
	require.Equal(t, []string{"removed", "changed", dockerID}, inspected)

	engine.inspect = func(context.Context, string) (client.ContainerInspectResult, error) {
		return client.ContainerInspectResult{}, errors.New("engine unreachable")
	}
	rows, err = p.List(t.Context())
	require.ErrorIs(t, err, sandbox.ErrUnavailable)
	require.Nil(t, rows)

	engine.inspect = func(context.Context, string) (client.ContainerInspectResult, error) {
		malformed := item
		malformed.Created = "bad timestamp"
		return client.ContainerInspectResult{Container: malformed}, nil
	}
	_, err = p.List(t.Context())
	require.ErrorIs(t, err, sandbox.ErrUnavailable)
}

func TestDockerProviderPassesCancellationToEngine(t *testing.T) {
	for _, tc := range []struct {
		name       string
		newContext func(context.Context) (context.Context, context.CancelFunc)
		want       error
	}{
		{"canceled", context.WithCancel, context.Canceled},
		{"expired", func(ctx context.Context) (context.Context, context.CancelFunc) {
			return context.WithDeadline(ctx, time.Unix(1, 0))
		}, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, engine, spec := providerFixture(t)
			ctx, cancel := tc.newContext(t.Context())
			cancel()
			calls := 0
			engine.inspect = func(ctx context.Context, _ string) (client.ContainerInspectResult, error) {
				calls++
				require.ErrorIs(t, ctx.Err(), tc.want)
				return client.ContainerInspectResult{}, ctx.Err()
			}
			engine.list = func(ctx context.Context, _ client.ContainerListOptions) (client.ContainerListResult, error) {
				calls++
				require.ErrorIs(t, ctx.Err(), tc.want)
				return client.ContainerListResult{}, ctx.Err()
			}
			_, err := p.Create(ctx, spec)
			require.ErrorIs(t, err, tc.want)
			require.ErrorIs(t, p.Start(ctx, spec.ID), tc.want)
			require.ErrorIs(t, p.Stop(ctx, spec.ID), tc.want)
			require.ErrorIs(t, p.Destroy(ctx, spec.ID), tc.want)
			_, err = p.Inspect(ctx, spec.ID)
			require.ErrorIs(t, err, tc.want)
			_, err = p.List(ctx)
			require.ErrorIs(t, err, tc.want)
			require.Equal(t, 6, calls)
		})
	}
}

func TestDockerProviderOperationTimeoutReachesEngine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p, engine, spec := providerFixture(t)
		want := time.Now().Add(p.cfg.Timeout)
		engine.inspect = func(ctx context.Context, _ string) (client.ContainerInspectResult, error) {
			deadline, ok := ctx.Deadline()
			require.True(t, ok)
			require.True(t, deadline.Equal(want))
			<-ctx.Done()
			return client.ContainerInspectResult{}, ctx.Err()
		}
		_, err := p.Inspect(t.Context(), spec.ID)
		require.ErrorIs(t, err, context.DeadlineExceeded)
	})
}
