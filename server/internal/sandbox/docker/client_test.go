package docker

import (
	"context"
	"testing"

	"github.com/containerd/errdefs"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/require"
)

// fakeEngine fails on unexpected calls. Each test supplies only the responses
// it needs, without reproducing Docker's lifecycle or isolation behavior.
type fakeEngine struct {
	t              *testing.T
	ping           func(context.Context, client.PingOptions) (client.PingResult, error)
	info           func(context.Context) (client.SystemInfoResult, error)
	close          func() error
	inspect        func(context.Context, string) (client.ContainerInspectResult, error)
	list           func(context.Context, client.ContainerListOptions) (client.ContainerListResult, error)
	create         func(context.Context, client.ContainerCreateOptions) (client.ContainerCreateResult, error)
	start          func(context.Context, string) error
	stop           func(context.Context, string, client.ContainerStopOptions) error
	remove         func(context.Context, string, client.ContainerRemoveOptions) error
	image          func(context.Context, string, ...client.ImageInspectOption) (client.ImageInspectResult, error)
	networkCreate  func(context.Context, string, client.NetworkCreateOptions) (client.NetworkCreateResult, error)
	networkInspect func(context.Context, string) (client.NetworkInspectResult, error)
	networkRemove  func(context.Context, string) (client.NetworkRemoveResult, error)
	volume         func(context.Context, string) (client.VolumeInspectResult, error)
}

var _ engineClient = (*fakeEngine)(nil)

func (f *fakeEngine) Ping(ctx context.Context, options client.PingOptions) (client.PingResult, error) {
	require.NotNil(f.t, f.ping, "unexpected Ping")
	return f.ping(ctx, options)
}

func (f *fakeEngine) Info(ctx context.Context, _ client.InfoOptions) (client.SystemInfoResult, error) {
	require.NotNil(f.t, f.info, "unexpected Info")
	return f.info(ctx)
}

func (f *fakeEngine) Close() error {
	require.NotNil(f.t, f.close, "unexpected Close")
	return f.close()
}

func (f *fakeEngine) ContainerInspect(ctx context.Context, id string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	require.NotNil(f.t, f.inspect, "unexpected ContainerInspect of %q", id)
	return f.inspect(ctx, id)
}

func (f *fakeEngine) ContainerList(ctx context.Context, options client.ContainerListOptions) (client.ContainerListResult, error) {
	require.NotNil(f.t, f.list, "unexpected ContainerList")
	return f.list(ctx, options)
}

func (f *fakeEngine) ContainerCreate(ctx context.Context, options client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
	require.NotNil(f.t, f.create, "unexpected ContainerCreate")
	return f.create(ctx, options)
}

func (f *fakeEngine) ContainerStart(ctx context.Context, id string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
	require.NotNil(f.t, f.start, "unexpected ContainerStart of %q", id)
	return client.ContainerStartResult{}, f.start(ctx, id)
}

func (f *fakeEngine) ContainerStop(ctx context.Context, id string, options client.ContainerStopOptions) (client.ContainerStopResult, error) {
	require.NotNil(f.t, f.stop, "unexpected ContainerStop of %q", id)
	return client.ContainerStopResult{}, f.stop(ctx, id, options)
}

func (f *fakeEngine) ContainerRemove(ctx context.Context, id string, options client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	require.NotNil(f.t, f.remove, "unexpected ContainerRemove of %q", id)
	return client.ContainerRemoveResult{}, f.remove(ctx, id, options)
}

func (f *fakeEngine) ImageInspect(ctx context.Context, image string, options ...client.ImageInspectOption) (client.ImageInspectResult, error) {
	require.NotNil(f.t, f.image, "unexpected ImageInspect of %q", image)
	return f.image(ctx, image, options...)
}

func (f *fakeEngine) VolumeInspect(ctx context.Context, name string, _ client.VolumeInspectOptions) (client.VolumeInspectResult, error) {
	require.NotNil(f.t, f.volume, "unexpected VolumeInspect of %q", name)
	return f.volume(ctx, name)
}

func (f *fakeEngine) NetworkCreate(ctx context.Context, name string, opts client.NetworkCreateOptions) (client.NetworkCreateResult, error) {
	require.NotNil(f.t, f.networkCreate, "unexpected NetworkCreate")
	return f.networkCreate(ctx, name, opts)
}

func (f *fakeEngine) NetworkInspect(ctx context.Context, name string, _ client.NetworkInspectOptions) (client.NetworkInspectResult, error) {
	if f.networkInspect == nil {
		return client.NetworkInspectResult{}, errdefs.ErrNotFound
	}
	return f.networkInspect(ctx, name)
}

func (f *fakeEngine) NetworkRemove(ctx context.Context, id string, _ client.NetworkRemoveOptions) (client.NetworkRemoveResult, error) {
	require.NotNil(f.t, f.networkRemove, "unexpected NetworkRemove")
	return f.networkRemove(ctx, id)
}
