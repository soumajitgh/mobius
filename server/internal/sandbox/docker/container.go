package docker

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

const (
	sandboxUser      = "10001:10001"
	nanoPerMillicore = 1_000_000
)

func (p *Provider) Create(ctx context.Context, spec sandbox.SandboxSpec) (*sandbox.Runtime, error) {
	runtime, _, err := p.create(ctx, spec)
	return runtime, err
}

func (p *Provider) create(ctx context.Context, spec sandbox.SandboxSpec) (*sandbox.Runtime, bool, error) {
	return p.createRecorded(ctx, spec, nil)
}

func (p *Provider) createRecorded(ctx context.Context, spec sandbox.SandboxSpec, beforeDispatch func(context.Context) error) (*sandbox.Runtime, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	spec, err := p.cfg.Policy().Apply(spec)
	if err != nil {
		return nil, false, err
	}
	if spec.Network == sandbox.NetworkRestricted {
		return nil, false, fmt.Errorf("%w: Docker provider cannot enforce restricted egress", sandbox.ErrUnsupported)
	}
	if spec.Storage.Mode == "" && spec.Storage.WorkspaceRef == spec.Storage.SessionStateRef {
		return nil, false, fmt.Errorf("%w: workspace and session storage must be distinct", sandbox.ErrInvalidSpec)
	}
	resources, err := p.resources(spec.Resources)
	if err != nil {
		return nil, false, err
	}
	data, err := json.Marshal(struct {
		Spec     sandbox.SandboxSpec
		Platform string
		Nofile   int64
	}{spec, p.cfg.Platform, p.cfg.Nofile})
	if err != nil {
		return nil, false, fmt.Errorf("encode Docker sandbox configuration: %w", err)
	}
	labels := p.labels(spec, fmt.Sprintf("%x", sha256.Sum256(data)))
	if spec.Network == sandbox.NetworkPrivate {
		labels[labelNetwork] = string(spec.Network)
	}
	existing, err := p.existing(ctx, spec, labels, resources)
	if existing != nil || err != nil {
		if err == nil && beforeDispatch != nil {
			err = beforeDispatch(ctx)
		}
		return existing, false, err
	}

	mounts, err := p.mounts(ctx, spec)
	if err != nil {
		return nil, false, err
	}
	image, err := p.engine.ImageInspect(ctx, spec.Image, client.ImageInspectWithPlatform(&p.platform))
	if err != nil {
		return nil, false, engineError(ctx, "inspect approved image", err)
	}
	if image.Os != p.platform.OS || image.Architecture != p.platform.Architecture || image.ID == "" || image.Config == nil {
		return nil, false, fmt.Errorf("%w: approved image does not match the configured platform", sandbox.ErrInvalidSpec)
	}
	if len(image.Config.Volumes) != 0 {
		return nil, false, fmt.Errorf("%w: approved image declares implicit volume mounts", sandbox.ErrPolicyViolation)
	}
	for _, env := range image.Config.Env {
		if name, _, _ := strings.Cut(env, "="); name == "MOBIUS_SECRET_TOKEN" {
			return nil, false, fmt.Errorf("%w: approved image declares a control-plane credential", sandbox.ErrPolicyViolation)
		}
	}
	// The containerd image store reports the selected manifest as Image.ID,
	// but only the indexed image reference is guaranteed to resolve by name.
	imageRef := image.ID
	if len(image.RepoDigests) > 0 {
		imageRef = image.RepoDigests[0]
	}

	if beforeDispatch != nil {
		if err := beforeDispatch(ctx); err != nil {
			return nil, false, err
		}
	}
	var bridge network.Inspect
	var createdBridge bool
	if spec.Network == sandbox.NetworkPrivate {
		bridge, createdBridge, err = p.ensureRunnerNetwork(ctx, spec.ID, labels)
		if err != nil {
			return nil, false, err
		}
	}
	opts := p.createOptions(spec, imageRef, labels, resources)
	opts.HostConfig.Mounts = mounts
	p.runnerOptions(&opts, spec, bridge)
	result, err := p.engine.ContainerCreate(ctx, opts)
	if errdefs.IsConflict(err) {
		runtime, err := p.resolveCreateConflict(ctx, spec, labels, resources, err)
		return runtime, false, err
	}
	if err != nil {
		cause := engineError(ctx, "create container", err)
		// An indeterminate create can be recovered by name on retry.
		if errdefs.IsInvalidArgument(err) || errdefs.IsNotFound(err) || errdefs.IsFailedPrecondition(err) {
			if createdBridge {
				if cleanup := p.removeRunnerNetwork(ctx, bridge.ID); cleanup != nil {
					return nil, false, errors.Join(cause, cleanup)
				}
			}
			if beforeDispatch != nil && createdBridge {
				cause = errors.Join(cause, sandbox.ErrCreateRejected)
			}
		}
		return nil, false, cause
	}

	item, err := p.inspectContainer(ctx, result.ID)
	if err != nil {
		return nil, false, err
	}
	if item.ID != result.ID || !p.ownsContainer(item, spec.ID) {
		return nil, false, fmt.Errorf("%w: created Docker container ownership mismatch", sandbox.ErrPolicyViolation)
	}
	if err := p.checkCreated(ctx, item, spec, labels, resources); err != nil {
		// Cleanup only a confirmed unusable container created by this call.
		if errors.Is(err, sandbox.ErrPolicyViolation) || errors.Is(err, sandbox.ErrUnsupported) {
			_, removeErr := p.engine.ContainerRemove(ctx, item.ID, client.ContainerRemoveOptions{})
			if removeErr != nil && !errdefs.IsNotFound(removeErr) {
				err = errors.Join(err, engineError(ctx, "remove unusable container", removeErr))
			} else if createdBridge {
				err = errors.Join(err, p.removeRunnerNetwork(ctx, bridge.ID))
			}
		}
		return nil, false, err
	}
	runtime, err := p.runtime(item)
	return runtime, err == nil, err
}

