package sandbox

import (
	"context"
	"errors"
	"fmt"
	"net/netip"
	"sync"
	"syscall"
	"time"

	runnerclient "github.com/soumajitgh/mobius/server/runner/client"
	"github.com/soumajitgh/mobius/server/runner/protocol"
)

// RunnerProvider extends Provider for the private Runner provisioning flow.
type RunnerProvider interface {
	Provider
	// CreateRunner returns the runtime and whether this call created it.
	CreateRunner(context.Context, SandboxSpec) (*Runtime, bool, error)
	// RunnerConnection returns the address and credential for the exact runtime.
	RunnerConnection(context.Context, SandboxSpec, *Runtime) (netip.AddrPort, string, error)
	// DestroyRunner compensates for a failed provisioning attempt using its
	// exact provider identity. It must leave a replacement runtime untouched.
	DestroyRunner(context.Context, SandboxSpec, *Runtime) error
}

type RecordedRunnerProvider interface {
	RunnerProvider
	// BeforeDispatch runs before the first provider mutation, including starting
	// an existing runtime. If it fails, the provider leaves compute untouched.
	CreateRunnerRecorded(context.Context, SandboxSpec, func(context.Context) error) (*Runtime, bool, error)
}

type ProvisionHooks struct {
	BeforeDispatch func(context.Context) error
	RecordRuntime  func(context.Context, *Runtime) error
}

// Provision starts a Runner and verifies its readiness and identity. It uses
// the caller's sandbox ID as the retry key, just like Create.
func (s *Service) Provision(ctx context.Context, provider string, spec SandboxSpec) (*Runtime, error) {
	return s.provisionRunner(ctx, provider, spec, ProvisionHooks{})
}

// ProvisionRecorded saves the observed runtime identity before it is started.
// The callback gives durable allocations an exact identity for failure recovery.
func (s *Service) ProvisionRecorded(ctx context.Context, provider string, spec SandboxSpec, hooks ProvisionHooks) (*Runtime, error) {
	return s.provisionRunner(ctx, provider, spec, hooks)
}

func (s *Service) provisionRunner(ctx context.Context, provider string, spec SandboxSpec, hooks ProvisionHooks) (*Runtime, error) {
	var runtime *Runtime
	err := s.run(ctx, "provision", provider, spec.ID, func(ctx context.Context, p Provider) (err error) {
		spec, err = s.policy.Apply(spec)
		if err != nil {
			return err
		}
		if spec.Network != NetworkPrivate {
			return fmt.Errorf("%w: Runner provisioning requires private networking", ErrInvalidSpec)
		}
		runner, ok := p.(RunnerProvider)
		if !ok {
			return fmt.Errorf("%w: provider does not support Runner provisioning", ErrUnsupported)
		}

		unlock, err := s.lockProvision(ctx, [2]string{provider, spec.ID})
		if err != nil {
			return err
		}
		defer unlock()

		var created bool
		if hooks.BeforeDispatch == nil {
			runtime, created, err = runner.CreateRunner(ctx, spec)
		} else {
			recorded, ok := runner.(RecordedRunnerProvider)
			if !ok {
				return fmt.Errorf("%w: provider does not support recorded dispatch", ErrUnsupported)
			}
			runtime, created, err = recorded.CreateRunnerRecorded(ctx, spec, hooks.BeforeDispatch)
		}
		if created && runtime != nil {
			defer func() {
				if err != nil {
					cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.timeout)
					defer cancel()
					err = errors.Join(err, runner.DestroyRunner(cleanup, spec, runtime))
				}
			}()
		}
		if err != nil {
			return err
		}
		if runtime == nil {
			return fmt.Errorf("%w: provider did not return a Runner runtime", ErrUnavailable)
		}
		if hooks.RecordRuntime != nil {
			if err := hooks.RecordRuntime(ctx, runtime); err != nil {
				return err
			}
		}
		if err := runner.Start(ctx, spec.ID); err != nil {
			return err
		}
		endpoint, token, err := runner.RunnerConnection(ctx, spec, runtime)
		if err != nil {
			return err
		}
		client, err := runnerclient.New(endpoint, token, 2*time.Second)
		if err != nil {
			return err
		}
		if err := waitRunner(ctx, client, spec); err != nil {
			return err
		}
		current, err := runner.Inspect(ctx, spec.ID)
		if err != nil {
			return err
		}
		if current == nil || current.ID != runtime.ID || current.ExternalID != runtime.ExternalID || current.State != StateRunning {
			return fmt.Errorf("%w: Runner runtime changed during verification", ErrInvalidState)
		}
		current.Endpoint = "http://" + endpoint.String()
		runtime = current
		return nil
	})
	if err != nil {
		return nil, err
	}
	return runtime, nil
}

func waitRunner(ctx context.Context, client *runnerclient.Client, spec SandboxSpec) error {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := checkRunner(ctx, client, spec)
		if !errors.Is(err, runnerclient.ErrNotReady) && !errors.Is(err, syscall.ECONNREFUSED) &&
			!errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func checkRunner(ctx context.Context, client *runnerclient.Client, spec SandboxSpec) error {
	if spec.Storage.Mode == ManagedDirectories {
		info, err := client.VerifyInfo(ctx, spec.ID, spec.Generation)
		if err != nil {
			return err
		}
		switch info.ManagedStorage {
		case protocol.StorageVerified:
		case protocol.StorageUnwritable:
			return fmt.Errorf("%w: Runner cannot write its workspace or session mount", ErrInvalidSpec)
		default:
			return fmt.Errorf("%w: Runner image does not verify managed storage", ErrUnsupported)
		}
		return client.Ready(ctx)
	}
	if err := client.Ready(ctx); err != nil {
		return err
	}
	return client.Verify(ctx, spec.ID, spec.Generation)
}

type provisionLock struct {
	gate chan struct{}
	refs int
}

type provisionLocks struct {
	mu      sync.Mutex
	entries map[[2]string]*provisionLock
}

func (s *Service) lockProvision(ctx context.Context, key [2]string) (func(), error) {
	locks := &s.provision
	locks.mu.Lock()
	if locks.entries == nil {
		locks.entries = make(map[[2]string]*provisionLock)
	}
	entry := locks.entries[key]
	if entry == nil {
		entry = &provisionLock{gate: make(chan struct{}, 1)}
		locks.entries[key] = entry
	}
	entry.refs++
	locks.mu.Unlock()

	release := func() {
		locks.mu.Lock()
		defer locks.mu.Unlock()
		entry.refs--
		if entry.refs == 0 {
			delete(locks.entries, key)
		}
	}
	select {
	case entry.gate <- struct{}{}:
		return func() {
			<-entry.gate
			release()
		}, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}
