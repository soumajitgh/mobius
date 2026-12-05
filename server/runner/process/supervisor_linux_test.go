package process

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

func TestManagedProcessHelper(t *testing.T) {
	index := slices.Index(os.Args, "--")
	if index < 0 {
		return
	}
	args := os.Args[index+1:]
	switch args[0] {
	case "echo":
		fmt.Fprintln(os.Stderr, "diagnostic")
		fmt.Fprintln(os.Stdout, args[1])
		_, _ = io.Copy(os.Stdout, os.Stdin)
	case "env":
		fmt.Fprintln(os.Stdout, strings.Join(os.Environ(), "\n"))
	case "exit":
		fmt.Fprintln(os.Stdout, "final output")
		code, _ := strconv.Atoi(args[1])
		os.Exit(code)
	case "output":
		block := bytes.Repeat([]byte("a"), 64*1024)
		for range 32 {
			_, _ = os.Stdout.Write(block)
			_, _ = os.Stderr.Write(block)
		}
	case "graceful":
		term := make(chan os.Signal, 1)
		signal.Notify(term, unix.SIGTERM)
		fmt.Fprintln(os.Stdout, os.Getpid())
		<-term
		fmt.Fprintln(os.Stdout, "terminated")
	case "ignore", "descendant-child":
		signal.Ignore(unix.SIGTERM)
		fmt.Fprintln(os.Stdout, os.Getpid())
		if args[0] == "descendant-child" {
			ready := os.NewFile(3, "ready")
			_, _ = ready.Write([]byte{1})
			_ = ready.Close()
		}
		for {
			time.Sleep(time.Hour)
		}
	case "descendant", "other-group":
		ready, childReady, err := os.Pipe()
		if err != nil {
			os.Exit(1)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^TestManagedProcessHelper$", "--", "descendant-child")
		cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
		cmd.ExtraFiles = []*os.File{childReady}
		if args[0] == "other-group" {
			cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		}
		if err := cmd.Start(); err != nil {
			os.Exit(1)
		}
		_ = childReady.Close()
		if _, err := io.ReadFull(ready, make([]byte, 1)); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	default:
		os.Exit(2)
	}
	os.Exit(0)
}

func newTestSupervisor(t *testing.T, stop, kill time.Duration) (*Supervisor, ProcessSpec, context.Context) {
	t.Helper()
	root := t.TempDir()
	s := NewSupervisor(Config{StopTimeout: stop, KillTimeout: kill, WorkingDirs: []string{root}}, slog.New(slog.DiscardHandler))
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.Shutdown(ctx)
	})
	executable, err := os.Executable()
	require.NoError(t, err)
	return s, ProcessSpec{Executable: executable, WorkingDir: root}, ctx
}

func helper(spec ProcessSpec, args ...string) ProcessSpec {
	spec.Args = append([]string{"-test.run=^TestManagedProcessHelper$", "--"}, args...)
	if args[0] != "env" {
		spec.Env = append(spec.Env, "GORACE=atexit_sleep_ms=0")
	}
	return spec
}

func readAll(t *testing.T, r io.Reader) string {
	t.Helper()
	output, err := io.ReadAll(r)
	require.NoError(t, err)
	return string(output)
}

func readReadyPID(t *testing.T, r *bufio.Reader) int {
	t.Helper()
	line, err := r.ReadString('\n')
	require.NoError(t, err)
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	require.NoError(t, err)
	require.Greater(t, pid, 1)
	return pid
}

