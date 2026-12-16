package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
)

func (h sessionHandlers) get(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	writeJSON(w, sessionViewFor(*s, h.Sessions, h.projectName(r.Context(), s.ProjectID)))
}

func (h sessionHandlers) update(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	input, err := decode[UpdateSessionInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	fields := identity.Fields{}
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
			_, usable, err := resolveSessionProfile(r.Context(), h.LLM, s.OwnerID, pid, sessionHarnessKind(*s))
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
		failure(w, fields)
		return
	}

	ctx := r.Context()
	if input.Title != nil {
		renamer, ok := h.Sessions.(sessionRenamer)
		if !ok {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := renamer.Rename(ctx, s.ID, *input.Title); err != nil {
			if errors.Is(err, session.ErrInvalid) {
				failure(w, identity.Fields{"title": "invalid"})
				return
			}
			h.fail(w, "rename session", err)
			return
		}
	}
	if input.Starred != nil {
		starrer, ok := h.Sessions.(sessionStarrer)
		if !ok {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := starrer.SetStarred(ctx, s.ID, *input.Starred); err != nil {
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
				failure(w, identity.Fields{"profile_id": "invalid"})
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
				failure(w, identity.Fields{"approval": "invalid"})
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
	writeJSON(w, sessionViewFor(*updated, h.Sessions, h.projectName(ctx, updated.ProjectID)))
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
	w.WriteHeader(http.StatusNoContent)
}

func (h sessionHandlers) start(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	starter, ok := h.Sessions.(sessionStarter)
	if !ok {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if err := starter.Start(r.Context(), s.ID); err != nil {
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
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(sessionViewFor(*updated, h.Sessions, h.projectName(r.Context(), updated.ProjectID)))
}
