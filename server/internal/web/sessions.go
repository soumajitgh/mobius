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

// SessionConversation is the transcript side of sessions: what the user sent
// to a session's harness and what the harness reported back.
type SessionConversation interface {
	// Transcript returns the session's stored events and whether a turn runs.
	Transcript(ctx context.Context, id string) (session.Transcript, error)
	// Subscribe sends the stored events after the given sequence number, then
	// new events as they happen, including streaming deltas. The channel
	// closes when ctx ends.
	Subscribe(ctx context.Context, id string, after int64) (<-chan session.Event, error)
	// Send starts a turn with the user's message. It returns session.ErrBusy
	// while a turn runs.
	Send(ctx context.Context, id, text string) error
	// Cancel stops the running turn, if there is one.
	Cancel(ctx context.Context, id string) error
	// SetProfile switches the session to another LLM profile between turns.
	// It returns session.ErrBusy during a turn and session.ErrInvalid for a
	// profile the harness cannot run.
	SetProfile(ctx context.Context, id, profileID string) error
	// SetApproval changes when the harness asks before acting, between
	// turns; it returns session.ErrBusy during a turn.
	SetApproval(ctx context.Context, id string, approval session.Approval) error
	// ReplyPermission answers the running turn's permission request. It
	// returns session.ErrInvalid when the request no longer waits.
	ReplyPermission(ctx context.Context, id, item, option string) error
}

// sessionURL is a session's page; other session routes extend it.
func sessionURL(projectID, id string) string {
	return projectsPath + "/" + projectID + "/sessions/" + id
}

func (a projectAdmin) sessionRoutes(r chi.Router, limit func(http.Handler) http.Handler) {
	const base = "/projects/{id}/sessions/{session}"
	r.With(limit).Post("/projects/{id}/sessions", a.createSession)
	r.Get(base, a.sessionPage)
	r.Get(base+"/status", a.sessionStatus)
	r.Get(base+"/stream", a.sessionStream)
	r.With(limit).Post(base+"/messages", a.sendMessage)
	r.Post(base+"/cancel", a.cancelTurn)
	r.Post(base+"/profile", a.setProfile)
	r.Post(base+"/approval", a.setApproval)
	r.Post(base+"/permission", a.answerPermission)
	r.With(limit).Post(base+"/start", a.startSession)
	r.Post(base+"/delete", a.deleteSession)
	// Session pages used to live outside their project.
	r.Get("/sessions/{session}", a.movedSession)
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
	activity, _ := a.Sessions.(sessionActivity)
	out := map[string][]components.NavSession{}
	for _, s := range sessions {
		url := sessionURL(s.ProjectID, s.ID)
		out[s.ProjectID] = append(out[s.ProjectID], components.NavSession{
			ID: s.ID, Title: s.Title, Href: url, Status: sandboxLifecycle(s, activity), DeleteAction: url + "/delete",
		})
	}
	return out
}

// sessionActivity reports what a session's sandbox is doing now. The session
// manager implements it; without it the sidebar knows only stored status.
type sessionActivity interface {
	// Running reports whether the agent is running a turn.
	Running(id string) bool
	// Live reports whether the sandbox is up with its harness attached.
	Live(id string) bool
}

// sandboxLifecycle picks the sidebar marker for a session's sandbox.
func sandboxLifecycle(s session.Session, activity sessionActivity) string {
	switch {
	case s.Status == session.Starting:
		return components.SessionStarting
	case s.Status != session.Ready:
		return components.SessionFailed
	case activity == nil:
		return components.SessionLive
	case activity.Running(s.ID):
		return components.SessionWorking
	case activity.Live(s.ID):
		return components.SessionLive
	}
	return components.SessionIdle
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

// sessionProfile picks the LLM profile for a new session: the one the form
// names, else the first usable one.
func (a projectAdmin) sessionProfile(ctx context.Context, owner uuid.UUID, _ string, requested string) (string, error) {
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
	if !a.canStartSession(r.Context(), p.ID) {
		redirectAdmin(w, r, projectsPath+"?notice=sandbox")
		return
	}
	owner := middleware.Principal(r).User.ID
	profile, err := a.sessionProfile(r.Context(), owner, p.ID, r.PostForm.Get("profile"))
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	if profile == "" {
		redirectAdmin(w, r, projectsPath+"?notice=profile")
		return
	}
	s, err := a.Sessions.Create(r.Context(), session.CreateRequest{ProjectID: p.ID, OwnerID: owner, ProfileID: profile})
	if err != nil {
		a.logger.Errorw("create session", "project", p.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, sessionURL(s.ProjectID, s.ID))
}

// loadSession returns the requested session when it belongs to the caller
// and to the project in the path.
func (a projectAdmin) loadSession(w http.ResponseWriter, r *http.Request) (*session.Session, bool) {
	s, err := a.Sessions.Get(r.Context(), chi.URLParam(r, "session"))
	switch {
	case errors.Is(err, session.ErrNotFound):
		Error(w, r, http.StatusNotFound)
	case err != nil:
		Error(w, r, http.StatusServiceUnavailable)
	case s.OwnerID != middleware.Principal(r).User.ID, s.ProjectID != chi.URLParam(r, "id"):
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
		ID: s.ID, ProjectID: s.ProjectID, Title: s.Title, URL: sessionURL(s.ProjectID, s.ID),
		Status: string(s.Status), StatusLabel: sessionStatusLabel(s.Status), Error: s.LastError,
		Branch:  protocol.Branch(s.ID),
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
	view.ProfileID = s.ProfileID
	view.Approval = string(s.Approval)
	if profiles, err := a.profiles(r.Context(), s.OwnerID); err == nil {
		view.Profiles = profiles
		if i := slices.IndexFunc(profiles, func(o pages.ProfileOption) bool { return o.ID == s.ProfileID }); i >= 0 {
			view.Profile = profiles[i].Label
		} else {
			view.Profile = "Unavailable"
		}
	}
	return view, nil
}

// movedSession redirects a session's old address to its page.
func (a projectAdmin) movedSession(w http.ResponseWriter, r *http.Request) {
	s, err := a.Sessions.Get(r.Context(), chi.URLParam(r, "session"))
	switch {
	case errors.Is(err, session.ErrNotFound):
		Error(w, r, http.StatusNotFound)
	case err != nil:
		Error(w, r, http.StatusServiceUnavailable)
	case s.OwnerID != middleware.Principal(r).User.ID:
		Error(w, r, http.StatusNotFound)
	default:
		http.Redirect(w, r, sessionURL(s.ProjectID, s.ID), http.StatusMovedPermanently)
	}
}

func (a projectAdmin) sessionPage(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	view, err := a.sessionView(r, s)
	if err == nil && s.Status == session.Ready {
		view.Chat, err = a.chatView(r, s)
	}
	if err != nil {
		a.logger.Errorw("load session", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	view.Chat.Notice = chatNotice(r.URL.Query().Get("notice"))
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.SessionDetail(view))
}

// sessionStatus answers the page's poll while the session starts. Once the
// start ends, the page reloads to show the conversation or the problem.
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
	if isHTMX(r) && s.Status != session.Starting {
		w.Header().Set("HX-Refresh", "true")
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
	redirectAdmin(w, r, sessionURL(s.ProjectID, s.ID))
}

func (a projectAdmin) deleteSession(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	if err := a.Sessions.Delete(r.Context(), s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
		a.logger.Errorw("delete session", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, returnTo(r, sessionURL(s.ProjectID, s.ID)+"/"))
}
