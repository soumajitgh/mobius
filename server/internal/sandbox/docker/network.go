package docker

import (
	"context"
	"errors"
	"fmt"
	"net/netip"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

const (
	disabledNetworkMode container.NetworkMode = "none"
	labelNetwork                              = "mobius.sandbox.network"
)

func checkNetworkIsolation(host *container.HostConfig, settings *container.NetworkSettings) error {
	return checkNetworkMode(host, settings, disabledNetworkMode)
}

func checkNetworkMode(host *container.HostConfig, settings *container.NetworkSettings, allowed container.NetworkMode) error {
	if host.NetworkMode != allowed || host.PublishAllPorts || len(host.PortBindings) != 0 {
		return fmt.Errorf("%w: Docker container network configuration differs", sandbox.ErrPolicyViolation)
	}
	if settings != nil {
		for name := range settings.Networks {
			if name != string(allowed) {
				return fmt.Errorf("%w: Docker container has an unexpected network", sandbox.ErrPolicyViolation)
			}
		}
		for _, bindings := range settings.Ports {
			if len(bindings) != 0 {
				return fmt.Errorf("%w: Docker container has a published port", sandbox.ErrPolicyViolation)
			}
		}
	}
	return nil
}

func (p *Provider) runnerNetworkName(id string) string {
	return p.containerName(id) + "-runner"
}

func (p *Provider) inspectRunnerNetwork(ctx context.Context, id string, labels map[string]string) (network.Inspect, error) {
	name := p.runnerNetworkName(id)
	result, err := p.engine.NetworkInspect(ctx, name, client.NetworkInspectOptions{})
	if err != nil {
		return network.Inspect{}, engineError(ctx, "inspect Runner network", err)
	}
	n := result.Network
	if n.ID == "" || n.Name != name || n.Driver != "bridge" || n.Scope != "local" ||
		!n.Internal || n.Ingress || n.ConfigOnly || !p.owns(n.Labels, id) ||
		n.Labels[labelNetwork] != string(sandbox.NetworkPrivate) {
		return network.Inspect{}, fmt.Errorf("%w: Docker Runner network ownership or isolation differs", sandbox.ErrPolicyViolation)
	}
	for _, key := range []string{labelManaged, labelDeployment, labelSandbox, labelWorkspace, labelSession, labelGeneration, labelSpec, labelNetwork, labelStorage} {
		if want, ok := labels[key]; ok && n.Labels[key] != want {
			return network.Inspect{}, fmt.Errorf("%w: Docker Runner network specification differs", sandbox.ErrConflict)
		}
	}
	return n, nil
}

func (p *Provider) ensureRunnerNetwork(ctx context.Context, id string, labels map[string]string) (network.Inspect, bool, error) {
	n, err := p.inspectRunnerNetwork(ctx, id, labels)
	if !errors.Is(err, sandbox.ErrNotFound) {
		return n, false, err
	}
	result, err := p.engine.NetworkCreate(ctx, p.runnerNetworkName(id), client.NetworkCreateOptions{
		Driver: "bridge", Scope: "local", Internal: true, Labels: labels,
	})
	if errdefs.IsConflict(err) {
		n, err := p.inspectRunnerNetwork(ctx, id, labels)
		return n, false, err
	}
	if err != nil {
		return network.Inspect{}, false, engineError(ctx, "create Runner network", err)
	}
	n, err = p.inspectRunnerNetwork(ctx, id, labels)
	if err != nil {
		return network.Inspect{}, false, err
	}
	if n.ID != result.ID {
		return network.Inspect{}, false, fmt.Errorf("%w: created Runner network identity differs", sandbox.ErrConflict)
	}
	return n, true, nil
}

func (p *Provider) removeRunnerNetwork(ctx context.Context, networkID string) error {
	_, err := p.engine.NetworkRemove(ctx, networkID, client.NetworkRemoveOptions{})
	if errdefs.IsNotFound(err) {
		return nil
	}
	return engineError(ctx, "remove Runner network", err)
}

func (p *Provider) checkRunnerNetwork(ctx context.Context, item container.InspectResponse) (network.Inspect, error) {
	labels := item.Config.Labels
	n, err := p.inspectRunnerNetwork(ctx, labels[labelSandbox], labels)
	if err != nil {
		return network.Inspect{}, err
	}
	if err := checkNetworkMode(item.HostConfig, item.NetworkSettings, container.NetworkMode(n.Name)); err != nil {
		return network.Inspect{}, err
	}
	if item.NetworkSettings != nil {
		if endpoint := item.NetworkSettings.Networks[n.Name]; endpoint != nil && endpoint.NetworkID != "" && endpoint.NetworkID != n.ID {
			return network.Inspect{}, fmt.Errorf("%w: Docker Runner network attachment differs", sandbox.ErrPolicyViolation)
		}
	}
	return n, nil
}

func runnerIP(item container.InspectResponse, n network.Inspect) (netip.Addr, error) {
	if item.NetworkSettings != nil {
		endpoint := item.NetworkSettings.Networks[n.Name]
		if endpoint != nil && endpoint.NetworkID == n.ID && endpoint.IPAddress.Is4() && endpoint.IPAddress.IsPrivate() {
			member := n.Containers[item.ID]
			if member.EndpointID != "" && member.EndpointID == endpoint.EndpointID {
				for _, config := range n.IPAM.Config {
					if config.Subnet.Contains(endpoint.IPAddress) && config.Gateway != endpoint.IPAddress {
						return endpoint.IPAddress, nil
					}
				}
			}
		}
	}
	return netip.Addr{}, fmt.Errorf("%w: Docker did not report a verified private Runner address", sandbox.ErrUnavailable)
}
