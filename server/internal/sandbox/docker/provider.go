// Package docker implements sandbox.Provider using a local Linux Docker Engine.
package docker

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strconv"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/moby/moby/client/pkg/versions"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

const (
	labelManaged    = "mobius.managed"
	labelDeployment = "mobius.deployment.id"
	labelSandbox    = "mobius.sandbox.id"
	labelWorkspace  = "mobius.workspace.id"
	labelSession    = "mobius.session.id"
	labelGeneration = "mobius.generation"
	labelSpec       = "mobius.sandbox.spec-sha256"
	labelStorage    = "mobius.sandbox.storage"
)

type Provider struct {
	engine   engineClient
	cfg      config.DockerSandbox
	platform ocispec.Platform
	cpuLimit bool
	memLimit bool
	pidLimit bool
}

var _ sandbox.Provider = (*Provider)(nil)

// New connects to the local Engine. Close the provider when its caller shuts down.
func New(ctx context.Context, cfg config.DockerSandbox) (*Provider, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	engine, err := client.New(client.WithHost(cfg.Host))
	if err != nil {
		return nil, engineError(ctx, "configure client", err)
	}
	return newProvider(ctx, cfg, engine)
}

func newProvider(ctx context.Context, cfg config.DockerSandbox, engine engineClient) (*Provider, error) {
	ctx, cancel := context.WithTimeout(ctx, cfg.Timeout)
	defer cancel()
	ping, err := engine.Ping(ctx, client.PingOptions{NegotiateAPIVersion: true})
	if err != nil {
		_ = engine.Close()
		return nil, engineError(ctx, "ping Engine", err)
	}
	if versions.LessThan(ping.APIVersion, "1.49") {
		_ = engine.Close()
		return nil, fmt.Errorf("%w: Docker Engine API 1.49 or newer is required", sandbox.ErrUnsupported)
	}
	info, err := engine.Info(ctx, client.InfoOptions{})
	if err != nil {
		_ = engine.Close()
		return nil, engineError(ctx, "inspect Engine", err)
	}
	if info.Info.OSType != "linux" {
		_ = engine.Close()
		return nil, fmt.Errorf("%w: Docker Engine must run Linux containers", sandbox.ErrUnsupported)
	}

	return &Provider{
		engine:   engine,
		cfg:      cfg,
		platform: ocispec.Platform{OS: "linux", Architecture: cfg.Platform[len("linux/"):]},
		cpuLimit: info.Info.CPUCfsQuota && info.Info.CPUCfsPeriod,
		memLimit: info.Info.MemoryLimit,
		pidLimit: info.Info.PidsLimit,
	}, nil
}

func (p *Provider) Name() string { return "docker" }

func (p *Provider) Close() error { return p.engine.Close() }

func (p *Provider) Inspect(ctx context.Context, id string) (*sandbox.Runtime, error) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	result, err := p.lookup(ctx, id)
	if err != nil {
		return nil, err
	}
	return p.runtime(result)
}

func (p *Provider) List(ctx context.Context) ([]sandbox.Runtime, error) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	result, err := p.engine.ContainerList(ctx, client.ContainerListOptions{
		All: true,
		Filters: make(client.Filters).Add("label",
			labelManaged+"=true", labelDeployment+"="+p.cfg.DeploymentID),
	})
	if err != nil {
		return nil, engineError(ctx, "list containers", err)
	}
	runtimes := make([]sandbox.Runtime, 0, len(result.Items))
	for _, summary := range result.Items {
		id := summary.Labels[labelSandbox]
		if !p.owns(summary.Labels, id) {
			continue
		}
		item, err := p.inspectContainer(ctx, summary.ID)
		if errors.Is(err, sandbox.ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !p.ownsContainer(item, id) {
			continue
		}
		runtime, err := p.runtime(item)
		if err != nil {
			return nil, err
		}
		runtimes = append(runtimes, *runtime)
	}
	return runtimes, nil
}

func (p *Provider) containerName(id string) string {
	return fmt.Sprintf("mobius-sandbox-%x", sha256.Sum256([]byte(p.cfg.DeploymentID+"\x00"+id)))
}

func (p *Provider) labels(spec sandbox.SandboxSpec, fingerprint string) map[string]string {
	labels := map[string]string{
		labelManaged:    "true",
		labelDeployment: p.cfg.DeploymentID,
		labelSandbox:    spec.ID,
		labelWorkspace:  spec.WorkspaceID,
		labelSession:    spec.SessionID,
		labelGeneration: strconv.FormatInt(spec.Generation, 10),
		labelSpec:       fingerprint,
	}
	if spec.Storage.Mode == sandbox.ManagedDirectories {
		labels[labelStorage] = string(sandbox.ManagedDirectories)
	}
	return labels
}

func (p *Provider) owns(labels map[string]string, id string) bool {
	generation, err := strconv.ParseInt(labels[labelGeneration], 10, 64)
	return id != "" && labels[labelSandbox] == id && labels[labelManaged] == "true" &&
		labels[labelDeployment] == p.cfg.DeploymentID && labels[labelWorkspace] != "" &&
		labels[labelSession] != "" && err == nil && generation > 0 && labels[labelSpec] != ""
}

func (p *Provider) ownsContainer(item container.InspectResponse, id string) bool {
	return item.ID != "" && item.Name == "/"+p.containerName(id) &&
		item.Config != nil && p.owns(item.Config.Labels, id)
}

func (p *Provider) lookup(ctx context.Context, id string) (container.InspectResponse, error) {
	if id == "" {
		return container.InspectResponse{}, fmt.Errorf("%w: sandbox ID is required", sandbox.ErrInvalidSpec)
	}
	item, err := p.inspectContainer(ctx, p.containerName(id))
	if err != nil {
		return container.InspectResponse{}, err
	}
	if !p.ownsContainer(item, id) {
		return container.InspectResponse{}, fmt.Errorf("%w: Docker container ownership mismatch", sandbox.ErrPolicyViolation)
	}
	return item, nil
}

func (p *Provider) inspectContainer(ctx context.Context, ref string) (container.InspectResponse, error) {
	result, err := p.engine.ContainerInspect(ctx, ref, client.ContainerInspectOptions{})
	return result.Container, engineError(ctx, "inspect container", err)
}
