package process

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	supportsProcesses = true
	groupPollInterval = 10 * time.Millisecond
)

func startCommand(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

type leaderExit struct {
	at  time.Time
	err error
}

func watchLeader(pid int, exited chan<- leaderExit) {
	var info unix.Siginfo
	for {
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOWAIT, nil)
		if !errors.Is(err, unix.EINTR) {
			exited <- leaderExit{at: time.Now(), err: err}
			return
		}
	}
}

type groupCleanup struct {
	pid      int
	exits    <-chan leaderExit
	leader   *leaderExit
	termSent bool
	forced   bool
	deadline time.Time
}

func (s *Supervisor) monitor(p *Process, cmd *exec.Cmd, pipeErr error) {
	exits := make(chan leaderExit, 1)
	go watchLeader(p.pid, exits)
	group := groupCleanup{pid: p.pid, exits: exits}
	select {
	case exit := <-exits:
		group.leader = &exit
	case <-p.stop:
	}
	s.markStopping()
	groupErr := group.terminate(s.cfg.StopTimeout, s.cfg.KillTimeout)
	cleanupErr := errors.Join(pipeErr, p.stdin.Close(), groupErr)
	if cleanupErr != nil {
		cleanupErr = fmt.Errorf("%w: %w", ErrProcessCleanupFailed, cleanupErr)
		// The leader may still be running. Publish the cleanup failure before
		// the sole waiter blocks reaping it, and keep this supervisor closed to reuse.
		s.mu.Lock()
		s.finishCleanupLocked(p, group.forced, cleanupErr)
		s.mu.Unlock()
		s.log.Warn("Managed process cleanup failed", "pid", p.pid, "error", cleanupErr)
	}

	waitErr := cmd.Wait()
	if cleanupErr == nil {
		if err := group.confirmGone(); err != nil {
			cleanupErr = fmt.Errorf("%w: %w", ErrProcessCleanupFailed, err)
		}
	}
	result, waitErr := group.exitResult(p, cmd, waitErr)
	if waitErr != nil {
		cleanupErr = errors.Join(cleanupErr, fmt.Errorf("%w: %w", ErrProcessCleanupFailed, waitErr))
	}
	s.finishProcess(p, result, waitErr, group.forced, cleanupErr)
}

func (g *groupCleanup) terminate(stop, kill time.Duration) error {
	grace := time.Now().Add(stop)
	g.deadline = grace.Add(kill)
	quiet, err := g.quiet(grace)
	if quiet {
		// The leader and its descendants may have exited before any stop request.
		g.deadline = time.Now().Add(kill)
		return nil
	}
	if g.leader != nil && errors.Is(g.leader.err, unix.ECHILD) {
		return err
	}
	if err == nil {
		err = signalGroup(g.pid, unix.SIGTERM)
		g.termSent = err == nil && g.leader == nil
		if err == nil {
			quiet, err = g.waitQuiet(grace)
			if quiet {
				return nil
			}
		}
	}
	if g.leader != nil && errors.Is(g.leader.err, unix.ECHILD) {
		return err
	}
	// Only the monitor can reap the leader. Until then its PID is reserved,
	// including when waitid has observed it as a zombie.
	if killErr := signalGroup(g.pid, unix.SIGKILL); killErr != nil {
		return errors.Join(err, killErr)
	}
	g.forced = true
	quiet, killErr := g.waitQuiet(g.deadline)
	if !quiet && killErr == nil {
		killErr = ErrProcessStopTimeout
	}
	return errors.Join(err, killErr)
}

func (g *groupCleanup) quiet(deadline time.Time) (bool, error) {
	if g.leader == nil {
		select {
		case exit := <-g.exits:
			g.leader = &exit
		default:
			return false, nil
		}
	}
	if g.leader.err != nil {
		return false, fmt.Errorf("observe process exit: %w", g.leader.err)
	}
	return noLiveMembers(g.pid, deadline)
}