func (p *Provider) createOptions(spec sandbox.SandboxSpec, imageRef string, labels map[string]string, resources container.Resources) client.ContainerCreateOptions {
	initEnabled := true
	return client.ContainerCreateOptions{
		Name:     p.containerName(spec.ID),
		Platform: &p.platform,
		Config: &container.Config{
			Image:      imageRef,
			User:       sandboxUser,
			WorkingDir: workspacePath,
			Env:        []string{"HOME=" + sessionPath},
			Labels:     labels,
			StopSignal: "SIGTERM",
		},
		HostConfig: &container.HostConfig{
			Init:          &initEnabled,
			RestartPolicy: container.RestartPolicy{Name: container.RestartPolicyDisabled},
			NetworkMode:   disabledNetworkMode,
			CapDrop:       []string{"ALL"},
			SecurityOpt:   []string{"no-new-privileges=true"},
			Mounts:        storageMounts(spec.Storage),
			Resources:     resources,
		},
	}
}

func (p *Provider) resolveCreateConflict(ctx context.Context, spec sandbox.SandboxSpec, labels map[string]string, resources container.Resources, cause error) (*sandbox.Runtime, error) {
	// Engine reserves the name before a concurrent create becomes inspectable.
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	retry := time.NewTicker(25 * time.Millisecond)
	defer retry.Stop()
	for {
		existing, err := p.existing(ctx, spec, labels, resources)
		if existing != nil || err != nil {
			return existing, err
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-deadline.C:
			return nil, dockerError{"create container", sandbox.ErrConflict, cause}
		case <-retry.C:
		}
	}
}

func (p *Provider) existing(ctx context.Context, spec sandbox.SandboxSpec, labels map[string]string, resources container.Resources) (*sandbox.Runtime, error) {
	item, err := p.lookup(ctx, spec.ID)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil, nil
	}
	if errors.Is(err, sandbox.ErrPolicyViolation) {
		return nil, fmt.Errorf("%w: Docker container name belongs to a different resource", sandbox.ErrConflict)
	}
	if err != nil {
		return nil, err
	}
	if err := p.checkCreated(ctx, item, spec, labels, resources); err != nil {
		return nil, err
	}
	return p.runtime(item)
}

