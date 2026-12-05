package docker

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/runner"
	"github.com/soumajitgh/mobius/server/runner/protocol"
)

const (
	runnerPath       = "/opt/mobius/runner"
	runnerTokenEnv   = "MOBIUS_RUNNER_TOKEN"
	runnerPortEnv    = "MOBIUS_RUNNER_PORT"
	runnerIDEnv      = "MOBIUS_SANDBOX_ID"
	runnerGenEnv     = "MOBIUS_SANDBOX_GENERATION"
	runnerHostOption = "--listen-host=0.0.0.0"
)

var _ sandbox.RecordedRunnerProvider = (*Provider)(nil)

func (p *Provider) runnerOptions(opts *client.ContainerCreateOptions, spec sandbox.SandboxSpec, n network.Inspect) {
	var entropy [32]byte
	rand.Read(entropy[:])
	token := base64.RawURLEncoding.EncodeToString(entropy[:])
	shutdown := min(runner.DefaultShutdownTimeout, p.cfg.StopGrace-250*time.Millisecond)
	opts.Config.Env = append(opts.Config.Env,
		runnerTokenEnv+"="+token,
		runnerIDEnv+"="+spec.ID,
		runnerGenEnv+"="+strconv.FormatInt(spec.Generation, 10),
		runnerPortEnv+"="+strconv.Itoa(protocol.DefaultPort),
		"MOBIUS_RUNNER_SHUTDOWN_TIMEOUT="+shutdown.String(),
		"MOBIUS_LOG_LEVEL=info",
	)
	opts.Config.Env = append(opts.Config.Env, p.cfg.RunnerEnvironment[spec.Image]...)
	if spec.Storage.Mode == sandbox.ManagedDirectories {
		opts.Config.Env = append(opts.Config.Env, protocol.ManagedStorageEnv+"=true")
	}
	if n.ID != "" {
		opts.Config.Cmd = []string{runnerPath, runnerHostOption}
		// The empty element clears any inherited image entrypoint.
		opts.Config.Entrypoint = []string{""}
		opts.HostConfig.NetworkMode = container.NetworkMode(n.Name)
		opts.NetworkingConfig = &network.NetworkingConfig{
			EndpointsConfig: map[string]*network.EndpointSettings{n.Name: {NetworkID: n.ID}},
		}
	}
}

func (p *Provider) CreateRunner(ctx context.Context, spec sandbox.SandboxSpec) (*sandbox.Runtime, bool, error) {
	if spec.Network != sandbox.NetworkPrivate {
		return nil, false, fmt.Errorf("%w: Runner provisioning requires private networking", sandbox.ErrInvalidSpec)
	}
	return p.create(ctx, spec)
}

func (p *Provider) CreateRunnerRecorded(ctx context.Context, spec sandbox.SandboxSpec, beforeDispatch func(context.Context) error) (*sandbox.Runtime, bool, error) {
	if spec.Network != sandbox.NetworkPrivate || spec.Storage.Mode != sandbox.ManagedDirectories {
		return nil, false, fmt.Errorf("%w: recorded Runner provisioning requires private networking and managed directories", sandbox.ErrInvalidSpec)
	}
	return p.createRecorded(ctx, spec, beforeDispatch)
}

func (p *Provider) RunnerConnection(ctx context.Context, spec sandbox.SandboxSpec, runtime *sandbox.Runtime) (netip.AddrPort, string, error) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	item, err := p.lookup(ctx, spec.ID)
	if err != nil {
		return netip.AddrPort{}, "", err
	}
	if !matchesRunner(item, spec, runtime) {
		return netip.AddrPort{}, "", fmt.Errorf("%w: Docker Runner generation or runtime differs", sandbox.ErrConflict)
	}
	if item.State == nil || item.State.Status != container.StateRunning {
		return netip.AddrPort{}, "", fmt.Errorf("%w: Docker Runner is not running", sandbox.ErrInvalidState)
	}
	if err := checkContainerIsolation(item); err != nil {
		return netip.AddrPort{}, "", err
	}
	if spec.Storage.Mode == sandbox.ManagedDirectories || item.Config.Labels[labelStorage] != "" {
		if err := p.checkStorage(ctx, item, spec); err != nil {
			return netip.AddrPort{}, "", err
		}
	}
	n, err := p.checkRunnerNetwork(ctx, item)
	if err != nil {
		return netip.AddrPort{}, "", err
	}
	addr, err := runnerIP(item, n)
	if err != nil {
		return netip.AddrPort{}, "", err
	}
	token, err := runnerCredential(item)
	if err != nil {
		return netip.AddrPort{}, "", err
	}
	return netip.AddrPortFrom(addr, protocol.DefaultPort), token, nil
}

