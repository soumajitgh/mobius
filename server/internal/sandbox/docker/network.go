package docker

import (
	"fmt"

	"github.com/moby/moby/api/types/container"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

const disabledNetworkMode container.NetworkMode = "none"

func checkNetworkIsolation(host *container.HostConfig, settings *container.NetworkSettings) error {
	if host.NetworkMode != disabledNetworkMode || host.PublishAllPorts || len(host.PortBindings) != 0 {
		return fmt.Errorf("%w: Docker container network configuration differs", sandbox.ErrPolicyViolation)
	}
	if settings != nil {
		for name := range settings.Networks {
			if name != string(disabledNetworkMode) {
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
