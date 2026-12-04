package sandbox_test

import (
	"context"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/tests/testutil"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func newService(t *testing.T, policy sandbox.Policy, timeout time.Duration, providers ...sandbox.Provider) *sandbox.Service {
	t.Helper()
	var registry sandbox.Registry
	for _, provider := range providers {
		require.NoError(t, registry.Register(provider))
	}
	service, err := sandbox.NewService(&registry, policy, timeout, nil)
	require.NoError(t, err)
	return service
}

func TestNewServiceRejectsInvalidConfiguration(t *testing.T) {
	var registry sandbox.Registry
	policy := sandboxPolicy()
	logger := zap.NewNop().Sugar()

	_, err := sandbox.NewService(nil, policy, time.Second, logger)
	require.ErrorContains(t, err, "registry is required")
	_, err = sandbox.NewService(&registry, policy, -time.Second, logger)
	require.ErrorContains(t, err, "timeout cannot be negative")

	policy.Limits.PIDsLimit = -1
	_, err = sandbox.NewService(&registry, policy, time.Second, logger)
	require.ErrorContains(t, err, "limits cannot be negative")
	policy = sandboxPolicy()
	policy.ApprovedImages = []string{approvedImage, "invalid image"}
	_, err = sandbox.NewService(&registry, policy, time.Second, logger)
	require.ErrorContains(t, err, "invalid image reference")
}

func TestServiceSelectsProviderAndDelegates(t *testing.T) {
	selected := testutil.NewFakeProvider("selected")
	other := testutil.NewFakeProvider("other")
	other.SetHook(func(_ context.Context, call testutil.Call) error {
		t.Errorf("unselected provider received %+v", call)
		return nil
	})
	var calls []testutil.Call
	selected.SetHook(func(_ context.Context, call testutil.Call) error {
		calls = append(calls, call)
		return nil
	})

	policy := sandboxPolicy()
	service := newService(t, policy, time.Second, other, selected)
	// Updating the caller's configuration cannot change the service's policy.
	policy.ApprovedImages[0] = "other:tag"

	ctx, name, spec := t.Context(), selected.Name(), validSpec()
	created, err := service.Create(ctx, name, spec)
	require.NoError(t, err)
	require.NotNil(t, created)
	require.Equal(t, name, created.Provider)
	require.Equal(t, spec.ID, created.ID)
	require.Equal(t, sandbox.StateCreated, created.State)
	require.NoError(t, service.Start(ctx, name, spec.ID))

	running, err := service.Inspect(ctx, name, spec.ID)
	require.NoError(t, err)
	require.NotNil(t, running)
	require.Equal(t, created.ExternalID, running.ExternalID)
	require.Equal(t, sandbox.StateRunning, running.State)
	runtimes, err := service.List(ctx, name)
	require.NoError(t, err)
	require.Equal(t, []sandbox.Runtime{*running}, runtimes)

	require.NoError(t, service.Stop(ctx, name, spec.ID))
	stopped, err := service.Inspect(ctx, name, spec.ID)
	require.NoError(t, err)
	require.NotNil(t, stopped)
	require.Equal(t, sandbox.StateStopped, stopped.State)
	require.NoError(t, service.Destroy(ctx, name, spec.ID))
	runtimes, err = service.List(ctx, name)
	require.NoError(t, err)
	require.Empty(t, runtimes)

	spec.Resources = policy.Limits
	spec.Network = sandbox.NetworkDisabled
	require.Equal(t, []testutil.Call{
		{Operation: "create", ID: spec.ID, Spec: spec},
		{Operation: "start", ID: spec.ID},
		{Operation: "inspect", ID: spec.ID},
		{Operation: "list"},
		{Operation: "stop", ID: spec.ID},
		{Operation: "inspect", ID: spec.ID},
		{Operation: "destroy", ID: spec.ID},
		{Operation: "list"},
	}, calls)
}

func TestServiceRejectsInvalidSpecsBeforeDelegation(t *testing.T) {
	for _, test := range rejectedSpecs() {
		t.Run(test.name, func(t *testing.T) {
			provider := testutil.NewFakeProvider("fake")
			service := newService(t, sandboxPolicy(), time.Second, provider)
			provider.SetHook(func(_ context.Context, call testutil.Call) error {
				t.Errorf("provider received a rejected spec: %+v", call)
				return test.err
			})
			spec := validSpec()
			test.change(&spec)
			runtime, err := service.Create(t.Context(), provider.Name(), spec)
			require.ErrorIs(t, err, test.err)
			require.Nil(t, runtime)
		})
	}
}

type serviceOperation struct {
	name string
	run  func(context.Context, *sandbox.Service, string) error
}

