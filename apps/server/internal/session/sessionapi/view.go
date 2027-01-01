package sessionapi

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/harness/harnessapi"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

func (h sessionHandlers) resolveHarness(ctx context.Context, owner uuid.UUID, requested *harnessapi.SessionHarness) (string, error) {
	if requested != nil {
		return string(*requested), nil
	}
	if h.harness != nil {
		return h.harness.DefaultHarness(ctx, owner)
	}
	return session.DefaultHarness, nil
}

func (h sessionHandlers) isBusy(id string) bool {
	if h.activity != nil {
		return h.activity.Running(id)
	}
	if h.turns != nil {
		return h.turns.Running(id)
	}
	return false
}

func (h sessionHandlers) isLive(id string) bool {
	return h.activity != nil && h.activity.Live(id)
}

func (h sessionHandlers) lifecycleOf(s session.Session) SessionLifecycle {
	return computeSessionLifecycle(s, h.isBusy(s.ID), h.isLive(s.ID), h.activity != nil || h.turns != nil)
}

func (h sessionHandlers) sessionView(s session.Session, projectName string) Session {
	busy := h.isBusy(s.ID)
	live := h.isLive(s.ID)
	browserRunning := h.browser != nil && h.browser.BrowserRunning(s.ID)

	approval := SessionApproval(s.Approval)
	if approval == "" {
		approval = SessionApprovalAuto
	}
	view := Session{
		Id:             s.ID,
		ProjectId:      s.ProjectID,
		Title:          s.Title,
		Lifecycle:      computeSessionLifecycle(s, busy, live, h.activity != nil || h.turns != nil),
		BrowserRunning: browserRunning,
		Starred:        s.Starred(),
		Branch:         protocol.Branch(s.ID),
		Harness:        harnessapi.SessionHarness(sessionHarnessKind(s)),
		HarnessVersion: s.Harness,
		Approval:       approval,
		LastError:      s.LastError,
		CreatedAt:      s.CreatedAt.UTC(),
		UpdatedAt:      s.UpdatedAt.UTC(),
	}
	if s.ProfileID != "" {
		pid := s.ProfileID
		view.ProfileId = &pid
	}
	if projectName != "" {
		name := projectName
		view.ProjectName = &name
	}
	if !s.StartedAt.IsZero() {
		started := s.StartedAt.UTC()
		view.StartedAt = &started
	}
	if s.PR != nil {
		view.PullRequest = pullRequestView(s.PR)
	}
	view.PromptCapabilities = &SessionPromptCapabilities{
		Image:           s.PromptCapabilities.Image,
		Audio:           s.PromptCapabilities.Audio,
		EmbeddedContext: s.PromptCapabilities.EmbeddedContext,
	}
	return view
}

func pullRequestView(pr *session.PullRequest) *SessionPullRequest {
	if pr == nil || pr.Number <= 0 {
		return nil
	}
	out := &SessionPullRequest{
		Number: pr.Number,
		Url:    pr.URL,
		State:  pr.State,
		Title:  pr.Title,
	}
	if pr.Base != "" {
		base := pr.Base
		out.Base = &base
	}
	if !pr.SyncedAt.IsZero() {
		synced := pr.SyncedAt.UTC()
		out.SyncedAt = &synced
	}
	return out
}

func computeSessionLifecycle(s session.Session, busy, live, hasTracker bool) SessionLifecycle {
	switch {
	case s.Status == session.Starting:
		return SessionLifecycleStarting
	case s.Status != session.Ready:
		return SessionLifecycleFailed
	case busy:
		return SessionLifecycleWorking
	case live || !hasTracker:
		return SessionLifecycleLive
	default:
		return SessionLifecycleIdle
	}
}

func (h sessionHandlers) projectName(ctx context.Context, projectID string) string {
	if h.Projects == nil || projectID == "" {
		return ""
	}
	p, err := h.Projects.Get(ctx, projectID)
	if err != nil || p == nil {
		return ""
	}
	return p.Name
}

func (h sessionHandlers) loadOwnedSession(ctx context.Context, id string) (*session.Session, error) {
	if !nanoid.Valid(id) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	s, err := h.Sessions.Get(ctx, id)
	if err != nil {
		return nil, h.fail("get session", err)
	}
	if s == nil || s.OwnerID != middleware.PrincipalFrom(ctx).User.ID {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	return s, nil
}