func (g *groupCleanup) waitQuiet(deadline time.Time) (bool, error) {
	for {
		quiet, err := g.quiet(deadline)
		remaining := time.Until(deadline)
		if quiet || err != nil || remaining <= 0 {
			return quiet, err
		}
		time.Sleep(min(groupPollInterval, remaining))
	}
}

func (g *groupCleanup) confirmGone() error {
	// The leader has been reaped. Only probe the numeric ID from now on.
	for {
		err := unix.Kill(-g.pid, 0)
		if errors.Is(err, unix.ESRCH) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("confirm process group exit: %w", err)
		}
		remaining := time.Until(g.deadline)
		if remaining <= 0 {
			return ErrProcessStopTimeout
		}
		time.Sleep(min(groupPollInterval, remaining))
	}
}

func (g *groupCleanup) exitResult(p *Process, cmd *exec.Cmd, waitErr error) (ExitResult, error) {
	var exitErr *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exitErr) {
		return ExitResult{}, fmt.Errorf("wait for managed process: %w", withoutPath(waitErr))
	}
	finished := time.Now()
	if g.leader != nil && g.leader.err == nil {
		finished = g.leader.at
	}
	status := cmd.ProcessState.Sys().(syscall.WaitStatus)
	result := ExitResult{PID: p.pid, ExitCode: status.ExitStatus(), StartedAt: p.startedAt, FinishedAt: finished}
	if status.Signaled() {
		result.ExitCode = -1
		result.Signal = status.Signal().String()
	}
	switch {
	case status.Signal() == syscall.SIGKILL && g.forced:
		result.Reason = Killed
	case status.Signaled() && (status.Signal() != syscall.SIGTERM || !g.termSent):
		result.Reason = Signaled
	case g.termSent:
		result.Reason = Terminated
	case result.ExitCode == 0:
		result.Reason = Completed
	default:
		result.Reason = ExitFailed
	}
	return result, nil
}

func signalGroup(pid int, signal unix.Signal) error {
	if pid <= 1 {
		return errors.New("invalid managed process group ID")
	}
	if err := unix.Kill(-pid, signal); err != nil && !errors.Is(err, unix.ESRCH) {
		return fmt.Errorf("signal process group: %w", err)
	}
	return nil
}

// noLiveMembers excludes zombies, including the unreaped leader. A final
// kernel existence check after reaping also catches members missed during the scan.
func noLiveMembers(group int, deadline time.Time) (bool, error) {
	proc, err := os.Open("/proc")
	if err != nil {
		return false, fmt.Errorf("inspect process group: %w", withoutPath(err))
	}
	defer proc.Close()
	pgid := strconv.Itoa(group)
	for time.Now().Before(deadline) {
		entries, err := proc.Readdirnames(64)
		if err == io.EOF {
			return true, nil
		}
		if err != nil {
			return false, fmt.Errorf("enumerate process group: %w", withoutPath(err))
		}
		for _, name := range entries {
			pid, err := strconv.Atoi(name)
			if err != nil || pid < 1 {
				continue
			}
			stat, err := os.ReadFile("/proc/" + name + "/stat")
			if errors.Is(err, os.ErrNotExist) || errors.Is(err, unix.ESRCH) {
				continue
			}
			if err != nil {
				return false, fmt.Errorf("inspect process group member: %w", withoutPath(err))
			}
			line := string(stat)
			end := strings.LastIndexByte(line, ')')
			fields := strings.Fields(line[end+1:])
			if end < 0 || len(fields) < 4 {
				return false, errors.New("invalid process group status in /proc")
			}
			if fields[0] == "Z" || fields[0] == "X" {
				continue
			}
			if fields[2] == pgid {
				return false, nil
			}
			if fields[3] == pgid {
				return false, errors.New("live managed session member outside the process group")
			}
		}
	}
	return false, nil
}
