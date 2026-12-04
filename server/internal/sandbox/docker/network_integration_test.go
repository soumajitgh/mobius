//go:build integration

package docker

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/tests/testutil"
	"github.com/stretchr/testify/require"
)

const probePort = "18080"

func TestDockerNetworkIsolation(t *testing.T) {
	f := dockerFixture(t)
	spec, peerSpec := f.NewSpec(t), f.NewSpec(t)
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()

	restricted := spec
	restricted.Network = sandbox.NetworkRestricted
	_, err := f.Provider.Create(ctx, restricted)
	require.ErrorIs(t, err, sandbox.ErrUnsupported)
	restricted.Network = "public"
	_, err = f.Provider.Create(ctx, restricted)
	require.ErrorIs(t, err, sandbox.ErrInvalidSpec)
	requireDockerInventory(t, f)
	nets, err := f.Engine.NetworkList(ctx, client.NetworkListOptions{
		Filters: make(client.Filters).Add("label", labelDeployment+"="+f.DeploymentID),
	})
	require.NoError(t, err)
	require.Empty(t, nets.Items)

	isolated := createDockerSandbox(t, f, spec, true)
	peer := createDockerSandbox(t, f, peerSpec, true)
	item := inspectDocker(t, f, isolated.ExternalID)
	require.Equal(t, container.NetworkMode("none"), item.HostConfig.NetworkMode)
	require.NoError(t, checkNetworkIsolation(item.HostConfig, item.NetworkSettings))
	require.Empty(t, item.HostConfig.PortBindings)
	require.Empty(t, isolated.Endpoint)
	runDocker(t, f, isolated.ExternalID, "sh", "-ec", `
		links=$(ip -o link show up | cut -d: -f2 | tr -d ' ')
		ipv4=$(ip route show default)
		ipv6=$(ip -6 route show default)
		printf 'Active interfaces: %s\nIPv4 default: %s\nIPv6 default: %s\n' "$links" "$ipv4" "$ipv6"
		test "$links" = lo
		test -z "$ipv4"
		test -z "$ipv6"
	`)

	// Anchor the host probe to a real, local test listener.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	host := server.Listener.Addr().(*net.TCPAddr)
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
	require.NoError(t, err)
	response, err := server.Client().Do(request)
	require.NoError(t, err)
	require.NoError(t, response.Body.Close())
	require.Equal(t, http.StatusNoContent, response.StatusCode)

	startDockerProbeServer(t, f, peer.ExternalID, "127.0.0.1")
	requireDockerProbeReachable(t, f, peer.ExternalID, "127.0.0.1", probePort)

	// The private bridge gives the sandbox a known off-loopback destination.
	// No probe uses a public address or publishes a Docker port.
	name := f.DeploymentID + "-probe-bridge"
	_, err = f.Engine.NetworkCreate(ctx, name, client.NetworkCreateOptions{Driver: "bridge", Internal: true, Labels: f.Labels()})
	require.NoError(t, err)
	probe, err := f.Engine.ContainerCreate(ctx, client.ContainerCreateOptions{
		Name: f.DeploymentID + "-probe", Platform: &f.Platform,
		Config:     &container.Config{Image: f.Image, Labels: f.Labels(), Cmd: []string{"sleep", "infinity"}},
		HostConfig: &container.HostConfig{NetworkMode: container.NetworkMode(name)},
	})
	require.NoError(t, err)
	_, err = f.Engine.ContainerStart(ctx, probe.ID, client.ContainerStartOptions{})
	require.NoError(t, err)
	endpoint := inspectDocker(t, f, probe.ID).NetworkSettings.Networks[name]
	require.NotNil(t, endpoint)
	require.NotEmpty(t, endpoint.IPAddress)
	startDockerProbeServer(t, f, probe.ID, endpoint.IPAddress.String())
	requireDockerProbeReachable(t, f, probe.ID, endpoint.IPAddress.String(), probePort)

	for _, target := range []struct{ name, ip, port string }{
		{"host listener", host.IP.String(), strconv.Itoa(host.Port)},
		{"peer sandbox", "127.0.0.1", probePort},
		{"private bridge", endpoint.IPAddress.String(), probePort},
	} {
		t.Run(target.name, func(t *testing.T) {
			runDocker(t, f, isolated.ExternalID, "python3", "-c", `
import errno, socket, sys

try:
    with socket.create_connection((sys.argv[1], int(sys.argv[2])), timeout=1):
        raise AssertionError("unexpected connection")
except TimeoutError:
    pass
except OSError as error:
    assert error.errno in (errno.ENETUNREACH, errno.EHOSTUNREACH, errno.ECONNREFUSED), error
`, target.ip, target.port)
		})
	}
}

func startDockerProbeServer(t *testing.T, f *testutil.DockerFixture, id, address string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	exec, err := f.Engine.ExecCreate(ctx, id, client.ExecCreateOptions{
		Cmd: []string{"python3", "-c", `
import signal, socketserver, sys

signal.alarm(30)
with socketserver.TCPServer((sys.argv[1], int(sys.argv[2])), socketserver.BaseRequestHandler) as server:
    server.serve_forever()
`, address, probePort},
	})
	require.NoError(t, err)
	_, err = f.Engine.ExecStart(ctx, exec.ID, client.ExecStartOptions{Detach: true})
	require.NoError(t, err)
}

func requireDockerProbeReachable(t *testing.T, f *testutil.DockerFixture, id, address, port string) {
	t.Helper()
	runDocker(t, f, id, "python3", "-c", `
import socket, sys, time

for attempt in range(30):
    try:
        with socket.create_connection((sys.argv[1], int(sys.argv[2])), timeout=0.1):
            break
    except ConnectionRefusedError:
        time.sleep(0.05)
else:
    raise AssertionError("test listener never became reachable")
`, address, port)
}
