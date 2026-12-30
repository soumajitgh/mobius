package api

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

func (h sessionHandlers) get(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	writeJSON(w, h.sessionView(*s, h.projectName(r.Context(), s.ProjectID)))
}

func (h sessionHandlers) update(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	input, ok := decodeJSON[UpdateSessionInput](w, r)
	if !ok {
		return
	}
	fields := fieldErrors{}
	if input.Title != nil {
		title := strings.TrimSpace(*input.Title)
		if title == "" {
			fields["title"] = "required"
		} else if utf8.RuneCountInString(title) > session.MaxTitleLength {
			fields["title"] = "max"
		}
	}
	if input.Approval != nil && !input.Approval.Valid() {
		fields["approval"] = "invalid"
	} else if input.Approval != nil {
		if hn, ok := session.Harnesses()[sessionHarnessKind(*s)]; ok && hn.Approves(session.Approval(*input.Approval)) != nil {
			fields["approval"] = "invalid"
		}
	}
	if input.ProfileId != nil {
		pid := strings.TrimSpace(*input.ProfileId)
		if pid == "" {
			fields["profile_id"] = "required"
		} else if h.LLM != nil {
			_, usable, err := session.ResolveProfile(r.Context(), h.LLM, s.OwnerID, pid, sessionHarnessKind(*s))
			if err != nil {
				h.fail(w, "validate session profile", err)
				return
			}
			if !usable {
				fields["profile_id"] = "invalid"
			}
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}

	ctx := r.Context()
	if input.Title != nil {
		if h.renamer == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := h.renamer.Rename(ctx, s.ID, *input.Title); err != nil {
			if errors.Is(err, session.ErrInvalid) {
				writeFieldErrors(w, fieldErrors{"title": "invalid"})
				return
			}
			h.fail(w, "rename session", err)
			return
		}
	}
	if input.Starred != nil {
		if h.starrer == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := h.starrer.SetStarred(ctx, s.ID, *input.Starred); err != nil {
			h.fail(w, "star session", err)
			return
		}
	}
	if input.ProfileId != nil {
		if h.Conversations == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := h.Conversations.SetProfile(ctx, s.ID, strings.TrimSpace(*input.ProfileId)); err != nil {
			if errors.Is(err, session.ErrBusy) {
				WriteProblem(w, http.StatusConflict, "session_busy")
				return
			}
			if errors.Is(err, session.ErrInvalid) {
				writeFieldErrors(w, fieldErrors{"profile_id": "invalid"})
				return
			}
			h.fail(w, "switch session profile", err)
			return
		}
	}
	if input.Approval != nil {
		if h.Conversations == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := h.Conversations.SetApproval(ctx, s.ID, session.Approval(*input.Approval)); err != nil {
			if errors.Is(err, session.ErrBusy) {
				WriteProblem(w, http.StatusConflict, "session_busy")
				return
			}
			if errors.Is(err, session.ErrInvalid) {
				writeFieldErrors(w, fieldErrors{"approval": "invalid"})
				return
			}
			h.fail(w, "set session approval", err)
			return
		}
	}

	updated, err := h.Sessions.Get(ctx, s.ID)
	if err != nil {
		h.fail(w, "reload updated session", err)
		return
	}
	writeJSON(w, h.sessionView(*updated, h.projectName(ctx, updated.ProjectID)))
}

func (h sessionHandlers) delete(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if err := h.Sessions.Delete(r.Context(), s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
		h.fail(w, "delete session", err)
		return
	}
	writeNoContent(w)
}

func (h sessionHandlers) start(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if h.starter == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if err := h.starter.Start(r.Context(), s.ID); err != nil {
		if errors.Is(err, session.ErrBusy) {
			WriteProblem(w, http.StatusConflict, "session_busy")
			return
		}
		h.fail(w, "start session", err)
		return
	}
	updated, err := h.Sessions.Get(r.Context(), s.ID)
	if err != nil {
		h.fail(w, "reload started session", err)
		return
	}
	writeJSONStatus(w, http.StatusAccepted, h.sessionView(*updated, h.projectName(r.Context(), updated.ProjectID)))
}

func (h sessionHandlers) openEditor(w http.ResponseWriter, r *http.Request) {
	if h.editor == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if s.Status != session.Ready {
		WriteProblem(w, http.StatusConflict, "session_not_ready")
		return
	}
	basePath := "/editor/" + s.ID
	if _, err := h.editor.OpenEditor(r.Context(), s.ID, basePath); err != nil {
		if errors.Is(err, session.ErrNotReady) {
			WriteProblem(w, http.StatusConflict, "session_not_ready")
			return
		}
		h.fail(w, "open session editor", err)
		return
	}
	launchURL := basePath + "/?folder=" + url.QueryEscape(protocol.WorkspaceRoot)
	if h.EditorLaunch != nil {
		launchURL = h.EditorLaunch(s.ID, s.OwnerID)
	}
	writeJSON(w, SessionEditorLaunch{
		Url: launchURL,
	})
}