func (p *Provider) checkCreated(ctx context.Context, item container.InspectResponse, spec sandbox.SandboxSpec, labels map[string]string, resources container.Resources) error {
	for key, expected := range labels {
		if item.Config.Labels[key] != expected {
			return fmt.Errorf("%w: Docker container specification differs", sandbox.ErrConflict)
		}
	}
	if err := p.checkIsolation(ctx, item); err != nil {
		return err
	}
	configured := item.HostConfig.Resources
	if (resources.NanoCPUs > 0 && configured.NanoCPUs != resources.NanoCPUs) ||
		(resources.Memory > 0 && configured.Memory != resources.Memory) ||
		(resources.PidsLimit != nil && (configured.PidsLimit == nil || *configured.PidsLimit != *resources.PidsLimit)) {
		return fmt.Errorf("%w: Docker Engine did not apply the requested resource limits", sandbox.ErrUnsupported)
	}
	return p.checkStorage(ctx, item, spec)
}

func checkIsolation(item container.InspectResponse) error {
	if err := checkContainerIsolation(item); err != nil {
		return err
	}
	return checkNetworkIsolation(item.HostConfig, item.NetworkSettings)
}

func (p *Provider) checkIsolation(ctx context.Context, item container.InspectResponse) error {
	if item.Config.Labels[labelNetwork] != string(sandbox.NetworkPrivate) {
		return checkIsolation(item)
	}
	if err := checkContainerIsolation(item); err != nil {
		return err
	}
	if _, err := runnerCredential(item); err != nil {
		return err
	}
	_, err := p.checkRunnerNetwork(ctx, item)
	return err
}

func checkContainerIsolation(item container.InspectResponse) error {
	host := item.HostConfig
	if host == nil || item.Config == nil || item.Config.User != sandboxUser || item.Config.WorkingDir != workspacePath ||
		host.Privileged || len(host.CapAdd) != 0 || !slices.Contains(host.CapDrop, "ALL") ||
		!slices.Contains(host.SecurityOpt, "no-new-privileges=true") ||
		host.Init == nil || !*host.Init || host.AutoRemove || !host.RestartPolicy.IsNone() ||
		host.PidMode.IsHost() || host.IpcMode.IsHost() || len(host.Devices) != 0 || len(host.DeviceRequests) != 0 ||
		len(host.Binds) != 0 || len(host.VolumesFrom) != 0 {
		return fmt.Errorf("%w: Docker container isolation settings differ", sandbox.ErrPolicyViolation)
	}
	return nil
}

func (p *Provider) resources(limits sandbox.ResourceLimits) (container.Resources, error) {
	if limits.CPUMillicores > math.MaxInt64/nanoPerMillicore {
		return container.Resources{}, fmt.Errorf("%w: CPU limit overflows Docker units", sandbox.ErrInvalidSpec)
	}
	if (limits.CPUMillicores > 0 && !p.cpuLimit) || (limits.MemoryBytes > 0 && !p.memLimit) ||
		(limits.PIDsLimit > 0 && !p.pidLimit) {
		return container.Resources{}, fmt.Errorf("%w: Docker Engine cannot enforce the requested resource limits", sandbox.ErrUnsupported)
	}
	resources := container.Resources{
		NanoCPUs: limits.CPUMillicores * nanoPerMillicore,
		Memory:   limits.MemoryBytes,
		Ulimits:  []*container.Ulimit{{Name: "nofile", Soft: p.cfg.Nofile, Hard: p.cfg.Nofile}},
	}
	if limits.PIDsLimit > 0 {
		resources.PidsLimit = &limits.PIDsLimit
	}
	return resources, nil
}

