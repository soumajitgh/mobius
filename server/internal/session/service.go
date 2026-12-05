// Package session manages owned coding-agent sessions.
package session

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/workspace"
)

var ErrNotFound = errors.New("agent session not found")

const (
	OpenCode       = "opencode"
	DefaultProfile = "default"
	Created        = "created"
)

type Session struct {
	ID                uuid.UUID
	UserID            uuid.UUID
	WorkspaceID       uuid.UUID
	Provider          string
	SandboxProfileID  string
	ProviderSessionID *string
	Status            string
	CreatedAt         time.Time
	UpdatedAt         time.Time
}

type CreateInput struct {
	WorkspaceID      uuid.UUID
	Provider         string
	SandboxProfileID string
}

type Store interface {
	InsertForOwnedWorkspace(context.Context, Session, func() error) error
	GetForUser(context.Context, uuid.UUID, uuid.UUID) (Session, error)
	ListForWorkspace(context.Context, uuid.UUID, uuid.UUID, int, int) ([]Session, error)
}

type Service struct {
	store           Store
	validateProfile func(provider, profile string) error
}

func New(store Store, validateProfile func(string, string) error) *Service {
	return &Service{store: store, validateProfile: validateProfile}
}

func (s *Service) Create(ctx context.Context, userID uuid.UUID, input CreateInput) (Session, error) {
	if input.Provider == "" {
		input.Provider = OpenCode
	}
	if input.SandboxProfileID == "" {
		input.SandboxProfileID = DefaultProfile
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	record := Session{ID: uuid.New(), UserID: userID, WorkspaceID: input.WorkspaceID, Provider: input.Provider,
		SandboxProfileID: input.SandboxProfileID, Status: Created, CreatedAt: now, UpdatedAt: now}
	if err := s.store.InsertForOwnedWorkspace(ctx, record, func() error {
		return s.validateProfile(record.Provider, record.SandboxProfileID)
	}); err != nil {
		return Session{}, err
	}
	return record, nil
}

func (s *Service) GetForUser(ctx context.Context, userID, id uuid.UUID) (Session, error) {
	return s.store.GetForUser(ctx, userID, id)
}

func (s *Service) ListForWorkspace(ctx context.Context, userID, workspaceID uuid.UUID, limit, offset int) ([]Session, error) {
	limit, err := workspace.PageLimit(limit, offset)
	if err != nil {
		return nil, err
	}
	return s.store.ListForWorkspace(ctx, userID, workspaceID, limit, offset)
}