func TestProcessStreamsAndExit(t *testing.T) {
	s, spec, ctx := newTestSupervisor(t, time.Second, time.Second)
	p, err := s.Start(helper(spec, "echo", "a; $(literal)"))
	require.NoError(t, err)
	_, err = io.WriteString(p.Stdin(), "from stdin\n")
	require.NoError(t, err)
	require.NoError(t, p.Stdin().Close())
	result, err := p.Wait(ctx)
	require.NoError(t, err)
	require.Equal(t, Completed, result.Reason)
	require.Equal(t, p.PID(), result.PID)
	require.False(t, result.FinishedAt.Before(result.StartedAt))

	_, err = s.Start(spec)
	require.ErrorIs(t, err, ErrProcessIOOpen)
	require.Equal(t, "a; $(literal)\nfrom stdin\n", readAll(t, p.Stdout()))
	require.Equal(t, "diagnostic\n", readAll(t, p.Stderr()))
	require.NoError(t, p.CloseIO())
	require.NoError(t, p.CloseIO())

	p, err = s.Start(helper(spec, "exit", "7"))
	require.NoError(t, err)
	result, err = p.Wait(ctx)
	require.NoError(t, err)
	require.Equal(t, ExitFailed, result.Reason)
	require.Equal(t, 7, result.ExitCode)
	again, err := p.Wait(ctx)
	require.NoError(t, err)
	require.Equal(t, result, again)
	require.Equal(t, "final output\n", readAll(t, p.Stdout()))
	status := s.Status()
	require.Equal(t, Exited, status.State)
	require.Equal(t, result, *status.LastExit)
	status.LastExit.ExitCode = 123
	require.Equal(t, 7, s.Status().LastExit.ExitCode)
}

func TestProcessEnvironment(t *testing.T) {
	t.Setenv("MOBIUS_RUNNER_TOKEN", "runner-secret")
	t.Setenv("MOBIUS_SECRET_TOKEN", "server-secret")
	t.Setenv("INHERITED_TEST_VAR", "not-for-child")
	s, spec, ctx := newTestSupervisor(t, time.Second, time.Second)
	spec = helper(spec, "env")
	p, err := s.Start(spec)
	require.NoError(t, err)
	require.Equal(t, "\n", readAll(t, p.Stdout()))
	require.NoError(t, p.CloseIO())
	_, err = p.Wait(ctx)
	require.NoError(t, err)

	spec.Env = []string{"EXPLICIT_TEST_VAR=value=with=equals"}
	p, err = s.Start(spec)
	require.NoError(t, err)
	require.Equal(t, "EXPLICIT_TEST_VAR=value=with=equals\n", readAll(t, p.Stdout()))
	_, err = p.Wait(ctx)
	require.NoError(t, err)
}

func TestProcessLargeOutput(t *testing.T) {
	s, spec, ctx := newTestSupervisor(t, time.Second, time.Second)
	p, err := s.Start(helper(spec, "output"))
	require.NoError(t, err)
	type drain struct {
		count int64
		err   error
	}
	output := make(chan drain, 2)
	for _, r := range []io.Reader{p.Stdout(), p.Stderr()} {
		go func() {
			count, err := io.Copy(io.Discard, r)
			output <- drain{count, err}
		}()
	}
	for range 2 {
		select {
		case got := <-output:
			require.NoError(t, got.err)
			require.EqualValues(t, 2*1024*1024, got.count)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	result, err := p.Wait(ctx)
	require.NoError(t, err)
	require.Equal(t, Completed, result.Reason)
}

func TestProcessStopAndWait(t *testing.T) {
	for _, tc := range []struct {
		mode       string
		reason     ExitReason
		signal     string
		wantOutput string
	}{
		{"graceful", Terminated, "", "terminated\n"},
		{"ignore", Killed, unix.SIGKILL.String(), ""},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			s, spec, ctx := newTestSupervisor(t, 150*time.Millisecond, time.Second)
			p, err := s.Start(helper(spec, tc.mode))
			require.NoError(t, err)
			out := bufio.NewReader(p.Stdout())
			require.Equal(t, p.PID(), readReadyPID(t, out))
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			_, err = p.Wait(cancelled)
			require.ErrorIs(t, err, context.Canceled)
			_, err = s.Start(spec)
			require.ErrorIs(t, err, ErrProcessAlreadyRunning)
			if tc.reason == Killed {
				require.ErrorIs(t, s.Stop(cancelled), context.Canceled)
			}

			completed := make(chan error, 8)
			var waiters sync.WaitGroup
			for range 4 {
				waiters.Go(func() { completed <- s.Stop(ctx) })
				waiters.Go(func() {
					result, err := p.Wait(ctx)
					if err == nil && result.Reason != tc.reason {
						err = fmt.Errorf("exit reason %q, want %q", result.Reason, tc.reason)
					}
					completed <- err
				})
			}
			waiters.Wait()
			close(completed)
			for err := range completed {
				require.NoError(t, err)
			}
			require.NoError(t, s.Stop(ctx))
			result, err := p.Wait(ctx)
			require.NoError(t, err)
			require.Equal(t, tc.signal, result.Signal)
			require.Equal(t, tc.reason == Killed, s.Status().ForcedKill)
			require.Equal(t, tc.wantOutput, readAll(t, out))
		})
	}
}