func (p *Provider) Start(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	item, err := p.lookup(ctx, id)
	if err != nil {
		return err
	}
	if err := p.checkIsolation(ctx, item); err != nil {
		return err
	}
	if err := p.checkStartStorage(ctx, item); err != nil {
		return err
	}
	if item.State == nil {
		return fmt.Errorf("%w: Docker Engine did not report container state", sandbox.ErrUnavailable)
	}
	switch item.State.Status {
	case container.StateRunning:
		return nil
	case container.StateCreated, container.StateExited:
	default:
		return fmt.Errorf("%w: Docker container cannot be started in its current state", sandbox.ErrInvalidState)
	}
	_, err = p.engine.ContainerStart(ctx, item.ID, client.ContainerStartOptions{})
	return engineError(ctx, "start container", err)
}

func (p *Provider) Stop(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	item, err := p.lookup(ctx, id)
	if err != nil {
		return err
	}
	return p.stopContainer(ctx, item)
}

func (p *Provider) stopContainer(ctx context.Context, item container.InspectResponse) error {
	if item.State != nil {
		switch item.State.Status {
		case container.StateCreated, container.StateExited, container.StateDead:
			return nil
		}
	}
	grace := int(p.cfg.StopGrace / time.Second)
	_, err := p.engine.ContainerStop(ctx, item.ID, client.ContainerStopOptions{Timeout: &grace})
	return engineError(ctx, "stop container", err)
}

func (p *Provider) Destroy(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	item, err := p.lookup(ctx, id)
	if errors.Is(err, sandbox.ErrNotFound) {
		return p.removeOrphanRunnerNetwork(ctx, id, 0)
	}
	if err != nil {
		return err
	}
	return p.destroy(ctx, item)
}

func (p *Provider) destroy(ctx context.Context, item container.InspectResponse) error {
	if err := p.stopContainer(ctx, item); err != nil {
		if !errors.Is(err, sandbox.ErrNotFound) {
			return err
		}
	} else if _, err := p.engine.ContainerRemove(ctx, item.ID, client.ContainerRemoveOptions{}); err != nil && !errdefs.IsNotFound(err) {
		return engineError(ctx, "remove container", err)
	}
	if item.Config.Labels[labelNetwork] != string(sandbox.NetworkPrivate) {
		return nil
	}
	n, err := p.inspectRunnerNetwork(ctx, item.Config.Labels[labelSandbox], item.Config.Labels)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return p.removeRunnerNetwork(ctx, n.ID)
}

func (p *Provider) removeOrphanRunnerNetwork(ctx context.Context, id string, generation int64) error {
	var labels map[string]string
	if generation > 0 {
		labels = map[string]string{labelGeneration: strconv.FormatInt(generation, 10)}
	}
	n, err := p.inspectRunnerNetwork(ctx, id, labels)
	if errors.Is(err, sandbox.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return p.removeRunnerNetwork(ctx, n.ID)
}

func (p *Provider) runtime(item container.InspectResponse) (*sandbox.Runtime, error) {
	created, err := time.Parse(time.RFC3339Nano, item.Created)
	if err != nil {
		return nil, fmt.Errorf("%w: Docker container has an invalid creation timestamp", sandbox.ErrUnavailable)
	}
	result := &sandbox.Runtime{
		ID: item.Config.Labels[labelSandbox], ExternalID: item.ID, Provider: p.Name(),
		CreatedAt: created, State: sandbox.StateUnknown,
	}
	if item.State == nil {
		return result, nil
	}
	switch item.State.Status {
	case container.StateCreated:
		result.State = sandbox.StateCreated
	case container.StateRunning:
		result.State = sandbox.StateRunning
	case container.StateExited, container.StateDead:
		result.State = sandbox.StateStopped
	}
	if item.State.StartedAt != "" {
		started, err := time.Parse(time.RFC3339Nano, item.State.StartedAt)
		if err != nil {
			return nil, fmt.Errorf("%w: Docker container has an invalid start timestamp", sandbox.ErrUnavailable)
		}
		if !started.IsZero() {
			result.StartedAt = &started
		}
	}
	return result, nil
}
