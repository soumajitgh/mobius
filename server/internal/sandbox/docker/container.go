package docker

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

const (
	sandboxUser      = "10001:10001"
	nanoPerMillicore = 1_000_000
)

func (p *Provider) Create(ctx context.Context, spec sandbox.SandboxSpec) (*sandbox.Runtime, error) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	spec, err := p.cfg.Policy().Apply(spec)
	if err != nil {
		return nil, err
	}
	if spec.Network != sandbox.NetworkDisabled {
		return nil, fmt.Errorf("%w: Docker provider supports disabled networking", sandbox.ErrUnsupported)
	}
	if spec.Storage.WorkspaceRef == spec.Storage.SessionStateRef {
		return nil, fmt.Errorf("%w: workspace and session storage must be distinct", sandbox.ErrInvalidSpec)
	}
	resources, err := p.resources(spec.Resources)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(struct {
		Spec     sandbox.SandboxSpec
		Platform string
		Nofile   int64
	}{spec, p.cfg.Platform, p.cfg.Nofile})
	if err != nil {
		return nil, fmt.Errorf("encode Docker sandbox configuration: %w", err)
	}
	labels := p.labels(spec, fmt.Sprintf("%x", sha256.Sum256(data)))
	existing, err := p.existing(ctx, spec, labels, resources)
	if existing != nil || err != nil {
		return existing, err
	}

	if err := p.checkVolumes(ctx, spec); err != nil {
		return nil, err
	}
	image, err := p.engine.ImageInspect(ctx, spec.Image, client.ImageInspectWithPlatform(&p.platform))
	if err != nil {
		return nil, engineError(ctx, "inspect approved image", err)
	}
	if image.Os != p.platform.OS || image.Architecture != p.platform.Architecture || image.ID == "" || image.Config == nil {
		return nil, fmt.Errorf("%w: approved image does not match the configured platform", sandbox.ErrInvalidSpec)
	}
	if len(image.Config.Volumes) != 0 {
		return nil, fmt.Errorf("%w: approved image declares implicit volume mounts", sandbox.ErrPolicyViolation)
	}
	// The containerd image store reports the selected manifest as Image.ID,
	// but only the indexed image reference is guaranteed to resolve by name.
	imageRef := image.ID
	if len(image.RepoDigests) > 0 {
		imageRef = image.RepoDigests[0]
	}

	result, err := p.engine.ContainerCreate(ctx, p.createOptions(spec, imageRef, labels, resources))
	if errdefs.IsConflict(err) {
		return p.resolveCreateConflict(ctx, spec, labels, resources, err)
	}
	if err != nil {
		return nil, engineError(ctx, "create container", err)
	}

	item, err := p.inspectContainer(ctx, result.ID)
	if err != nil {
		return nil, err
	}
	if item.ID != result.ID || !p.ownsContainer(item, spec.ID) {
		return nil, fmt.Errorf("%w: created Docker container ownership mismatch", sandbox.ErrPolicyViolation)
	}
	if err := p.checkCreated(ctx, item, spec, labels, resources); err != nil {
		// Cleanup only a confirmed unusable container created by this call.
		// After an uncertain failure the same request can recover it by name.
		if errors.Is(err, sandbox.ErrPolicyViolation) || errors.Is(err, sandbox.ErrUnsupported) {
			_, removeErr := p.engine.ContainerRemove(ctx, item.ID, client.ContainerRemoveOptions{})
			if removeErr != nil && !errdefs.IsNotFound(removeErr) {
				err = errors.Join(err, engineError(ctx, "remove unusable container", removeErr))
			}
		}
		return nil, err
	}
	return p.runtime(item)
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
	if err := checkIsolation(item); err != nil {
		return err
	}
	configured := item.HostConfig.Resources
	if (resources.NanoCPUs > 0 && configured.NanoCPUs != resources.NanoCPUs) ||
		(resources.Memory > 0 && configured.Memory != resources.Memory) ||
		(resources.PidsLimit != nil && (configured.PidsLimit == nil || *configured.PidsLimit != *resources.PidsLimit)) {
		return fmt.Errorf("%w: Docker Engine did not apply the requested resource limits", sandbox.ErrUnsupported)
	}
	storage, err := attachedStorage(item)
	if err != nil {
		return err
	}
	if storage != spec.Storage {
		return fmt.Errorf("%w: Docker container storage differs", sandbox.ErrConflict)
	}
	return p.checkVolumes(ctx, spec)
}

func checkIsolation(item container.InspectResponse) error {
	host := item.HostConfig
	if host == nil || item.Config == nil || item.Config.User != sandboxUser || item.Config.WorkingDir != workspacePath ||
		host.Privileged || len(host.CapAdd) != 0 || !slices.Contains(host.CapDrop, "ALL") ||
		!slices.Contains(host.SecurityOpt, "no-new-privileges=true") ||
		host.Init == nil || !*host.Init || host.AutoRemove || !host.RestartPolicy.IsNone() ||
		host.PidMode.IsHost() || host.IpcMode.IsHost() || len(host.Devices) != 0 || len(host.DeviceRequests) != 0 ||
		len(host.Binds) != 0 || len(host.VolumesFrom) != 0 {
		return fmt.Errorf("%w: Docker container isolation settings differ", sandbox.ErrPolicyViolation)
	}
	return checkNetworkIsolation(host, item.NetworkSettings)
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
	if err := checkIsolation(item); err != nil {
		return err
	}
	storage, err := attachedStorage(item)
	if err != nil {
		return err
	}
	labels := item.Config.Labels
	if err := p.checkVolumes(ctx, sandbox.SandboxSpec{
		WorkspaceID: labels[labelWorkspace], SessionID: labels[labelSession], Storage: storage,
	}); err != nil {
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
		return nil
	}
	if err != nil {
		return err
	}
	if err := p.stopContainer(ctx, item); err != nil {
		if errors.Is(err, sandbox.ErrNotFound) {
			return nil
		}
		return err
	}
	_, err = p.engine.ContainerRemove(ctx, item.ID, client.ContainerRemoveOptions{})
	if errdefs.IsNotFound(err) {
		return nil
	}
	return engineError(ctx, "remove container", err)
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
