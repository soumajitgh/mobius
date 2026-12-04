package docker

import (
	"testing"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestDockerDisabledNetworkCreateOptions(t *testing.T) {
	p, _, spec := providerFixture(t)
	opts := p.createOptions(spec, spec.Image, nil, container.Resources{})
	require.Equal(t, container.NetworkMode("none"), opts.HostConfig.NetworkMode)
	require.Nil(t, opts.NetworkingConfig)
	require.False(t, opts.HostConfig.PublishAllPorts)
	require.Empty(t, opts.HostConfig.PortBindings)
	require.Empty(t, opts.Config.ExposedPorts)

	spec.Network = sandbox.NetworkRestricted
	_, err := p.Create(t.Context(), spec)
	require.ErrorIs(t, err, sandbox.ErrUnsupported)

	spec.Network = "public"
	_, err = p.Create(t.Context(), spec)
	require.ErrorIs(t, err, sandbox.ErrInvalidSpec)
}

func TestDockerNetworkConfigIsolation(t *testing.T) {
	port, err := network.ParsePort("8080/tcp")
	require.NoError(t, err)

	for _, tc := range []struct {
		name     string
		host     container.HostConfig
		settings *container.NetworkSettings
		want     error
	}{
		{name: "network disabled", host: container.HostConfig{NetworkMode: "none"}},
		{
			name: "only built-in none with unpublished image port",
			host: container.HostConfig{NetworkMode: "none"},
			settings: &container.NetworkSettings{
				Networks: map[string]*network.EndpointSettings{"none": {}},
				Ports:    network.PortMap{port: nil},
			},
		},
		{name: "host network", host: container.HostConfig{NetworkMode: "host"}, want: sandbox.ErrPolicyViolation},
		{name: "shared namespace", host: container.HostConfig{NetworkMode: "container:other"}, want: sandbox.ErrPolicyViolation},
		{name: "publish all ports", host: container.HostConfig{NetworkMode: "none", PublishAllPorts: true}, want: sandbox.ErrPolicyViolation},
		{
			name: "explicit port",
			host: container.HostConfig{NetworkMode: "none", PortBindings: network.PortMap{port: {{HostPort: "8080"}}}},
			want: sandbox.ErrPolicyViolation,
		},
		{
			name: "invalid port range",
			host: container.HostConfig{NetworkMode: "none", PortBindings: network.PortMap{port: {{HostPort: "9000-8000"}}}},
			want: sandbox.ErrPolicyViolation,
		},
		{
			name:     "unexpected published port observed by Docker",
			host:     container.HostConfig{NetworkMode: "none"},
			settings: &container.NetworkSettings{Ports: network.PortMap{port: {{HostPort: "8080"}}}},
			want:     sandbox.ErrPolicyViolation,
		},
		{
			name:     "foreign network attachment",
			host:     container.HostConfig{NetworkMode: "none"},
			settings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{"none": {}, "foreign": {}}},
			want:     sandbox.ErrPolicyViolation,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			require.ErrorIs(t, checkNetworkIsolation(&tc.host, tc.settings), tc.want)
		})
	}
}