func matchesRunner(item container.InspectResponse, spec sandbox.SandboxSpec, runtime *sandbox.Runtime) bool {
	labels := item.Config.Labels
	if spec.Storage.Mode == sandbox.ManagedDirectories && (labels[labelWorkspace] != spec.WorkspaceID ||
		labels[labelSession] != spec.SessionID || labels[labelStorage] != string(sandbox.ManagedDirectories)) {
		return false
	}
	return runtime != nil && runtime.ExternalID == item.ID && runtime.ID == spec.ID &&
		labels[labelGeneration] == strconv.FormatInt(spec.Generation, 10) &&
		labels[labelNetwork] == string(sandbox.NetworkPrivate)
}

// InspectAllocation identifies the exact managed generation for recovery.
func (p *Provider) InspectAllocation(ctx context.Context, spec sandbox.SandboxSpec) (*sandbox.Runtime, error) {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	item, err := p.lookup(ctx, spec.ID)
	if err != nil {
		return nil, err
	}
	labels := item.Config.Labels
	if labels[labelWorkspace] != spec.WorkspaceID || labels[labelSession] != spec.SessionID ||
		labels[labelGeneration] != strconv.FormatInt(spec.Generation, 10) ||
		labels[labelStorage] != string(sandbox.ManagedDirectories) || labels[labelNetwork] != string(sandbox.NetworkPrivate) {
		return nil, fmt.Errorf("%w: Docker allocation identity differs", sandbox.ErrConflict)
	}
	return p.runtime(item)
}

func runnerCredential(item container.InspectResponse) (string, error) {
	const prefix = "MOBIUS_"
	values := make(map[string]string)
	for _, env := range item.Config.Env {
		key, value, ok := strings.Cut(env, "=")
		if !ok || !strings.HasPrefix(key, prefix) {
			continue
		}
		if _, exists := values[key]; exists {
			return "", fmt.Errorf("%w: duplicate Docker Runner environment key", sandbox.ErrPolicyViolation)
		}
		values[key] = value
	}
	decoded, err := base64.RawURLEncoding.DecodeString(values[runnerTokenEnv])
	if err != nil || len(decoded) != 32 || values[runnerIDEnv] != item.Config.Labels[labelSandbox] ||
		values[runnerGenEnv] != item.Config.Labels[labelGeneration] ||
		values[runnerPortEnv] != strconv.Itoa(protocol.DefaultPort) ||
		!slices.Equal(item.Config.Cmd, []string{runnerPath, runnerHostOption}) ||
		len(item.Config.Entrypoint) != 0 {
		return "", fmt.Errorf("%w: Docker Runner startup configuration differs", sandbox.ErrPolicyViolation)
	}
	if _, exists := values["MOBIUS_SECRET_TOKEN"]; exists {
		return "", fmt.Errorf("%w: control-plane credential in Docker environment", sandbox.ErrPolicyViolation)
	}
	if item.Config.Labels[labelStorage] == string(sandbox.ManagedDirectories) && values[protocol.ManagedStorageEnv] != "true" {
		return "", fmt.Errorf("%w: Docker Runner storage verification is disabled", sandbox.ErrPolicyViolation)
	}
	return values[runnerTokenEnv], nil
}

func (p *Provider) DestroyRunner(ctx context.Context, spec sandbox.SandboxSpec, runtime *sandbox.Runtime) error {
	ctx, cancel := context.WithTimeout(ctx, p.cfg.Timeout)
	defer cancel()
	item, err := p.lookup(ctx, spec.ID)
	if errors.Is(err, sandbox.ErrNotFound) {
		return p.removeOrphanRunnerNetwork(ctx, spec.ID, spec.Generation)
	}
	if err != nil {
		return err
	}
	if !matchesRunner(item, spec, runtime) {
		return fmt.Errorf("%w: Docker Runner was replaced during provisioning", sandbox.ErrConflict)
	}
	return p.destroy(ctx, item)
}
