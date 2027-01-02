package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/drafts"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/push"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"gorm.io/gorm"
)

type sandboxStoreAdapter struct {
	db *gorm.DB
}

func (a sandboxStoreAdapter) ProjectSandboxImage(ctx context.Context, projectID string) (string, error) {
	var row struct {
		SandboxImage string `gorm:"column:sandbox_image"`
	}
	err := a.db.WithContext(ctx).
		Table("projects").
		Select("sandbox_image").
		Where("id = ? AND deleted_at IS NULL", projectID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", sandbox.ErrProjectNotFound
	}
	return row.SandboxImage, err
}

func (a sandboxStoreAdapter) SessionProfile(ctx context.Context, sessionID string) (uuid.UUID, string, bool, error) {
	var row struct{ OwnerID, ProfileID string }
	err := a.db.WithContext(ctx).
		Table("project_sessions").
		Select("owner_id, profile_id").
		Where("id = ?", sessionID).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return uuid.Nil, "", false, nil
	}
	if err != nil {
		return uuid.Nil, "", false, err
	}
	owner, err := uuid.Parse(row.OwnerID)
	if err != nil {
		return uuid.Nil, "", false, fmt.Errorf("parse session owner: %w", err)
	}
	return owner, row.ProfileID, true, nil
}

func (a sandboxStoreAdapter) SessionExists(ctx context.Context, projectID, sessionID string) (bool, error) {
	var count int64
	err := a.db.WithContext(ctx).
		Table("project_sessions s").
		Joins("JOIN projects p ON p.id = s.project_id").
		Where("s.id = ? AND p.id = ? AND p.deleted_at IS NULL", sessionID, projectID).
		Count(&count).Error
	return count > 0, err
}

func (a sandboxStoreAdapter) SetContainerID(ctx context.Context, sessionID, containerID string) error {
	return a.db.WithContext(ctx).
		Table("project_sessions").
		Where("id = ?", sessionID).
		Update("container_id", containerID).Error
}

type sandboxMetricsAdapter struct {
	metrics sandbox.ContainerMetrics
}

func (a sandboxMetricsAdapter) Running(ctx context.Context) ([]monitoring.Runtime, error) {
	found, err := a.metrics.Running(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]monitoring.Runtime, len(found))
	for i, c := range found {
		out[i] = monitoring.Runtime{
			ProjectID:   c.ProjectID,
			SessionID:   c.SessionID,
			ContainerID: c.ContainerID,
			Status:      c.Status,
		}
	}
	return out, nil
}

func (a sandboxMetricsAdapter) Stats(ctx context.Context, id string) (monitoring.Counters, error) {
	u, err := a.metrics.Stats(ctx, id)
	if err != nil {
		return monitoring.Counters{}, err
	}
	return monitoring.Counters{
		Read: u.Read, CPUNanos: u.CPUNanos, OnlineCPUs: u.OnlineCPUs, MemUsed: u.MemUsed, MemLimit: u.MemLimit,
		PIDs: u.PIDs, PIDLimit: u.PIDLimit, NetRx: u.NetRx, NetTx: u.NetTx, DiskRead: u.DiskRead, DiskWrite: u.DiskWrite,
	}, nil
}

type prDraftAdapter struct {
	gen *drafts.EinoPRDraftGenerator
}

func (a prDraftAdapter) GeneratePRDraft(ctx context.Context, owner uuid.UUID, in session.PRDraftInput) (session.PRDraft, error) {
	draft, err := a.gen.GeneratePRDraft(ctx, owner, drafts.PRDraftInput{
		SessionTitle: in.SessionTitle,
		Branch:       in.Branch,
		Base:         in.Base,
		CommitLog:    in.CommitLog,
		DiffSummary:  in.DiffSummary,
	})
	if errors.Is(err, drafts.ErrInvalid) {
		return session.PRDraft{}, session.ErrInvalid
	}
	if err != nil {
		return session.PRDraft{}, err
	}
	return session.PRDraft{
		Title:         draft.Title,
		Body:          draft.Body,
		CommitMessage: draft.CommitMessage,
		Generated:     draft.Generated,
	}, nil
}

type pushNotifierAdapter struct {
	expo *push.Expo
}

func (a pushNotifierAdapter) Notify(n session.Notification) {
	a.expo.Notify(push.Notification{
		OwnerID:   n.OwnerID,
		ProjectID: n.ProjectID,
		SessionID: n.SessionID,
		Kind:      push.NotificationKind(n.Kind),
		Title:     n.Title,
		Body:      n.Body,
	})
}
