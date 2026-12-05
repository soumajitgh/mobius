package runner

import (
	"bufio"
	"context"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/signal"
	"slices"
	"testing"
	"time"

	runnerclient "github.com/soumajitgh/mobius/server/runner/client"
	"github.com/soumajitgh/mobius/server/runner/process"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestRunnerManagedChildHelper(t *testing.T) {
	index := slices.Index(os.Args, "--")
	if index < 0 {
		return
	}
	if os.Getenv("MOBIUS_RUNNER_TOKEN") != "" || os.Getenv("MOBIUS_SECRET_TOKEN") != "" {
		os.Exit(2)
	}
	if os.Args[index+1] == "crash" {
		os.Exit(7)
	}
	if os.Args[index+1] == "docker" && (os.Getuid() != 10001 || os.Getgid() != 10001) {
		os.Exit(3)
	}
	term := make(chan os.Signal, 1)
	signal.Notify(term, unix.SIGTERM)
	fmt.Fprintln(os.Stdout, "ready")
	<-term
	os.Exit(0)
}

func startRunnerTestChild(t *testing.T, s *process.Supervisor, dir, mode string) *process.Process {
	t.Helper()
	executable, err := os.Executable()
	require.NoError(t, err)
	p, err := s.Start(process.ProcessSpec{
		Executable: executable, WorkingDir: dir,
		Args: []string{"-test.run=^TestRunnerManagedChildHelper$", "--", mode},
		Env:  []string{"GORACE=atexit_sleep_ms=0"},
	})
	require.NoError(t, err)
	if mode != "crash" {
		ready, err := bufio.NewReader(p.Stdout()).ReadString('\n')
		require.NoError(t, err)
		require.Equal(t, "ready\n", ready)
	}
	return p
}

func testRunnerClient(t *testing.T, listener net.Listener, token string) *runnerclient.Client {
	t.Helper()
	addr := listener.Addr().(*net.TCPAddr).AddrPort()
	c, err := runnerclient.New(netip.AddrPortFrom(addr.Addr(), addr.Port()), token, time.Second)
	require.NoError(t, err)
	return c
}

func TestRunnerStopsChildOnListenerFailure(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.DiscardHandler)
	s := process.NewSupervisor(process.Config{StopTimeout: time.Second, KillTimeout: time.Second, WorkingDirs: []string{dir}}, log)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cfg := Config{ShutdownTimeout: 3 * time.Second, token: "lifecycle_token"}
	done := make(chan error, 1)
	go func() { done <- serveWithSupervisor(ctx, cfg, listener, log, s) }()
	c := testRunnerClient(t, listener, cfg.token)
	require.NoError(t, c.Ready(ctx))

	failed := startRunnerTestChild(t, s, dir, "crash")
	exit, err := failed.Wait(ctx)
	require.NoError(t, err)
	require.Equal(t, 7, exit.ExitCode)
	require.NoError(t, failed.CloseIO())
	require.NoError(t, c.Ready(ctx))

	active := startRunnerTestChild(t, s, dir, "graceful")
	require.NoError(t, listener.Close())
	select {
	case err := <-done:
		require.ErrorIs(t, err, net.ErrClosed)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	exit, err = active.Wait(ctx)
	require.NoError(t, err)
	require.Equal(t, process.Terminated, exit.Reason)
	require.True(t, s.Status().Closed)
}

func TestRunnerDockerSupervisor(t *testing.T) {
	if os.Getenv("MOBIUS_TEST_RUNNER_DOCKER") != "1" {
		t.Skip("requires the Docker Sandbox test fixture")
	}
	cfg, err := LoadConfig(os.LookupEnv)
	require.NoError(t, err)
	dir := "/workspace"
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, unix.SIGTERM)
	defer stop()
	s := process.NewSupervisor(process.Config{
		StopTimeout: cfg.ProcessStopTimeout, KillTimeout: cfg.ProcessKillTimeout, WorkingDirs: []string{dir},
	}, log)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	done := make(chan error, 1)
	go func() { done <- serveWithSupervisor(ctx, cfg, listener, log, s) }()
	require.NoError(t, testRunnerClient(t, listener, cfg.token).Ready(ctx))
	active := startRunnerTestChild(t, s, dir, "docker")
	fmt.Println("phase3 child is ready")
	require.NoError(t, <-done)
	exit, err := active.Wait(t.Context())
	require.NoError(t, err)
	require.Equal(t, process.Terminated, exit.Reason)
	require.Equal(t, 0, exit.ExitCode)
	require.ErrorIs(t, unix.Kill(active.PID(), 0), unix.ESRCH)
	require.True(t, s.Status().Closed)
	fmt.Println("phase3 child terminated")
}
