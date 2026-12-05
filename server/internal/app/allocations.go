package app

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	sandboxsqlite "github.com/soumajitgh/mobius/server/internal/sandbox/sqlite"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/workspace"
	"go.uber.org/zap"
)

type Allocations struct {
	workspaces *workspace.Service
	sessions   *session.Service
	store      *sandboxsqlite.Store
	settings   projectSettings
	open       func(context.Context, config.DockerSandbox) (managedProvider, error)
	logger     *zap.SugaredLogger
	inFlight   sync.Map
}

func (a *Allocations) Reserve(ctx context.Context, owner, sessionID uuid.UUID) (sandbox.Allocation, error) {
	prepared, err := a.Prepare(ctx, owner, sessionID)
	if err != nil {
		return sandbox.Allocation{}, err
	}
	return a.store.Reserve(ctx, owner, sandbox.Allocation{
		SessionID: sessionID, WorkspaceID: prepared.Workspace.ID,
		SandboxProvider: prepared.SandboxProvider, ProfileSnapshot: prepared.Profile,
	})
}

func (a *Allocations) GetForUser(ctx context.Context, owner, id uuid.UUID) (sandbox.Allocation, error) {
	return a.store.GetForUser(ctx, owner, id)
}

// Provision starts a reserved generation and uses the manager's authenticated
// Runner handshake. Agent initialization belongs to the caller.
func (a *Allocations) Provision(ctx context.Context, owner, id uuid.UUID) (*sandbox.Runtime, error) {
	unlock, err := a.lock(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	defer unlock()

	record, err := a.store.GetForUser(ctx, owner, id)
	if err != nil {
		return nil, err
	}
	switch record.Status {
	case sandbox.Reserved, sandbox.Provisioning, sandbox.Active:
	default:
		return nil, sandbox.ErrInvalidState
	}
	prepared, cfg, err := a.prepare(ctx, owner, record.SessionID)
	if err != nil {
		return nil, err
	}
	if record.ProfileSnapshot != prepared.Profile || record.SandboxProvider != prepared.SandboxProvider {
		return nil, fmt.Errorf("%w: deployment settings changed for the reserved generation", sandbox.ErrConflict)
	}
	spec := record.Spec()
	if err := sandbox.PrepareDirectories(a.settings.dataDir, spec); err != nil {
		return nil, err
	}
	provider, err := a.open(ctx, cfg)
	if err != nil {
		return nil, err
	}
	defer provider.Close()

	registry := new(sandbox.Registry)
	if err := registry.Register(provider); err != nil {
		return nil, err
	}
	manager, err := sandbox.NewService(registry, cfg.Policy(), cfg.Timeout, a.logger)
	if err != nil {
		return nil, err
	}
	firstAttempt := record.Status == sandbox.Reserved
	if !firstAttempt {
		runtime, err := provider.InspectAllocation(ctx, spec)
		if errors.Is(err, sandbox.ErrNotFound) && record.ExternalID == nil {
			return nil, fmt.Errorf("%w: previous allocation attempt has no confirmed runtime identity", sandbox.ErrUnavailable)
		}
		if err != nil {
			return nil, err
		}
		if err := a.store.Transition(ctx, &record, record.Status, runtime); err != nil {
			return nil, err
		}
	}
	runtime, err := manager.ProvisionRecorded(ctx, record.SandboxProvider, spec, sandbox.ProvisionHooks{
		BeforeDispatch: func(ctx context.Context) error {
			if !firstAttempt {
				return nil
			}
			return a.store.Transition(ctx, &record, sandbox.Provisioning, nil)
		},
		RecordRuntime: func(ctx context.Context, runtime *sandbox.Runtime) error {
			return a.store.Transition(ctx, &record, record.Status, runtime)
		},
	})
	if err != nil {
		if firstAttempt && record.Status == sandbox.Provisioning && record.ExternalID == nil && errors.Is(err, sandbox.ErrCreateRejected) {
			err = errors.Join(err, a.store.Transition(ctx, &record, sandbox.Reserved, nil))
		}
		return nil, err
	}
	if err := a.store.Transition(ctx, &record, sandbox.Active, runtime); err != nil {
		return nil, err
	}
	return runtime, nil
}

// Release retains a reservation after uncertain provider responses. Once the
// exact runtime is known, retries can finish cleanup after a server restart.
func (a *Allocations) Release(ctx context.Context, owner, id uuid.UUID) error {
	unlock, err := a.lock(ctx, owner, id)
	if err != nil {
		return err
	}
	defer unlock()

	record, err := a.store.GetForUser(ctx, owner, id)
	if err != nil {
		return err
	}
	switch record.Status {
	case sandbox.Released:
		return nil
	case sandbox.Reserved:
		return a.store.Transition(ctx, &record, sandbox.Released, nil)
	}
	cfg, err := a.settings.dockerConfig(true)
	if err != nil {
		return err
	}
	if cfg.DeploymentID != record.ProfileSnapshot.DeploymentID || record.SandboxProvider != dockerProvider {
		return fmt.Errorf("%w: allocation belongs to another sandbox deployment", sandbox.ErrConflict)
	}
	provider, err := a.open(ctx, cfg)
	if err != nil {
		return err
	}
	defer provider.Close()

	spec := record.Spec()
	runtime, err := provider.InspectAllocation(ctx, spec)
	if errors.Is(err, sandbox.ErrNotFound) {
		if record.ExternalID == nil {
			return fmt.Errorf("%w: runtime removal is unconfirmed", sandbox.ErrUnavailable)
		}
		runtime = &sandbox.Runtime{ID: spec.ID, ExternalID: *record.ExternalID, Provider: record.SandboxProvider, State: sandbox.StateStopped}
	} else if err != nil {
		return err
	}
	if err := a.store.Transition(ctx, &record, sandbox.Releasing, runtime); err != nil {
		return err
	}
	if err := provider.DestroyRunner(ctx, spec, runtime); err != nil {
		return err
	}
	if _, err := provider.InspectAllocation(ctx, spec); !errors.Is(err, sandbox.ErrNotFound) {
		if err != nil {
			return err
		}
		return fmt.Errorf("%w: runtime remains after cleanup", sandbox.ErrInvalidState)
	}
	runtime.State = sandbox.StateStopped
	return a.store.Transition(ctx, &record, sandbox.Released, runtime)
}

func (a *Allocations) lock(ctx context.Context, owner, id uuid.UUID) (func(), error) {
	if _, busy := a.inFlight.LoadOrStore(id, struct{}{}); busy {
		if _, err := a.store.GetForUser(ctx, owner, id); err != nil {
			return nil, err
		}
		return nil, sandbox.ErrConflict
	}
	return func() { a.inFlight.Delete(id) }, nil
}
