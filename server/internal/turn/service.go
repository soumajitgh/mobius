// Package turn validates and durably submits prompts for owned agent sessions.
package turn

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/runner/protocol"
)

const MaxPromptBytes = protocol.MaxPromptBytes

var (
	ErrInvalidInput        = errors.New("invalid turn input")
	ErrIdempotencyConflict = errors.New("idempotency_conflict")
	ErrTurnAlreadyActive   = errors.New("turn_already_active")
	ErrSessionNotAccepting = errors.New("session_not_accepting_turns")
	ErrStorageBusy         = errors.New("turn storage temporarily busy")

	// ErrInsertCollision identifies a uniqueness failure on an attempted insert.
	ErrInsertCollision = errors.New("turn insert collided with a unique constraint")
)

type Status string

const (
	Queued          Status = "queued"
	Dispatching     Status = "dispatching"
	Running         Status = "running"
	WaitingApproval Status = "waiting_approval"
	Interrupting    Status = "interrupting"
	Unknown         Status = "unknown"
	Completed       Status = "completed"
	Failed          Status = "failed"
	Cancelled       Status = "cancelled"
	Interrupted     Status = "interrupted"
)

type Turn struct {
	ID              uuid.UUID
	SessionID       uuid.UUID
	ClientRequestID uuid.UUID
	Prompt          string
	Status          Status
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

type SubmitResult struct {
	Turn     Turn
	Replayed bool
}

type SubmissionTx interface {
	GetOwnedSession(context.Context, uuid.UUID, uuid.UUID) (session.Session, error)
	FindRequest(context.Context, uuid.UUID, uuid.UUID) (Turn, bool, error)
	InsertQueued(context.Context, Turn) error
	HasActive(context.Context, uuid.UUID) (bool, error)
}

type Store interface {
	Transact(context.Context, func(SubmissionTx) error) error
}

type Service struct {
	store Store
}

func New(store Store) *Service { return &Service{store: store} }

func (s *Service) SubmitTurn(ctx context.Context, actorUserID, sessionID, clientRequestID uuid.UUID, prompt string) (SubmitResult, error) {
	if clientRequestID == uuid.Nil {
		return SubmitResult{}, fmt.Errorf("%w: client_request_id must be a nonzero UUID", ErrInvalidInput)
	}
	if len(prompt) > MaxPromptBytes || !utf8.ValidString(prompt) || strings.TrimSpace(prompt) == "" {
		return SubmitResult{}, fmt.Errorf("%w: prompt must be nonblank UTF-8 text of at most %d bytes", ErrInvalidInput, MaxPromptBytes)
	}

	var result SubmitResult
	err := s.store.Transact(ctx, func(tx SubmissionTx) error {
		owned, err := tx.GetOwnedSession(ctx, actorUserID, sessionID)
		if err != nil {
			return err
		}
		if replay, found, err := findReplay(ctx, tx, sessionID, clientRequestID, prompt); err != nil || found {
			result = replay
			return err
		}
		if owned.Provider != session.OpenCode || owned.Status != session.Created {
			return ErrSessionNotAccepting
		}
		now := time.Now().UTC().Truncate(time.Microsecond)
		record := Turn{
			ID: uuid.New(), SessionID: sessionID, ClientRequestID: clientRequestID, Prompt: prompt,
			Status: Queued, CreatedAt: now, UpdatedAt: now,
		}
		if err := tx.InsertQueued(ctx, record); err != nil {
			return err
		}
		result = SubmitResult{Turn: record}
		return nil
	})
	if errors.Is(err, ErrInsertCollision) {
		return s.resolveCollision(ctx, actorUserID, sessionID, clientRequestID, prompt, err)
	}
	if err != nil {
		return SubmitResult{}, err
	}
	return result, nil
}

func (s *Service) resolveCollision(ctx context.Context, actorUserID, sessionID, clientRequestID uuid.UUID, prompt string, collision error) (SubmitResult, error) {
	var result SubmitResult
	err := s.store.Transact(ctx, func(tx SubmissionTx) error {
		if _, err := tx.GetOwnedSession(ctx, actorUserID, sessionID); err != nil {
			return err
		}
		if replay, found, err := findReplay(ctx, tx, sessionID, clientRequestID, prompt); err != nil || found {
			result = replay
			return err
		}
		active, err := tx.HasActive(ctx, sessionID)
		if err != nil {
			return err
		}
		if active {
			return ErrTurnAlreadyActive
		}
		return fmt.Errorf("resolve turn submission: %w", collision)
	})
	if err != nil {
		return SubmitResult{}, err
	}
	return result, nil
}

func findReplay(ctx context.Context, tx SubmissionTx, sessionID, requestID uuid.UUID, prompt string) (SubmitResult, bool, error) {
	record, found, err := tx.FindRequest(ctx, sessionID, requestID)
	if err != nil || !found {
		return SubmitResult{}, false, err
	}
	if record.Prompt != prompt {
		return SubmitResult{}, true, ErrIdempotencyConflict
	}
	return SubmitResult{Turn: record, Replayed: true}, true, nil
}
