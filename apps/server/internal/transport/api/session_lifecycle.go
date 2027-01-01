package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

func (h sessionHandlers) get(ctx context.Context, in *SessionPath) (*response[Session], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	return respond(h.sessionView(*s, h.projectName(ctx, s.ProjectID))), nil
}

type updateSessionRequest struct {
	SessionPath
	Body UpdateSessionInput
}

func (h sessionHandlers) update(ctx context.Context, in *updateSessionRequest) (*response[Session], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	input := in.Body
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
			_, usable, err := session.ResolveProfile(ctx, h.LLM, s.OwnerID, pid, sessionHarnessKind(*s))
			if err != nil {
				return nil, h.fail("validate session profile", err)
			}
			if !usable {
				fields["profile_id"] = "invalid"
			}
		}
	}
	if len(fields) > 0 {
		return nil, invalid(fields)
	}

	if input.Title != nil {
		if h.renamer == nil {
			return nil, problem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.renamer.Rename(ctx, s.ID, *input.Title); err != nil {
			if errors.Is(err, session.ErrInvalid) {
				return nil, invalid(fieldErrors{"title": "invalid"})
			}
			return nil, h.fail("rename session", err)
		}
	}
	if input.Starred != nil {
		if h.starrer == nil {
			return nil, problem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.starrer.SetStarred(ctx, s.ID, *input.Starred); err != nil {
			return nil, h.fail("star session", err)
		}
	}
	if input.ProfileId != nil {
		if h.Conversations == nil {
			return nil, problem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.Conversations.SetProfile(ctx, s.ID, strings.TrimSpace(*input.ProfileId)); err != nil {
			if errors.Is(err, session.ErrBusy) {
				return nil, problem(http.StatusConflict, "session_busy")
			}
			if errors.Is(err, session.ErrInvalid) {
				return nil, invalid(fieldErrors{"profile_id": "invalid"})
			}
			return nil, h.fail("switch session profile", err)
		}
	}
	if input.Approval != nil {
		if h.Conversations == nil {
			return nil, problem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.Conversations.SetApproval(ctx, s.ID, session.Approval(*input.Approval)); err != nil {
			if errors.Is(err, session.ErrBusy) {
				return nil, problem(http.StatusConflict, "session_busy")
			}
			if errors.Is(err, session.ErrInvalid) {
				return nil, invalid(fieldErrors{"approval": "invalid"})
			}
			return nil, h.fail("set session approval", err)
		}
	}

	updated, err := h.Sessions.Get(ctx, s.ID)
	if err != nil {
		return nil, h.fail("reload updated session", err)
	}
	return respond(h.sessionView(*updated, h.projectName(ctx, updated.ProjectID))), nil
}

func (h sessionHandlers) delete(ctx context.Context, in *SessionPath) (*noContent, error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if err := h.Sessions.Delete(ctx, s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
		return nil, h.fail("delete session", err)
	}
	return nil, nil
}

func (h sessionHandlers) start(ctx context.Context, in *SessionPath) (*response[Session], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.starter == nil {
		return nil, problem(http.StatusServiceUnavailable, "unavailable")
	}
	if err := h.starter.Start(ctx, s.ID); err != nil {
		if errors.Is(err, session.ErrBusy) {
			return nil, problem(http.StatusConflict, "session_busy")
		}
		return nil, h.fail("start session", err)
	}
	updated, err := h.Sessions.Get(ctx, s.ID)
	if err != nil {
		return nil, h.fail("reload started session", err)
	}
	return respond(h.sessionView(*updated, h.projectName(ctx, updated.ProjectID))), nil
}

func (h sessionHandlers) openEditor(ctx context.Context, in *SessionPath) (*response[SessionEditorLaunch], error) {
	if h.editor == nil {
		return nil, problem(http.StatusServiceUnavailable, "unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if s.Status != session.Ready {
		return nil, problem(http.StatusConflict, "session_not_ready")
	}
	basePath := "/editor/" + s.ID
	if _, err := h.editor.OpenEditor(ctx, s.ID, basePath); err != nil {
		if errors.Is(err, session.ErrNotReady) {
			return nil, problem(http.StatusConflict, "session_not_ready")
		}
		return nil, h.fail("open session editor", err)
	}
	launchURL := basePath + "/?folder=" + url.QueryEscape(protocol.WorkspaceRoot)
	if h.EditorLaunch != nil {
		launchURL = h.EditorLaunch(s.ID, s.OwnerID)
	}
	return respond(SessionEditorLaunch{
		Url: launchURL,
	}), nil
}
