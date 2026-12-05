package process

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"sync"
	"time"
)

// Supervisor owns the lifecycle of at most one managed process at a time.
type Supervisor struct {
	cfg Config
	log *slog.Logger

	mu      sync.Mutex
	status  ProcessStatus
	current *Process

	shutdownDone chan struct{}
	shutdownErr  error // Written once before shutdownDone closes.
}

func NewSupervisor(cfg Config, log *slog.Logger) *Supervisor {
	cfg.WorkingDirs = slices.Clone(cfg.WorkingDirs)
	return &Supervisor{cfg: cfg, log: log, status: ProcessStatus{State: Idle}}
}

func (s *Supervisor) Status() ProcessStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	status := s.status
	if status.LastExit != nil {
		last := *status.LastExit
		status.LastExit = &last
	}
	return status
}

func (s *Supervisor) Start(spec ProcessSpec) (*Process, error) {
	s.mu.Lock()
	switch {
	case s.status.Closed:
		s.mu.Unlock()
		return nil, ErrSupervisorClosed
	case s.status.CleanupErr != nil:
		err := s.status.CleanupErr
		s.mu.Unlock()
		return nil, err
	case s.status.State == Starting || s.status.State == Running || s.status.State == Stopping:
		s.mu.Unlock()
		return nil, ErrProcessAlreadyRunning
	case s.current != nil && (!s.current.stdout.closed.Load() || !s.current.stderr.closed.Load()):
		s.mu.Unlock()
		return nil, ErrProcessIOOpen
	case !supportsProcesses:
		s.mu.Unlock()
		return nil, ErrUnsupportedPlatform
	}
	p := &Process{stop: make(chan struct{}), cleanupDone: make(chan struct{}), done: make(chan struct{})}
	s.current = p
	s.status.State = Starting
	s.status.PID = 0
	s.status.ForcedKill = false
	s.mu.Unlock()

	cmd, err := spec.command(s.cfg.WorkingDirs)
	if err != nil {
		return nil, s.failStart(p, err, nil)
	}
	closeChildEnds, err := p.openPipes(cmd)
	if err != nil {
		return nil, s.failStart(p, fmt.Errorf("%w: create pipes: %w", ErrProcessStartFailed, withoutPath(err)), closeChildEnds())
	}
	p.startedAt = time.Now()
	err = startCommand(cmd)
	closeErr := closeChildEnds()
	if err != nil {
		return nil, s.failStart(p, fmt.Errorf("%w: %w", ErrProcessStartFailed, withoutPath(err)), closeErr)
	}
	p.pid = cmd.Process.Pid

	s.mu.Lock()
	s.status.PID = p.pid
	if s.status.State == Starting {
		s.status.State = Running
	}
	s.mu.Unlock()
	s.log.Debug("Managed process started", "pid", p.pid)
	go s.monitor(p, cmd, closeErr)
	return p, nil
}

func (s *Supervisor) failStart(p *Process, startErr, closeErr error) error {
	cleanupErr := errors.Join(closeErr, p.CloseIO())
	if cleanupErr != nil {
		cleanupErr = fmt.Errorf("%w: close launch pipes: %w", ErrProcessCleanupFailed, cleanupErr)
	}
	s.mu.Lock()
	s.status.State = Failed
	s.status.CleanupErr = cleanupErr
	p.cleanupErr = cleanupErr
	if cleanupErr == nil {
		s.current = nil
	}
	close(p.cleanupDone)
	s.mu.Unlock()
	return errors.Join(startErr, cleanupErr)
}

func (s *Supervisor) Stop(ctx context.Context) error {
	s.mu.Lock()
	p := s.requestStopLocked()
	s.mu.Unlock()
	return waitForCleanup(ctx, p)
}

// StopProcess stops the process owned by a particular adapter. A stale handle
// can observe its own cleanup but cannot stop a replacement process.
func (s *Supervisor) StopProcess(ctx context.Context, p *Process) error {
	s.mu.Lock()
	if p != nil && s.current == p {
		s.requestStopLocked()
	}
	s.mu.Unlock()
	return waitForCleanup(ctx, p)
}

func waitForCleanup(ctx context.Context, p *Process) error {
	if p == nil {
		return nil
	}
	if err := waitFor(ctx, p.cleanupDone); err != nil {
		return err
	}
	return p.cleanupErr
}

// Shutdown rejects new processes as soon as it is called, even if ctx is done.
func (s *Supervisor) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	if !s.status.Closed {
		s.status.Closed = true
		s.shutdownDone = make(chan struct{})
		p := s.requestStopLocked()
		go s.finishShutdown(p)
	}
	done := s.shutdownDone
	s.mu.Unlock()
	if err := waitFor(ctx, done); err != nil {
		return err
	}
	return s.shutdownErr
}

func (s *Supervisor) requestStopLocked() *Process {
	if s.status.State == Starting || s.status.State == Running {
		s.status.State = Stopping
		close(s.current.stop)
	}
	return s.current
}

func (s *Supervisor) finishShutdown(p *Process) {
	if p != nil {
		<-p.cleanupDone
		s.shutdownErr = p.cleanupErr
		if err := p.CloseIO(); err != nil {
			s.shutdownErr = errors.Join(s.shutdownErr, fmt.Errorf("%w: close process streams: %w", ErrProcessCleanupFailed, err))
		}
	}
	close(s.shutdownDone)
}

func (s *Supervisor) markStopping() {
	s.mu.Lock()
	s.requestStopLocked()
	s.mu.Unlock()
}

func (s *Supervisor) finishProcess(p *Process, result ExitResult, waitErr error, forced bool, cleanupErr error) {
	s.mu.Lock()
	s.status.State = Exited
	if result.Reason != "" {
		p.exit = result
		s.status.LastExit = &p.exit
	}
	p.waitErr = waitErr
	close(p.done)
	finishedCleanup := s.finishCleanupLocked(p, forced, cleanupErr)
	s.mu.Unlock()
	if finishedCleanup && cleanupErr != nil {
		s.log.Warn("Managed process cleanup failed", "pid", p.pid, "error", cleanupErr)
	}
	s.log.Debug("Managed process exited", "pid", p.pid, "exit_code", result.ExitCode, "signal", result.Signal,
		"reason", result.Reason, "duration", result.FinishedAt.Sub(result.StartedAt), "forced_cleanup", forced)
}

func (s *Supervisor) finishCleanupLocked(p *Process, forced bool, err error) bool {
	select {
	case <-p.cleanupDone:
		return false
	default:
	}
	p.cleanupErr = err
	s.status.CleanupErr = err
	s.status.ForcedKill = forced
	close(p.cleanupDone)
	return true
}

func withoutPath(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}
