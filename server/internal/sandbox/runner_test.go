package sandbox

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	runnerclient "github.com/soumajitgh/mobius/server/runner/client"
	"github.com/soumajitgh/mobius/server/runner/protocol"
	runnerhttp "github.com/soumajitgh/mobius/server/runner/server"
	"github.com/stretchr/testify/require"
)

type provisioningProvider struct {
	Provider
	target      netip.AddrPort
	created     bool
	creates     int
	destroys    int
	failStart   error
	failCleanup error
}

func (p *provisioningProvider) Name() string { return "runner-test" }
func (p *provisioningProvider) CreateRunner(_ context.Context, spec SandboxSpec) (*Runtime, bool, error) {
	p.creates++
	return &Runtime{ID: spec.ID, ExternalID: "runtime-1", State: StateCreated}, p.created && p.creates == 1, nil
}
func (p *provisioningProvider) Start(context.Context, string) error { return p.failStart }
func (p *provisioningProvider) Inspect(_ context.Context, id string) (*Runtime, error) {
	started := time.Now()
	return &Runtime{ID: id, ExternalID: "runtime-1", State: StateRunning, StartedAt: &started}, nil
}
func (p *provisioningProvider) RunnerConnection(context.Context, SandboxSpec, *Runtime) (netip.AddrPort, string, error) {
	return p.target, "test_credential", nil
}
func (p *provisioningProvider) DestroyRunner(ctx context.Context, _ SandboxSpec, _ *Runtime) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p.destroys++
	return p.failCleanup
}

func provisionFixture(t *testing.T, timeout time.Duration, provider *provisioningProvider) (*Service, SandboxSpec) {
	t.Helper()
	registry := &Registry{}
	require.NoError(t, registry.Register(provider))
	service, err := NewService(registry, Policy{ApprovedImages: []string{"runner:test"}}, timeout, nil)
	require.NoError(t, err)
	return service, SandboxSpec{
		ID: "sandbox-1", WorkspaceID: "workspace-1", SessionID: "session-1", Generation: 2,
		Image: "runner:test", Network: NetworkPrivate, Storage: StorageConfig{WorkspaceRef: "workspace", SessionStateRef: "state"},
	}
}

func TestRunnerProvisionWaitsAndVerifies(t *testing.T) {
	var probes atomic.Int32
	info := protocol.Info{SandboxID: "sandbox-1", Generation: 2, APIVersion: "v1", RunnerVersion: "0.1.0"}
	api := httptest.NewServer(runnerhttp.New(info, "test_credential", func() bool {
		return probes.Add(1) >= 2
	}, slog.New(slog.DiscardHandler)))
	t.Cleanup(api.Close)
	p := &provisioningProvider{target: api.Listener.Addr().(*net.TCPAddr).AddrPort(), created: true}
	service, spec := provisionFixture(t, time.Second, p)

	var callers sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		callers.Go(func() {
			runtime, err := service.Provision(t.Context(), p.Name(), spec)
			if err == nil && (runtime.State != StateRunning || runtime.Endpoint != api.URL) {
				err = errors.New("provision did not return a running Runner")
			}
			results <- err
		})
	}
	callers.Wait()
	require.NoError(t, <-results)
	require.NoError(t, <-results)
	require.EqualValues(t, 3, probes.Load())
	require.Equal(t, 2, p.creates)
	require.Zero(t, p.destroys)
}

func TestRunnerProvisionFailureCleanup(t *testing.T) {
	const token = "test_credential"
	identity := protocol.Info{SandboxID: "unrelated", Generation: 2, APIVersion: "v1", RunnerVersion: "0.1.0"}
	startErr, cleanupErr := errors.New("start failed"), errors.New("cleanup failed")
	for _, tc := range []struct {
		name                 string
		new, ready           bool
		start, cleanup, want error
		destroys             int
	}{
		{name: "new runtime identity mismatch", new: true, ready: true, want: runnerclient.ErrIdentity, destroys: 1},
		{name: "matching previous create is preserved", ready: true, want: runnerclient.ErrIdentity},
		{name: "timeout still permits cleanup", new: true, want: context.DeadlineExceeded, destroys: 1},
		{name: "start and cleanup errors preserved", new: true, start: startErr, cleanup: cleanupErr, want: startErr, destroys: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := httptest.NewServer(runnerhttp.New(identity, token, func() bool { return tc.ready }, slog.New(slog.DiscardHandler)))
			t.Cleanup(api.Close)
			p := &provisioningProvider{
				target: api.Listener.Addr().(*net.TCPAddr).AddrPort(), created: tc.new,
				failStart: tc.start, failCleanup: tc.cleanup,
			}
			service, spec := provisionFixture(t, 250*time.Millisecond, p)
			runtime, err := service.Provision(t.Context(), p.Name(), spec)
			require.Nil(t, runtime)
			require.ErrorIs(t, err, tc.want)
			if tc.cleanup != nil {
				require.ErrorIs(t, err, tc.cleanup)
			}
			require.Equal(t, tc.destroys, p.destroys)
		})
	}
}

func TestRunnerProvisionDoesNotRetryUnauthorized(t *testing.T) {
	var requests atomic.Int32
	handler := runnerhttp.New(protocol.Info{}, "other_token", func() bool { return true }, slog.New(slog.DiscardHandler))
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(api.Close)
	p := &provisioningProvider{target: api.Listener.Addr().(*net.TCPAddr).AddrPort(), created: true}
	service, spec := provisionFixture(t, time.Second, p)
	_, err := service.Provision(t.Context(), p.Name(), spec)
	var response *runnerclient.ResponseError
	require.ErrorAs(t, err, &response)
	require.Equal(t, http.StatusUnauthorized, response.Status)
	require.EqualValues(t, 1, requests.Load())
	require.Equal(t, 1, p.destroys)
}