func TestProcessExternalSignal(t *testing.T) {
	s, spec, ctx := newTestSupervisor(t, time.Second, time.Second)
	p, err := s.Start(helper(spec, "ignore"))
	require.NoError(t, err)
	readReadyPID(t, bufio.NewReader(p.Stdout()))
	require.NoError(t, unix.Kill(p.PID(), unix.SIGINT))
	result, err := p.Wait(ctx)
	require.NoError(t, err)
	require.Equal(t, Signaled, result.Reason)
	require.Equal(t, unix.SIGINT.String(), result.Signal)
	require.Equal(t, -1, result.ExitCode)
}

func TestProcessLeaderExitsBeforeDescendant(t *testing.T) {
	s, spec, ctx := newTestSupervisor(t, 150*time.Millisecond, 2*time.Second)
	unrelated, unrelatedSpec, _ := newTestSupervisor(t, 150*time.Millisecond, time.Second)
	other, err := unrelated.Start(helper(unrelatedSpec, "ignore"))
	require.NoError(t, err)
	readReadyPID(t, bufio.NewReader(other.Stdout()))

	p, err := s.Start(helper(spec, "descendant"))
	require.NoError(t, err)
	out := bufio.NewReader(p.Stdout())
	descendant := readReadyPID(t, out)
	require.NotEqual(t, p.PID(), descendant)
	result, err := p.Wait(ctx)
	require.NoError(t, err)
	require.Equal(t, Completed, result.Reason)
	require.NoError(t, s.Stop(ctx))
	require.True(t, s.Status().ForcedKill)
	require.ErrorIs(t, unix.Kill(descendant, 0), unix.ESRCH)
	require.Equal(t, "", readAll(t, out))
	require.NoError(t, unix.Kill(other.PID(), 0))
}

func TestProcessCleanupTimeoutBlocksReuse(t *testing.T) {
	s, spec, ctx := newTestSupervisor(t, time.Nanosecond, time.Nanosecond)
	p, err := s.Start(helper(spec, "ignore"))
	require.NoError(t, err)
	readReadyPID(t, bufio.NewReader(p.Stdout()))
	require.ErrorIs(t, s.Stop(ctx), ErrProcessStopTimeout)
	require.ErrorIs(t, s.Status().CleanupErr, ErrProcessCleanupFailed)
	_, err = s.Start(spec)
	require.ErrorIs(t, err, ErrProcessCleanupFailed)
	_, err = p.Wait(ctx)
	require.NoError(t, err)
	require.ErrorIs(t, s.Shutdown(ctx), ErrProcessCleanupFailed)
}

