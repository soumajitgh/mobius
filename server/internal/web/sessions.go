package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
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
	r.Get(base+"/changes", a.sessionChangesPage)
	r.Get(base+"/changes/diff", a.sessionChangesDiff)
	r.Get(base+"/pr", a.sessionPRDialog)
	r.With(limit).Post(base+"/pr", a.submitSessionPR)
	r.With(limit).Post(base+"/pr/draft", a.regeneratePRDraft)
	r.With(limit).Post(base+"/pr/refresh", a.refreshSessionPR)
	r.With(limit).Post(base+"/push", a.pushSessionBranch)
	r.Get(base+"/terminal", a.sessionTerminalPage)
	r.With(limit).Post(base+"/terminals", a.openTerminal)
	r.Post(base+"/terminals/{terminal}/close", a.closeTerminal)
	r.Get(base+"/terminals/{terminal}/socket", a.terminalSocket)
	if a.monitor != nil {
		r.Get(base+"/metrics", a.sessionMetrics)
	}
	r.Get(base+"/stream", a.sessionStream)
	r.With(limit).Post(base+"/messages", a.sendMessage)
	r.Post(base+"/cancel", a.cancelTurn)
	r.Post(base+"/profile", a.setProfile)
	r.Post(base+"/approval", a.setApproval)
	r.Post(base+"/permission", a.answerPermission)
	r.With(limit).Post(base+"/start", a.startSession)
	r.Post(base+"/delete", a.deleteSession)
	r.Post(base+"/rename", a.renameSession)
	r.Post(base+"/star", a.starSession)
	r.Get("/sessions/status", a.navSessionsStatus)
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
		nav := components.NavSession{
			ID: s.ID, Title: s.Title, Href: url, Status: sandboxLifecycle(s, activity), Starred: s.Starred(),
			DeleteAction: url + "/delete",
			RenameAction: a.renameAction(url),
			StarAction:   a.starAction(url),
		}
		if s.PR != nil && s.PR.Number > 0 {
			nav.PRNumber = s.PR.Number
			nav.PRState = s.PR.State
		}
		out[s.ProjectID] = append(out[s.ProjectID], nav)
	}
	return out
}

type navSessionState struct {
	Status   string `json:"status"`
	Label    string `json:"label"`
	Title    string `json:"title"`
	PRNumber int    `json:"pr_number,omitempty"`
	PRState  string `json:"pr_state,omitempty"`
}

