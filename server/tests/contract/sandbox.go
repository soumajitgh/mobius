// Package contract provides behavioral tests for sandbox providers.
package contract

import (
	"context"
	"sync"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

// SandboxFixture returns a provider with an empty runtime inventory and the
// requested number of valid, independently provisionable specs with distinct
// IDs. It must register cleanup for its resources, including runtimes that
// may still exist if an assertion fails.
type SandboxFixture func(t *testing.T, count int) (sandbox.Provider, []sandbox.SandboxSpec)

// RunSandbox runs the common lifecycle contract against a fresh fixture per case.
func RunSandbox(t *testing.T, fixture SandboxFixture) {
	t.Helper()

	t.Run("lifecycle and restart", func(t *testing.T) {
		p, specs := fixture(t, 1)
		ctx, spec := t.Context(), specs[0]
		created := createRuntime(t, p, spec)

		require.NoError(t, p.Start(ctx, spec.ID))
		running := inspectRuntime(t, p, *created, sandbox.StateRunning)
		require.NoError(t, p.Stop(ctx, spec.ID))
		inspectRuntime(t, p, *running, sandbox.StateStopped)
		require.NoError(t, p.Start(ctx, spec.ID))
		inspectRuntime(t, p, *created, sandbox.StateRunning)

		require.NoError(t, p.Destroy(ctx, spec.ID))
		requireMissing(t, p, spec.ID)
		requireInventory(t, p)
	})

	t.Run("idempotent lifecycle", func(t *testing.T) {
		p, specs := fixture(t, 1)
		ctx, spec := t.Context(), specs[0]
		created := createRuntime(t, p, spec)

		require.NoError(t, p.Start(ctx, spec.ID))
		running := inspectRuntime(t, p, *created, sandbox.StateRunning)
		require.NoError(t, p.Start(ctx, spec.ID))
		startedAgain := inspectRuntime(t, p, *created, sandbox.StateRunning)
		require.Equal(t, running.StartedAt, startedAgain.StartedAt)

		require.NoError(t, p.Stop(ctx, spec.ID))
		require.NoError(t, p.Stop(ctx, spec.ID))
		inspectRuntime(t, p, *created, sandbox.StateStopped)
		require.NoError(t, p.Destroy(ctx, spec.ID))
		require.NoError(t, p.Destroy(ctx, spec.ID))
		requireMissing(t, p, spec.ID)
	})

	t.Run("duplicate and conflicting creation", func(t *testing.T) {
		p, specs := fixture(t, 1)
		ctx, spec := t.Context(), specs[0]
		created := createRuntime(t, p, spec)
		duplicate := createRuntime(t, p, spec)
		require.Equal(t, created.ExternalID, duplicate.ExternalID)

		require.NoError(t, p.Start(ctx, spec.ID))
		duplicate, err := p.Create(ctx, spec)
		require.NoError(t, err)
		require.NotNil(t, duplicate)
		require.Equal(t, created.ExternalID, duplicate.ExternalID)
		require.Equal(t, sandbox.StateRunning, duplicate.State)

		conflicting := spec
		conflicting.Generation = 1
		if spec.Generation == 1 {
			conflicting.Generation = 2
		}
		_, err = p.Create(ctx, conflicting)
		require.ErrorIs(t, err, sandbox.ErrConflict)
		inspectRuntime(t, p, *created, sandbox.StateRunning)
	})

	t.Run("inspection and listing", func(t *testing.T) {
		p, specs := fixture(t, 2)
		ctx := t.Context()
		requireInventory(t, p)

		first, second := createRuntime(t, p, specs[0]), createRuntime(t, p, specs[1])
		require.NotEqual(t, first.ExternalID, second.ExternalID)
		require.NoError(t, p.Start(ctx, first.ID))
		running := inspectRuntime(t, p, *first, sandbox.StateRunning)
		inspectRuntime(t, p, *second, sandbox.StateCreated)
		requireInventory(t, p, running, second)

		require.NoError(t, p.Destroy(ctx, first.ID))
		requireInventory(t, p, second)
	})

	t.Run("missing runtime", func(t *testing.T) {
		p, specs := fixture(t, 1)
		ctx, id := t.Context(), specs[0].ID
		requireMissing(t, p, id)
		require.ErrorIs(t, p.Start(ctx, id), sandbox.ErrNotFound)
		require.ErrorIs(t, p.Stop(ctx, id), sandbox.ErrNotFound)
		require.NoError(t, p.Destroy(ctx, id))
	})

	t.Run("concurrent creation", func(t *testing.T) {
		p, specs := fixture(t, 2)
		ctx := t.Context()
		const attempts = 8
		type result struct {
			runtime *sandbox.Runtime
			err     error
		}
		var results [attempts]result
		start := make(chan struct{})
		var workers sync.WaitGroup
		for i := range results {
			workers.Go(func() {
				<-start
				results[i].runtime, results[i].err = p.Create(ctx, specs[i%2])
			})
		}
		close(start)
		workers.Wait()

		var externalIDs [2]string
		for i, result := range results {
			require.NoError(t, result.err, "create attempt %d", i)
			runtime := result.runtime
			checkCreated(t, p, specs[i%2], runtime)
			if i < len(externalIDs) {
				externalIDs[i] = runtime.ExternalID
			}
			require.Equal(t, externalIDs[i%2], runtime.ExternalID)
		}
		require.NotEqual(t, externalIDs[0], externalIDs[1])
		requireInventory(t, p, results[0].runtime, results[1].runtime)
	})

	t.Run("context cancellation", func(t *testing.T) {
		p, specs := fixture(t, 1)
		ctx, spec := t.Context(), specs[0]
		canceled, cancel := context.WithCancel(ctx)
		cancel()

		_, err := p.Create(canceled, spec)
		require.ErrorIs(t, err, context.Canceled)
		requireMissing(t, p, spec.ID)

		created := createRuntime(t, p, spec)
		require.ErrorIs(t, p.Start(canceled, spec.ID), context.Canceled)
		inspectRuntime(t, p, *created, sandbox.StateCreated)

		require.NoError(t, p.Start(ctx, spec.ID))
		require.ErrorIs(t, p.Stop(canceled, spec.ID), context.Canceled)
		inspectRuntime(t, p, *created, sandbox.StateRunning)
		require.ErrorIs(t, p.Destroy(canceled, spec.ID), context.Canceled)
		inspectRuntime(t, p, *created, sandbox.StateRunning)

		_, err = p.Inspect(canceled, spec.ID)
		require.ErrorIs(t, err, context.Canceled)
		_, err = p.List(canceled)
		require.ErrorIs(t, err, context.Canceled)
	})
}

func createRuntime(t *testing.T, p sandbox.Provider, spec sandbox.SandboxSpec) *sandbox.Runtime {
	t.Helper()
	runtime, err := p.Create(t.Context(), spec)
	require.NoError(t, err)
	checkCreated(t, p, spec, runtime)
	return runtime
}

func checkCreated(t *testing.T, p sandbox.Provider, spec sandbox.SandboxSpec, runtime *sandbox.Runtime) {
	t.Helper()
	require.NotNil(t, runtime)
	require.Equal(t, spec.ID, runtime.ID)
	require.Equal(t, p.Name(), runtime.Provider)
	require.Equal(t, sandbox.StateCreated, runtime.State)
	require.NotEmpty(t, runtime.ExternalID)
}

func inspectRuntime(t *testing.T, p sandbox.Provider, original sandbox.Runtime, state sandbox.RuntimeState) *sandbox.Runtime {
	t.Helper()
	runtime, err := p.Inspect(t.Context(), original.ID)
	require.NoError(t, err)
	require.NotNil(t, runtime)
	require.Equal(t, original.ID, runtime.ID)
	require.Equal(t, original.ExternalID, runtime.ExternalID)
	require.Equal(t, p.Name(), runtime.Provider)
	require.Equal(t, state, runtime.State)
	return runtime
}

func requireMissing(t *testing.T, p sandbox.Provider, id string) {
	t.Helper()
	runtime, err := p.Inspect(t.Context(), id)
	require.ErrorIs(t, err, sandbox.ErrNotFound)
	require.Nil(t, runtime)
}

func requireInventory(t *testing.T, p sandbox.Provider, expected ...*sandbox.Runtime) {
	t.Helper()
	runtimes, err := p.List(t.Context())
	require.NoError(t, err)
	require.Len(t, runtimes, len(expected))
	byID := make(map[string]sandbox.Runtime, len(runtimes))
	for _, runtime := range runtimes {
		byID[runtime.ID] = runtime
	}
	for _, want := range expected {
		got, ok := byID[want.ID]
		require.True(t, ok, "missing runtime %q in inventory", want.ID)
		require.Equal(t, want.ExternalID, got.ExternalID)
		require.Equal(t, p.Name(), got.Provider)
		require.Equal(t, want.State, got.State)
	}
}
