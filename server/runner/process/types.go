// Package process supervises a single Linux subprocess inside the Runner.
package process

import (
	"errors"
	"time"
)

var (
	ErrInvalidSpec           = errors.New("invalid process specification")
	ErrProcessAlreadyRunning = errors.New("a managed process is already active")
	ErrProcessStartFailed    = errors.New("start managed process")
	ErrSupervisorClosed      = errors.New("process supervisor is closed")
	ErrProcessStopTimeout    = errors.New("managed process stop timed out")
	ErrProcessCleanupFailed  = errors.New("managed process cleanup failed")
	ErrProcessIOOpen         = errors.New("previous process output streams are still open")
	ErrUnsupportedPlatform   = errors.New("process supervision requires Linux")
)

type Config struct {
	StopTimeout time.Duration
	KillTimeout time.Duration
	WorkingDirs []string
}

type ProcessSpec struct {
	Executable string
	Args       []string
	Env        []string
	WorkingDir string
}

type State string

const (
	Idle     State = "idle"
	Starting State = "starting"
	Running  State = "running"
	Stopping State = "stopping"
	Exited   State = "exited"
	Failed   State = "failed"
)

type ExitReason string

const (
	Completed  ExitReason = "completed"
	ExitFailed ExitReason = "failed"
	Terminated ExitReason = "terminated"
	Killed     ExitReason = "killed"
	Signaled   ExitReason = "signaled"
)

type ExitResult struct {
	PID        int
	ExitCode   int
	Signal     string
	Reason     ExitReason
	StartedAt  time.Time
	FinishedAt time.Time
}

type ProcessStatus struct {
	State      State
	PID        int
	Closed     bool
	LastExit   *ExitResult
	ForcedKill bool
	CleanupErr error
}
