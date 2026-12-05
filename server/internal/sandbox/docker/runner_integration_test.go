//go:build integration

package docker

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/netip"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	runnerclient "github.com/soumajitgh/mobius/server/runner/client"
	"github.com/stretchr/testify/require"
)

func TestDockerRunnerStopsManagedProcess(t *testing.T) {
	binaryPath := os.Getenv("MOBIUS_RUNNER_TEST_BINARY")
	if binaryPath == "" {
		t.Skip("run via make test-sandbox-integration to compile the Runner test binary")
	}
	f := dockerFixture(t)
	p := f.Provider.(*Provider)
	p.cfg.StopGrace = 5 * time.Second
	spec := f.NewSpec(t)
	opts := p.createOptions(spec, f.Image, f.Labels(), container.Resources{})
	p.runnerOptions(&opts, spec, network.Inspect{})
	// Only the test executable can launch the managed child. Keep the real
	// sandbox user, init, mounts, network policy and signal configuration.
	const binary = "runner-sandbox-integration.test"
	opts.Config.Cmd = []string{"/opt/mobius/" + binary, "-test.run=^TestRunnerDockerSupervisor$", "-test.v", "-test.timeout=20s"}
	opts.Config.Env = append(opts.Config.Env, "MOBIUS_TEST_RUNNER_DOCKER=1")

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	box, err := f.Engine.ContainerCreate(ctx, opts)
	require.NoError(t, err)
	file, err := os.Open(binaryPath)
	require.NoError(t, err)
	defer file.Close()
	info, err := file.Stat()
	require.NoError(t, err)
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	require.NoError(t, writer.WriteHeader(&tar.Header{Name: binary, Mode: 0o555, Size: info.Size()}))
	_, err = io.Copy(writer, file)
	require.NoError(t, err)
	require.NoError(t, writer.Close())
	_, err = f.Engine.CopyToContainer(ctx, box.ID, client.CopyToContainerOptions{DestinationPath: "/opt/mobius", Content: &archive})
	require.NoError(t, err)
	_, err = f.Engine.ContainerStart(ctx, box.ID, client.ContainerStartOptions{})
	require.NoError(t, err)

	logs := func() string {
		t.Helper()
		stream, err := f.Engine.ContainerLogs(ctx, box.ID, client.ContainerLogsOptions{ShowStdout: true, ShowStderr: true})
		require.NoError(t, err)
		defer stream.Close()
		var output bytes.Buffer
		_, err = stdcopy.StdCopy(&output, &output, stream)
		require.NoError(t, err)
		return output.String()
	}
	var output string
	readyDeadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(readyDeadline) {
		output = logs()
		if strings.Contains(output, "phase3 child is ready") || strings.Contains(output, "--- FAIL:") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	require.Contains(t, output, "phase3 child is ready")
	grace := int(p.cfg.StopGrace / time.Second)
	_, err = f.Engine.ContainerStop(ctx, box.ID, client.ContainerStopOptions{Timeout: &grace})
	require.NoError(t, err)
	output = logs()
	require.Zero(t, f.Wait(t, ctx, box.ID), "%s", output)
	require.Contains(t, output, "phase3 child terminated")
}

func TestDockerRunnerProvision(t *testing.T) {
	callerName := os.Getenv("MOBIUS_RUNNER_TEST_CALLER")
	if callerName == "" && runtime.GOOS != "linux" {
		t.Skip("run via make test-sandbox-integration for a caller on the private Docker network")
	}
	secret := uuid.NewString()
	t.Setenv("MOBIUS_SECRET_TOKEN", secret)
	f := dockerFixture(t)
	p := f.Provider.(*Provider)
	caller := &runnerTestCaller{Provider: p, engine: f.Engine, name: callerName}
	registry := &sandbox.Registry{}
	require.NoError(t, registry.Register(caller))
	service, err := sandbox.NewService(registry, f.Config.Policy(), 20*time.Second, nil)
	require.NoError(t, err)

	first := f.NewSpec(t)
	first.Network = sandbox.NetworkPrivate
	first.Generation = 2
	second := f.NewSpec(t)
	second.Network = sandbox.NetworkPrivate
	second.Generation = 3
	failed := f.NewSpec(t)
	failed.Network = sandbox.NetworkPrivate
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		for _, spec := range []sandbox.SandboxSpec{first, second, failed} {
			if err := caller.disconnect(ctx, spec.ID); err != nil {
				t.Errorf("disconnect trusted test caller: %v", err)
			}
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()

	provision := func(spec sandbox.SandboxSpec) (*sandbox.Runtime, netip.AddrPort, string) {
		t.Helper()
		box, err := service.Provision(ctx, p.Name(), spec)
		require.NoError(t, err)
		require.Equal(t, sandbox.StateRunning, box.State)
		require.NotNil(t, box.StartedAt)
		item := inspectDocker(t, f, box.ExternalID)
		require.NoError(t, p.checkIsolation(ctx, item))
		require.Empty(t, item.HostConfig.PortBindings)
		require.False(t, item.HostConfig.PublishAllPorts)
		require.Equal(t, "10001:10001", item.Config.User)
		for _, env := range item.Config.Env {
			require.NotContains(t, env, "MOBIUS_SECRET_TOKEN")
			require.NotContains(t, env, secret)
		}
		addr, token, err := p.RunnerConnection(ctx, spec, box)
		require.NoError(t, err)
		require.Equal(t, "http://"+addr.String(), box.Endpoint)
		return box, addr, token
	}

	caller.wrongToken = true
	_, err = service.Provision(ctx, p.Name(), failed)
	var authError *runnerclient.ResponseError
	require.ErrorAs(t, err, &authError)
	require.Equal(t, http.StatusUnauthorized, authError.Status)
	_, err = p.Inspect(ctx, failed.ID)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	_, err = p.inspectRunnerNetwork(ctx, failed.ID, nil)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	requireDockerVolumes(t, f, failed.Storage)

	caller.wrongToken = false
	box1, addr1, token1 := provision(first)
	box2, addr2, token2 := provision(second)
	require.True(t, token1 != token2, "different generations must have different credentials")
	require.NotEqual(t, addr1, addr2)
	again, err := service.Provision(ctx, p.Name(), first)
	require.NoError(t, err)
	require.Equal(t, box1.ExternalID, again.ExternalID)
	_, againToken, err := p.RunnerConnection(ctx, first, again)
	require.NoError(t, err)
	require.True(t, token1 == againToken, "idempotent provisioning must reuse the credential")

	c, err := runnerclient.New(addr1, token1, time.Second)
	require.NoError(t, err)
	require.NoError(t, c.Health(ctx))
	require.NoError(t, c.Verify(ctx, first.ID, first.Generation))
	require.ErrorIs(t, c.Verify(ctx, first.ID, second.Generation), runnerclient.ErrIdentity)
	wrong, err := runnerclient.New(addr2, token1, time.Second)
	require.NoError(t, err)
	var response *runnerclient.ResponseError
	require.ErrorAs(t, wrong.Health(ctx), &response)
	require.Equal(t, http.StatusUnauthorized, response.Status)
	exit, _ := execDocker(t, f, box1.ExternalID, "curl", "--silent", "--connect-timeout", "1", "http://"+addr2.String())
	require.Contains(t, []int{7, 28}, exit, "peer sandbox must be unreachable")

	for _, entry := range []struct {
		spec sandbox.SandboxSpec
		box  *sandbox.Runtime
	}{{first, box1}, {second, box2}} {
		require.NoError(t, service.Stop(ctx, p.Name(), entry.spec.ID))
		stopped := inspectDocker(t, f, entry.box.ExternalID)
		require.Equal(t, container.StateExited, stopped.State.Status)
		require.Zero(t, stopped.State.ExitCode, "Runner should exit cleanly on SIGTERM")
		require.NoError(t, caller.disconnect(ctx, entry.spec.ID))
		require.NoError(t, service.Destroy(ctx, p.Name(), entry.spec.ID))
		_, err := p.inspectRunnerNetwork(ctx, entry.spec.ID, nil)
		require.ErrorIs(t, err, sandbox.ErrNotFound)
		requireDockerVolumes(t, f, entry.spec.Storage)
	}
}

// On Docker Desktop the integration test can run inside a trusted caller
// container attached to each test bridge. Linux host callers use direct routing.
type runnerTestCaller struct {
	*Provider
	engine     *client.Client
	name       string
	wrongToken bool
}

func (c *runnerTestCaller) RunnerConnection(ctx context.Context, spec sandbox.SandboxSpec, runtime *sandbox.Runtime) (netip.AddrPort, string, error) {
	addr, token, err := c.Provider.RunnerConnection(ctx, spec, runtime)
	if err != nil {
		return netip.AddrPort{}, "", err
	}
	if c.wrongToken {
		token = "wrong_test_credential"
	}
	if c.name == "" {
		return addr, token, nil
	}
	bridge, err := c.inspectRunnerNetwork(ctx, spec.ID, nil)
	if err != nil {
		return netip.AddrPort{}, "", err
	}
	item, err := c.engine.ContainerInspect(ctx, c.name, client.ContainerInspectOptions{})
	if err != nil {
		return netip.AddrPort{}, "", err
	}
	if item.Container.NetworkSettings.Networks[bridge.Name] == nil {
		if _, err := c.engine.NetworkConnect(ctx, bridge.ID, client.NetworkConnectOptions{Container: c.name}); err != nil {
			return netip.AddrPort{}, "", err
		}
	}
	return addr, token, nil
}

func (c *runnerTestCaller) DestroyRunner(ctx context.Context, spec sandbox.SandboxSpec, runtime *sandbox.Runtime) error {
	if err := c.disconnect(ctx, spec.ID); err != nil {
		return err
	}
	return c.Provider.DestroyRunner(ctx, spec, runtime)
}

func (c *runnerTestCaller) disconnect(ctx context.Context, sandboxID string) error {
	if c.name == "" {
		return nil
	}
	bridge, err := c.engine.NetworkInspect(ctx, c.runnerNetworkName(sandboxID), client.NetworkInspectOptions{})
	if errdefs.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	item, err := c.engine.ContainerInspect(ctx, c.name, client.ContainerInspectOptions{})
	if err != nil {
		return err
	}
	if _, attached := bridge.Network.Containers[item.Container.ID]; !attached {
		return nil
	}
	_, err = c.engine.NetworkDisconnect(ctx, bridge.Network.ID, client.NetworkDisconnectOptions{Container: c.name})
	return err
}