// navSessionsStatus returns each owned session's current sidebar lifecycle
// status and title so nav.js can keep the sidebar dots live without reloading.
func (a projectAdmin) navSessionsStatus(w http.ResponseWriter, r *http.Request) {
	sessions, err := a.Sessions.List(r.Context(), "")
	if err != nil {
		a.logger.Warnw("list sessions for status poll", "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	owner := middleware.Principal(r).User.ID
	activity, _ := a.Sessions.(sessionActivity)
	out := make(map[string]navSessionState, len(sessions))
	for _, s := range sessions {
		if s.OwnerID != owner {
			continue
		}
		status := sandboxLifecycle(s, activity)
		st := navSessionState{
			Status: status,
			Label:  components.SessionStatusLabel(status),
			Title:  s.Title,
		}
		if s.PR != nil && s.PR.Number > 0 {
			st.PRNumber = s.PR.Number
			st.PRState = s.PR.State
		}
		out[s.ID] = st
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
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

// DefaultSessionProfile shares the dashboard's profile selection with mobile.
func DefaultSessionProfile(service *llm.Service) func(ctx context.Context, owner uuid.UUID, harness string) (string, error) {
	a := projectAdmin{llm: service}
	return func(ctx context.Context, owner uuid.UUID, harness string) (string, error) {
		return a.sessionProfile(ctx, owner, "", harness)
	}
}

// sessionProfile picks the LLM profile for a new session on the harness
// kind: the one the form names, else the account's default profile when the
// harness can run it, else the first one it can run.
func (a projectAdmin) sessionProfile(ctx context.Context, owner uuid.UUID, requested, harness string) (string, error) {
	profiles, err := a.profiles(ctx, owner, harness)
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
	if a.llm != nil {
		if def, err := a.llm.DefaultProfile(ctx, owner); err == nil && usable(def) {
			return def, nil
		}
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
	owner := middleware.Principal(r).User.ID
	harness, err := a.defaultHarness(r.Context(), owner)
	if err != nil {
		a.logger.Errorw("read default harness", "project", p.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	profile, err := a.sessionProfile(r.Context(), owner, r.PostForm.Get("profile"), harness)
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	if profile == "" {
		redirectAdmin(w, r, projectsPath+"?notice=profile")
		return
	}
	s, err := a.Sessions.Create(r.Context(), session.CreateRequest{ProjectID: p.ID, OwnerID: owner, ProfileID: profile, Harness: harness})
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

func (a projectAdmin) sessionView(r *http.Request, s *session.Session) pages.SessionPage {
	view := pages.SessionPage{
		ID: s.ID, ProjectID: s.ProjectID, Title: s.Title, URL: sessionURL(s.ProjectID, s.ID),
		Status: string(s.Status), Error: s.LastError,
		Branch: protocol.Branch(s.ID), Harness: s.Harness,
	}
	if a.monitor != nil {
		view.MetricsURL = sessionURL(s.ProjectID, s.ID) + "/metrics"
	}
	if a.changes() != nil {
		view.ChangesURL = sessionURL(s.ProjectID, s.ID) + "/changes"
	}
	if a.prService() != nil {
		view.PRURL = sessionURL(s.ProjectID, s.ID) + "/pr"
		view.PR = prBadgeFrom(s.PR)
	}
	view.RenameAction = a.renameAction(sessionURL(s.ProjectID, s.ID))
	view.Starred = s.Starred()
	view.StarAction = a.starAction(sessionURL(s.ProjectID, s.ID))
	if a.terminals() != nil {
		view.TerminalURL = sessionURL(s.ProjectID, s.ID) + "/terminal"
	}
	view.ProfileID = s.ProfileID
	view.Approval = string(s.Approval)
	if profiles, err := a.profiles(r.Context(), s.OwnerID, sessionHarness(*s)); err == nil {
		view.Profiles = profiles
	}
	return view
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
	view := a.sessionView(r, s)
	var err error
	if s.Status == session.Ready {
		view.Chat, err = a.chatView(r, s)
	} else if s.Status == session.Starting {
		view.Chat = pages.ChatView{Enabled: a.Conversations != nil}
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
	view := a.sessionView(r, s)
	w.Header().Set("X-Session-Status", string(s.Status))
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

// sessionRenamer renames sessions; session.Manager provides it.
type sessionRenamer interface {
	Rename(ctx context.Context, id, title string) error
}

// renameAction is the form action that renames the session at url, or empty
// when sessions cannot be renamed.
func (a projectAdmin) renameAction(url string) string {
	if _, ok := a.Sessions.(sessionRenamer); !ok {
		return ""
	}
	return url + "/rename"
}

// renameSession answers the shared rename dialog and returns to the page it
// opened on.
func (a projectAdmin) renameSession(w http.ResponseWriter, r *http.Request) {
	renamer, ok := a.Sessions.(sessionRenamer)
	if !ok {
		Error(w, r, http.StatusNotFound)
		return
	}
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	switch err := renamer.Rename(r.Context(), s.ID, r.PostForm.Get("title")); {
	case errors.Is(err, session.ErrInvalid):
		Error(w, r, http.StatusBadRequest)
		return
	case errors.Is(err, session.ErrNotFound):
		Error(w, r, http.StatusNotFound)
		return
	case err != nil:
		a.logger.Errorw("rename session", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, returnTo(r, ""))
}

// sessionStarrer stars or unstars sessions; session.Manager provides it.
type sessionStarrer interface {
	SetStarred(ctx context.Context, id string, starred bool) error
}

// starAction is the form action that stars/unstars the session at url, or
// empty when sessions cannot be starred.
func (a projectAdmin) starAction(url string) string {
	if _, ok := a.Sessions.(sessionStarrer); !ok {
		return ""
	}
	return url + "/star"
}

// starSession pins or unpins a session under its project in the sidebar.
func (a projectAdmin) starSession(w http.ResponseWriter, r *http.Request) {
	starrer, ok := a.Sessions.(sessionStarrer)
	if !ok {
		Error(w, r, http.StatusNotFound)
		return
	}
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	starred := !s.Starred()
	switch strings.ToLower(strings.TrimSpace(r.PostForm.Get("starred"))) {
	case "true", "1":
		starred = true
	case "false", "0":
		starred = false
	}
	switch err := starrer.SetStarred(r.Context(), s.ID, starred); {
	case errors.Is(err, session.ErrNotFound):
		Error(w, r, http.StatusNotFound)
		return
	case err != nil:
		a.logger.Errorw("star session", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	if r.Header.Get("Mobius-Nav") == "1" || strings.Contains(r.Header.Get("Accept"), "application/json") {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		_ = json.NewEncoder(w).Encode(struct {
			Starred bool `json:"starred"`
		}{Starred: starred})
		return
	}
	redirectAdmin(w, r, returnTo(r, ""))
}

// HarnessPreferences reads and sets the harness kind an owner's new sessions
// run. The session manager implements it.
type HarnessPreferences interface {
	DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error)
	SetDefaultHarness(ctx context.Context, owner uuid.UUID, kind string) error
}

// defaultHarness returns the harness kind the owner's new sessions run.
func (a projectAdmin) defaultHarness(ctx context.Context, owner uuid.UUID) (string, error) {
	if prefs, ok := a.Sessions.(HarnessPreferences); ok {
		return prefs.DefaultHarness(ctx, owner)
	}
	return session.DefaultHarness, nil
}

// sessionHarness returns the session's harness kind; sessions created before
// harness kinds existed run OpenCode.
func sessionHarness(s session.Session) string {
	if s.HarnessKind == "" {
		return session.DefaultHarness
	}
	return s.HarnessKind
}
