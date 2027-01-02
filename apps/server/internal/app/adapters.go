package app

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/drafts"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/push"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
)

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