func serviceOperations(spec sandbox.SandboxSpec) []serviceOperation {
	return []serviceOperation{
		{"create", func(ctx context.Context, s *sandbox.Service, provider string) error {
			_, err := s.Create(ctx, provider, spec)
			return err
		}},
		{"start", func(ctx context.Context, s *sandbox.Service, provider string) error {
			return s.Start(ctx, provider, spec.ID)
		}},
		{"stop", func(ctx context.Context, s *sandbox.Service, provider string) error {
			return s.Stop(ctx, provider, spec.ID)
		}},
		{"destroy", func(ctx context.Context, s *sandbox.Service, provider string) error {
			return s.Destroy(ctx, provider, spec.ID)
		}},
		{"inspect", func(ctx context.Context, s *sandbox.Service, provider string) error {
			_, err := s.Inspect(ctx, provider, spec.ID)
			return err
		}},
		{"list", func(ctx context.Context, s *sandbox.Service, provider string) error {
			_, err := s.List(ctx, provider)
			return err
		}},
	}
}

func TestServicePropagatesProviderErrors(t *testing.T) {
	injected := fmt.Errorf("injected outage: %w", sandbox.ErrUnavailable)
	for _, operation := range serviceOperations(validSpec()) {
		t.Run(operation.name, func(t *testing.T) {
			provider := testutil.NewFakeProvider("fake")
			service := newService(t, sandboxPolicy(), time.Second, provider)
			require.ErrorIs(t, operation.run(t.Context(), service, "unknown"), sandbox.ErrUnsupported)
			provider.SetHook(func(_ context.Context, call testutil.Call) error {
				require.Equal(t, operation.name, call.Operation)
				return injected
			})
			err := operation.run(t.Context(), service, provider.Name())
			require.ErrorIs(t, err, injected)
			require.ErrorIs(t, err, sandbox.ErrUnavailable)
		})
	}
}

func TestServiceRejectsInvalidOperationIDs(t *testing.T) {
	provider := testutil.NewFakeProvider("fake")
	service := newService(t, sandboxPolicy(), time.Second, provider)
	provider.SetHook(func(_ context.Context, call testutil.Call) error {
		t.Errorf("provider received an invalid ID: %+v", call)
		return sandbox.ErrInvalidSpec
	})
	spec := validSpec()
	spec.ID = "../invalid"
	for _, operation := range serviceOperations(spec) {
		if operation.name == "list" {
			continue
		}
		t.Run(operation.name, func(t *testing.T) {
			require.ErrorIs(t, operation.run(t.Context(), service, provider.Name()), sandbox.ErrInvalidSpec)
		})
	}
}

func TestServiceRejectsCanceledContextBeforeProviderLookup(t *testing.T) {
	service := newService(t, sandboxPolicy(), time.Second)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, operation := range serviceOperations(validSpec()) {
		t.Run(operation.name, func(t *testing.T) {
			require.ErrorIs(t, operation.run(ctx, service, "unregistered"), context.Canceled)
		})
	}
}

func TestServicePropagatesCancellationDuringOperation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		provider := testutil.NewFakeProvider("fake")
		service := newService(t, sandboxPolicy(), time.Second, provider)
		parent, cancel := context.WithCancel(t.Context())
		defer cancel()
		provider.SetHook(func(ctx context.Context, _ testutil.Call) error {
			require.NoError(t, ctx.Err())
			cancel()
			<-ctx.Done()
			require.ErrorIs(t, ctx.Err(), context.Canceled)
			return ctx.Err()
		})
		_, err := service.List(parent, provider.Name())
		require.ErrorIs(t, err, context.Canceled)
	})
}

func TestServicePropagatesOperationDeadline(t *testing.T) {
	tests := []struct {
		name          string
		timeout       time.Duration
		parentTimeout time.Duration
		want          time.Duration
	}{
		{name: "configured timeout", timeout: time.Second, want: time.Second},
		{name: "default timeout", want: 30 * time.Second},
		{name: "earlier parent deadline", timeout: time.Second, parentTimeout: time.Millisecond, want: time.Millisecond},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				provider := testutil.NewFakeProvider("fake")
				service := newService(t, sandboxPolicy(), test.timeout, provider)
				parent := t.Context()
				if test.parentTimeout > 0 {
					var cancel context.CancelFunc
					parent, cancel = context.WithTimeout(parent, test.parentTimeout)
					defer cancel()
				}
				wantDeadline := time.Now().Add(test.want)
				provider.SetHook(func(ctx context.Context, _ testutil.Call) error {
					deadline, ok := ctx.Deadline()
					require.True(t, ok)
					require.True(t, deadline.Equal(wantDeadline), "deadline %s, want %s", deadline, wantDeadline)
					<-ctx.Done()
					require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
					return ctx.Err()
				})
				_, err := service.Create(parent, provider.Name(), validSpec())
				require.ErrorIs(t, err, context.DeadlineExceeded)
				provider.SetHook(nil)
				runtimes, err := service.List(t.Context(), provider.Name())
				require.NoError(t, err)
				require.Empty(t, runtimes)
			})
		})
	}
}
