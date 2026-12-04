package testutil

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

// Call describes a provider operation for a fake's hook. Spec is set for Create.
type Call struct {
	Operation string
	ID        string
	Spec      sandbox.SandboxSpec
}

// FakeProvider implements the sandbox lifecycle in memory.
type FakeProvider struct {
	name string

	mu       sync.Mutex
	runtimes map[string]fakeRuntime
	nextID   int
	hook     func(context.Context, Call) error
}

type fakeRuntime struct {
	spec    sandbox.SandboxSpec
	runtime sandbox.Runtime
}

var _ sandbox.Provider = (*FakeProvider)(nil)

func NewFakeProvider(name string) *FakeProvider {
	return &FakeProvider{name: name, runtimes: make(map[string]fakeRuntime)}
}

// SetHook installs a hook that runs before a call reads or changes runtime
// state. A returned error aborts the call. Hooks run outside the state lock and
// must support concurrent calls. SetHook(nil) clears the hook.
func (p *FakeProvider) SetHook(hook func(context.Context, Call) error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hook = hook
}

func (p *FakeProvider) Name() string { return p.name }

func (p *FakeProvider) Create(ctx context.Context, spec sandbox.SandboxSpec) (*sandbox.Runtime, error) {
	var runtime *sandbox.Runtime
	err := p.run(ctx, Call{Operation: "create", ID: spec.ID, Spec: spec}, func() error {
		if existing, ok := p.runtimes[spec.ID]; ok {
			if existing.spec != spec {
				return sandbox.ErrConflict
			}
			runtime = snapshot(existing.runtime)
			return nil
		}

		p.nextID++
		entry := fakeRuntime{spec: spec, runtime: sandbox.Runtime{
			ID:         spec.ID,
			ExternalID: fmt.Sprintf("runtime-%d", p.nextID),
			Provider:   p.name,
			State:      sandbox.StateCreated,
			CreatedAt:  time.Now().UTC(),
		}}
		p.runtimes[spec.ID] = entry
		runtime = snapshot(entry.runtime)
		return nil
	})
	return runtime, err
}

func (p *FakeProvider) Start(ctx context.Context, id string) error {
	return p.update(ctx, Call{Operation: "start", ID: id}, func(runtime *sandbox.Runtime) {
		if runtime.State != sandbox.StateRunning {
			now := time.Now().UTC()
			runtime.State = sandbox.StateRunning
			runtime.StartedAt = &now
		}
	})
}

func (p *FakeProvider) Stop(ctx context.Context, id string) error {
	return p.update(ctx, Call{Operation: "stop", ID: id}, func(runtime *sandbox.Runtime) {
		if runtime.State == sandbox.StateRunning {
			runtime.State = sandbox.StateStopped
		}
	})
}

func (p *FakeProvider) update(ctx context.Context, call Call, change func(*sandbox.Runtime)) error {
	return p.run(ctx, call, func() error {
		entry, ok := p.runtimes[call.ID]
		if !ok {
			return sandbox.ErrNotFound
		}
		change(&entry.runtime)
		p.runtimes[call.ID] = entry
		return nil
	})
}

func (p *FakeProvider) Destroy(ctx context.Context, id string) error {
	return p.run(ctx, Call{Operation: "destroy", ID: id}, func() error {
		delete(p.runtimes, id)
		return nil
	})
}

func (p *FakeProvider) Inspect(ctx context.Context, id string) (*sandbox.Runtime, error) {
	var runtime *sandbox.Runtime
	err := p.run(ctx, Call{Operation: "inspect", ID: id}, func() error {
		entry, ok := p.runtimes[id]
		if !ok {
			return sandbox.ErrNotFound
		}
		runtime = snapshot(entry.runtime)
		return nil
	})
	return runtime, err
}

func (p *FakeProvider) List(ctx context.Context) ([]sandbox.Runtime, error) {
	var runtimes []sandbox.Runtime
	err := p.run(ctx, Call{Operation: "list"}, func() error {
		runtimes = make([]sandbox.Runtime, 0, len(p.runtimes))
		for _, entry := range p.runtimes {
			runtimes = append(runtimes, *snapshot(entry.runtime))
		}
		return nil
	})
	return runtimes, err
}

func (p *FakeProvider) run(ctx context.Context, call Call, operation func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.mu.Lock()
	hook := p.hook
	p.mu.Unlock()
	if hook != nil {
		if err := hook(ctx, call); err != nil {
			return err
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	return operation()
}

func snapshot(runtime sandbox.Runtime) *sandbox.Runtime {
	if runtime.StartedAt != nil {
		started := *runtime.StartedAt
		runtime.StartedAt = &started
	}
	return &runtime
}