func TestProcessReportsDescendantInAnotherGroup(t *testing.T) {
	s, spec, ctx := newTestSupervisor(t, time.Second, time.Second)
	p, err := s.Start(helper(spec, "other-group"))
	require.NoError(t, err)
	descendant := readReadyPID(t, bufio.NewReader(p.Stdout()))
	t.Cleanup(func() { _ = unix.Kill(descendant, unix.SIGKILL) })
	result, err := p.Wait(ctx)
	require.NoError(t, err)
	require.Equal(t, Completed, result.Reason)
	require.ErrorContains(t, s.Stop(ctx), "outside the process group")
	_, err = s.Start(spec)
	require.ErrorIs(t, err, ErrProcessCleanupFailed)
}

func TestProcessCloseIOUnblocksStreams(t *testing.T) {
	s, spec, ctx := newTestSupervisor(t, 100*time.Millisecond, time.Second)
	p, err := s.Start(helper(spec, "ignore"))
	require.NoError(t, err)
	readReadyPID(t, bufio.NewReader(p.Stdout()))
	errs := make(chan error, 2)
	go func() {
		_, err := p.Stdout().Read(make([]byte, 1))
		errs <- err
	}()
	go func() {
		_, err := p.Stdin().Write(make([]byte, 1024*1024))
		errs <- err
	}()
	require.NoError(t, p.CloseIO())
	for range 2 {
		select {
		case err := <-errs:
			require.ErrorIs(t, err, os.ErrClosed)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	require.Equal(t, Running, s.Status().State)
	require.NoError(t, s.Stop(ctx))
}

func TestProcessConcurrentStartsReserveOneSlot(t *testing.T) {
	s, spec, ctx := newTestSupervisor(t, time.Second, time.Second)
	const starts = 8
	start := make(chan struct{})
	results := make(chan error, starts)
	for range starts {
		go func() {
			<-start
			_, err := s.Start(helper(spec, "graceful"))
			results <- err
		}()
	}
	close(start)
	launched := 0
	for range starts {
		if err := <-results; err == nil {
			launched++
		} else {
			require.ErrorIs(t, err, ErrProcessAlreadyRunning)
		}
	}
	require.Equal(t, 1, launched)
	require.NoError(t, s.Shutdown(ctx))
}

func TestProcessConcurrentStartAndShutdown(t *testing.T) {
	const starts = 8
	for range 5 {
		s, spec, ctx := newTestSupervisor(t, time.Second, time.Second)
		start := make(chan struct{})
		results := make(chan error, starts)
		var wg sync.WaitGroup
		for range starts {
			wg.Go(func() {
				<-start
				_, err := s.Start(helper(spec, "graceful"))
				results <- err
			})
		}
		close(start)
		require.NoError(t, s.Shutdown(ctx))
		wg.Wait()
		close(results)
		launched := 0
		for err := range results {
			if err == nil {
				launched++
			} else {
				require.True(t, err == ErrProcessAlreadyRunning || err == ErrSupervisorClosed, "%v", err)
			}
		}
		require.LessOrEqual(t, launched, 1)
		_, err := s.Start(spec)
		require.ErrorIs(t, err, ErrSupervisorClosed)
	}
}

func TestProcessFailedLaunchAndDescriptorReuse(t *testing.T) {
	s, spec, ctx := newTestSupervisor(t, time.Second, time.Second)
	listFDs := func() int {
		fds, err := os.ReadDir("/proc/self/fd")
		require.NoError(t, err)
		return len(fds)
	}
	launchAndClose := func() {
		p, err := s.Start(helper(spec, "exit", "0"))
		require.NoError(t, err)
		_, err = p.Wait(ctx)
		require.NoError(t, err)
		require.NoError(t, p.CloseIO())
	}
	launchAndClose()
	baseline := listFDs()
	bad := spec
	bad.Executable = filepath.Join(spec.WorkingDir, "invalid-format")
	require.NoError(t, os.WriteFile(bad.Executable, []byte("unrecognized executable format"), 0o700))
	for range 12 {
		_, err := s.Start(bad)
		require.ErrorIs(t, err, ErrProcessStartFailed)
		require.Equal(t, Failed, s.Status().State)
		launchAndClose()
	}
	require.Equal(t, baseline, listFDs())
}
