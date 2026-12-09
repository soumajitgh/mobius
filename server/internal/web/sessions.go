package web

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/web/templates/components"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
)

// SessionManager is the part of session.Manager the dashboard uses.
type SessionManager interface {
	Create(context.Context, session.CreateRequest) (*session.Session, error)
	Start(context.Context, string) error
	Get(context.Context, string) (*session.Session, error)
	List(context.Context, string) ([]session.Session, error)
	Delete(context.Context, string) error
}

const sessionsPath = "/web/sessions"

func (a projectAdmin) sessionRoutes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.With(limit).Post("/projects/{id}/sessions", a.createSession)
	r.Get("/sessions/{id}", a.sessionPage)
	r.Get("/sessions/{id}/status", a.sessionStatus)
	r.With(limit).Post("/sessions/{id}/start", a.startSession)
	r.Post("/sessions/{id}/delete", a.deleteSession)
}

// navSessions groups sessions by project for the sidebar.
func (a projectAdmin) navSessions(ctx context.Context) map[string][]components.NavSession {
	if a.Sessions == nil {
		return nil
	}
	sessions, err := a.Sessions.List(ctx, "")
	if err != nil {
		a.logger.Warnw("list sessions for navigation", "error", err)
		return nil
	}
	out := map[string][]components.NavSession{}
	for _, s := range sessions {
		out[s.ProjectID] = append(out[s.ProjectID], components.NavSession{ID: s.ID, Title: s.Title, Href: sessionsPath + "/" + s.ID})
	}
	return out
}

// sessionReady reports whether a sandbox can start sessions: it has a
// validated image and no build that would replace it is pending.
func sessionReady(s *sandbox.Sandbox, job sandbox.JobState) bool {
	return s != nil && s.ImageID != "" && !s.Building() && !job.Queued && !job.Running
}

func (a projectAdmin) canStartSession(ctx context.Context, projectID string) bool {
	s, err := a.Sandboxes.Get(ctx, projectID)
	if err != nil {
		return false
	}
	return sessionReady(s, a.Jobs.State(projectID))
}

// sessionRows lists a project's sessions on its page.
func (a projectAdmin) sessionRows(ctx context.Context, projectID string) ([]pages.SessionRow, error) {
	sessions, err := a.Sessions.List(ctx, projectID)
	if err != nil {
		return nil, err
	}
	rows := make([]pages.SessionRow, len(sessions))
	for i, s := range sessions {
		rows[i] = pages.SessionRow{ID: s.ID, Title: s.Title, Status: string(s.Status), StatusLabel: sessionStatusLabel(s.Status)}
	}
	return rows, nil
}

// sessionProfile picks the LLM profile for a new session: the one the form
// names, else the one that built the sandbox, else the first usable one.
func (a projectAdmin) sessionProfile(ctx context.Context, owner uuid.UUID, projectID, requested string) (string, error) {
	profiles, err := a.profiles(ctx, owner)
	if err != nil {
		return "", err
	}
	usable := func(id string) bool {
		return id != "" && slices.ContainsFunc(profiles, func(o pages.ProfileOption) bool { return o.ID == id })
	}
	if requested != "" {
		if usable(requested) {
			return requested, nil
		}
		return "", nil
	}
	if s, err := a.Sandboxes.Get(ctx, projectID); err == nil && usable(s.ProfileID) {
		return s.ProfileID, nil
	}
	if len(profiles) > 0 {
		return profiles[0].ID, nil
	}
	return "", nil
}

func (a projectAdmin) createSession(w http.ResponseWriter, r *http.Request) {
	p, ok := a.load(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	projectPage := projectsPath + "/" + p.ID
	if !a.canStartSession(r.Context(), p.ID) {
		redirectAdmin(w, r, projectPage+"?notice=sandbox")
		return
	}
	owner := middleware.Principal(r).User.ID
	profile, err := a.sessionProfile(r.Context(), owner, p.ID, r.PostForm.Get("profile"))
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	if profile == "" {
		redirectAdmin(w, r, projectPage+"?notice=profile")
		return
	}
	s, err := a.Sessions.Create(r.Context(), session.CreateRequest{ProjectID: p.ID, OwnerID: owner, ProfileID: profile})
	if err != nil {
		a.logger.Errorw("create session", "project", p.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, sessionsPath+"/"+s.ID)
}

// sessionNotice explains why the project page refused a new session.
func sessionNotice(code string) string {
	switch code {
	case "sandbox":
		return "Sessions start once the project's sandbox is built and no build is pending."
	case "profile":
		return "Save an LLM profile that uses an API key to start a session."
	}
	return ""
}

// loadSession returns the requested session when it belongs to the caller.
func (a projectAdmin) loadSession(w http.ResponseWriter, r *http.Request) (*session.Session, bool) {
	s, err := a.Sessions.Get(r.Context(), chi.URLParam(r, "id"))
	switch {
	case errors.Is(err, session.ErrNotFound):
		Error(w, r, http.StatusNotFound)
	case err != nil:
		Error(w, r, http.StatusServiceUnavailable)
	case s.OwnerID != middleware.Principal(r).User.ID:
		Error(w, r, http.StatusNotFound)
	default:
		return s, true
	}
	return nil, false
}

func sessionStatusLabel(s session.Status) string {
	switch s {
	case session.Starting:
		return "Starting"
	case session.Ready:
		return "Ready"
	}
	return "Failed"
}

func (a projectAdmin) sessionView(r *http.Request, s *session.Session) (pages.SessionPage, error) {
	view := pages.SessionPage{
		ID: s.ID, ProjectID: s.ProjectID, Title: s.Title,
		Status: string(s.Status), StatusLabel: sessionStatusLabel(s.Status), Error: s.LastError,
		Branch: protocol.Branch(s.ID), Worktree: protocol.Worktree(s.ID),
		Harness: s.Harness, HarnessSession: s.HarnessSessionID, Profile: s.ProfileID,
		Created: s.CreatedAt.Local().Format("2 Jan 2006, 15:04"),
	}
	if !s.StartedAt.IsZero() {
		view.Started = s.StartedAt.Local().Format("2 Jan 2006, 15:04")
	}
	p, err := a.Manager.Get(r.Context(), s.ProjectID)
	switch {
	case errors.Is(err, project.ErrNotFound):
		view.ProjectName = "Deleted project"
	case err != nil:
		return view, err
	default:
		view.ProjectName = p.Name
	}
	if profiles, err := a.profiles(r.Context(), s.OwnerID); err == nil {
		if i := slices.IndexFunc(profiles, func(o pages.ProfileOption) bool { return o.ID == s.ProfileID }); i >= 0 {
			view.Profile = profiles[i].Label
		}
	}
	return view, nil
}

func (a projectAdmin) sessionPage(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	view, err := a.sessionView(r, s)
	if err != nil {
		a.logger.Errorw("load session", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.SessionDetail(view))
}

// sessionStatus answers the landing page's poll while the session starts.
func (a projectAdmin) sessionStatus(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	view, err := a.sessionView(r, s)
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.SessionStatus(view))
}

func (a projectAdmin) startSession(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	if err := a.Sessions.Start(r.Context(), s.ID); err != nil && !errors.Is(err, session.ErrBusy) {
		a.logger.Errorw("start session", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, sessionsPath+"/"+s.ID)
}

func (a projectAdmin) deleteSession(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	if err := a.Sessions.Delete(r.Context(), s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
		a.logger.Errorw("delete session", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, projectsPath+"/"+s.ProjectID)
}
