package api

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
)

// harnessDefaults reports the harness kind an owner's new sessions run when
// the request names none. The session manager implements it.
type harnessDefaults interface {
	DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error)
}

// newSessionHarness returns the requested harness kind, else the owner's
// default.
func newSessionHarness(ctx context.Context, sessions any, owner uuid.UUID, requested *SessionHarness) (string, error) {
	if requested != nil {
		return string(*requested), nil
	}
	if d, ok := sessions.(harnessDefaults); ok && d != nil {
		return d.DefaultHarness(ctx, owner)
	}
	return session.DefaultHarness, nil
}

// sessionViewFor builds the first-class Session API representation.
func sessionViewFor(s session.Session, sessions any, projectName string) Session {
	var busy, live bool
	if act, ok := sessions.(sessionActivity); ok && act != nil {
		busy = act.Running(s.ID)
		live = act.Live(s.ID)
	} else if turns, ok := sessions.(turnTracker); ok && turns != nil {
		busy = turns.Running(s.ID)
	}
	var browserRunning bool
	if b, ok := sessions.(sessionBrowser); ok && b != nil {
		browserRunning = b.BrowserRunning(s.ID)
	}
	approval := SessionApproval(s.Approval)
	if approval == "" {
		approval = SessionApprovalAuto
	}
	view := Session{
		HarnessKind:    SessionHarness(sessionHarnessKind(s)),
		Id:             s.ID,
		ProjectId:      s.ProjectID,
		Title:          s.Title,
		Status:         SessionStatus(s.Status),
		Busy:           busy,
		Live:           live,
		BrowserRunning: browserRunning,
		Lifecycle:      computeSessionLifecycle(s, busy, live, sessions != nil),
		Starred:        s.Starred(),
		Branch:         protocol.Branch(s.ID),
		Harness:        s.Harness,
		Approval:       approval,
		LastError:      s.LastError,
		CreatedAt:      s.CreatedAt.UTC(),
		UpdatedAt:      s.UpdatedAt.UTC(),
	}
	if s.ProfileID != "" {
		view.ProfileId = &s.ProfileID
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

// loadOwnedSession fetches a session by path sessionId and verifies ownership.
func (h sessionHandlers) loadOwnedSession(w http.ResponseWriter, r *http.Request) (*session.Session, bool) {
	id := chi.URLParam(r, "sessionId")
	if !nanoid.Valid(id) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return nil, false
	}
	s, err := h.Sessions.Get(r.Context(), id)
	if err != nil {
		h.fail(w, "get session", err)
		return nil, false
	}
	if s == nil || s.OwnerID != middleware.Principal(r).User.ID {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return nil, false
	}
	return s, true
}
