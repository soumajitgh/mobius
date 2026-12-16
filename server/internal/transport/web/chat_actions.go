package web

import (
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/soumajitgh/mobius/server/internal/modules/session"
	sessionsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/sessions"
)

// chatReply answers the chat script with a status code, and a plain form
// with a redirect to the session page.
func chatReply(w http.ResponseWriter, r *http.Request, s *session.Session, status int, notice string) {
	if r.Header.Get(chatHeader) == "1" {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		return
	}
	location := sessionURL(s.ProjectID, s.ID)
	if notice != "" {
		location += "?notice=" + notice
	}
	redirectAdmin(w, r, location)
}

func (a projectAdmin) sendMessage(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	text := strings.TrimSpace(r.PostForm.Get("text"))
	switch {
	case a.Conversations == nil || s.Status != session.Ready:
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	case text == "":
		chatReply(w, r, s, http.StatusBadRequest, "empty")
		return
	case len(text) > maxMessage:
		chatReply(w, r, s, http.StatusRequestEntityTooLarge, "long")
		return
	}
	err := a.Conversations.Send(r.Context(), s.ID, text)
	switch {
	case errors.Is(err, session.ErrBusy):
		chatReply(w, r, s, http.StatusConflict, "busy")
	case errors.Is(err, session.ErrInvalid):
		chatReply(w, r, s, http.StatusBadRequest, "empty")
	case errors.Is(err, session.ErrNotReady):
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
	case err != nil:
		a.logger.Errorw("send session message", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
	default:
		chatReply(w, r, s, http.StatusAccepted, "")
	}
}

func (a projectAdmin) cancelTurn(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	if a.Conversations == nil {
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if err := a.Conversations.Cancel(r.Context(), s.ID); err != nil {
		a.logger.Errorw("cancel session turn", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
		return
	}
	chatReply(w, r, s, http.StatusNoContent, "")
}

func (a projectAdmin) setProfile(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	if a.Conversations == nil {
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	}
	// Only the owner's own profiles that can run in a sandbox are offered.
	id := r.PostForm.Get("profile")
	profiles, err := a.profiles(r.Context(), s.OwnerID, sessionHarness(*s))
	if err != nil {
		a.logger.Errorw("list profiles", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
		return
	}
	if !slices.ContainsFunc(profiles, func(o sessionsview.ProfileOption) bool { return o.ID == id }) {
		chatReply(w, r, s, http.StatusBadRequest, "profile")
		return
	}
	err = a.Conversations.SetProfile(r.Context(), s.ID, id)
	switch {
	case errors.Is(err, session.ErrBusy):
		chatReply(w, r, s, http.StatusConflict, "profile-busy")
	case errors.Is(err, session.ErrInvalid):
		chatReply(w, r, s, http.StatusBadRequest, "profile")
	case err != nil:
		a.logger.Errorw("switch session profile", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
	default:
		chatReply(w, r, s, http.StatusNoContent, "")
	}
}

func (a projectAdmin) setApproval(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	if a.Conversations == nil {
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	}
	err := a.Conversations.SetApproval(r.Context(), s.ID, session.Approval(r.PostForm.Get("approval")))
	switch {
	case errors.Is(err, session.ErrBusy):
		chatReply(w, r, s, http.StatusConflict, "approval-busy")
	case errors.Is(err, session.ErrInvalid):
		chatReply(w, r, s, http.StatusBadRequest, "failed")
	case err != nil:
		a.logger.Errorw("set session approval", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
	default:
		chatReply(w, r, s, http.StatusNoContent, "")
	}
}

// answerPermission answers a permission request. The answer field holds the
// request's item ID and the chosen option ID, separated by a space.
func (a projectAdmin) answerPermission(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	if a.Conversations == nil {
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	}
	item, option, found := strings.Cut(r.PostForm.Get("answer"), " ")
	if !found {
		chatReply(w, r, s, http.StatusBadRequest, "answered")
		return
	}
	err := a.Conversations.ReplyPermission(r.Context(), s.ID, item, option)
	switch {
	case errors.Is(err, session.ErrInvalid):
		chatReply(w, r, s, http.StatusConflict, "answered")
	case err != nil:
		a.logger.Errorw("answer permission request", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
	default:
		chatReply(w, r, s, http.StatusAccepted, "")
	}
}
