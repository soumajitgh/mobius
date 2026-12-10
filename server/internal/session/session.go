// Package session manages harness sessions in a project's sandbox. Each
// session owns a Git worktree on its own branch inside the project workspace
// and a harness conversation that runs in it. Starting a session creates the
// worktree and starts the harness through the sandbox runner.
package session

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

var (
	ErrNotFound = errors.New("session not found")
	ErrInvalid  = errors.New("invalid session request")
	// ErrBusy reports a session that is starting or running a turn.
	ErrBusy = errors.New("session is busy")
	// ErrNotReady reports a session whose harness has not started.
	ErrNotReady = errors.New("session is not ready")
)

type Status string

const (
	Starting Status = "starting"
	Ready    Status = "ready"
	Failed   Status = "failed"
)

type Session struct {
	ID        string
	ProjectID string
	OwnerID   uuid.UUID
	ProfileID string
	Title     string
	Status    Status
	// LastError explains why the latest start failed.
	LastError string
	// Harness names the harness that last started, such as "OpenCode 2.4.5".
	Harness string
	// HarnessSessionID is the harness's own ID for this session's conversation.
	HarnessSessionID string
	// StartedAt is when the harness last started; zero if it never has.
	StartedAt time.Time
	CreatedAt time.Time
	UpdatedAt time.Time
}

type CreateRequest struct {
	ProjectID string
	OwnerID   uuid.UUID
	ProfileID string
}

func validID(id string) bool {
	parsed, err := uuid.Parse(id)
	return err == nil && parsed != uuid.Nil && parsed.String() == id
}
