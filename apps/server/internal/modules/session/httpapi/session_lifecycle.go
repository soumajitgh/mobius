package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

func (h sessionHandlers) get(ctx context.Context, in *SessionPath) (*httpkit.Response[Session], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	return httpkit.Respond(h.sessionView(*s, h.projectName(ctx, s.ProjectID))), nil
}

type updateSessionRequest struct {
	SessionPath
	Body UpdateSessionInput
}

func (h sessionHandlers) update(ctx context.Context, in *updateSessionRequest) (*httpkit.Response[Session], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	input := in.Body
	fields := httpkit.FieldErrors{}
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
		return nil, httpkit.Invalid(fields)
	}

	patch := session.Patch{Title: input.Title, Starred: input.Starred, ProfileID: httpkit.TrimmedPtr(input.ProfileId)}
	if input.Approval != nil {
		a := session.Approval(*input.Approval)
		patch.Approval = &a
	}
	writer, ok := h.Sessions.(interface {
		Patch(context.Context, string, session.Patch) error
	})
	if !ok {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	err = writer.Patch(ctx, s.ID, patch)
	switch {
	case errors.Is(err, session.ErrBusy):
		return nil, httpkit.FailureSessionBusy.Problem()
	case errors.Is(err, session.ErrInvalid):
		return nil, httpkit.Invalid(httpkit.FieldErrors{"body": "invalid"})
	case err != nil:
		return nil, h.fail("update session", err)
	}
	updated, err := h.Sessions.Get(ctx, s.ID)
	if err != nil {
		return nil, h.fail("reload updated session", err)
	}
	return httpkit.Respond(h.sessionView(*updated, h.projectName(ctx, updated.ProjectID))), nil
}

func (h sessionHandlers) delete(ctx context.Context, in *SessionPath) (*httpkit.NoContent, error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if err := h.Sessions.Delete(ctx, s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
		return nil, h.fail("delete session", err)
	}
	return nil, nil
}

func (h sessionHandlers) start(ctx context.Context, in *SessionPath) (*httpkit.Created[Session], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.isLive(s.ID) && !h.isBusy(s.ID) {
		return httpkit.NewResource(sessionsPath+"/"+s.ID, h.sessionView(*s, h.projectName(ctx, s.ProjectID))), nil
	}
	if h.starter == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	if err := h.starter.Start(ctx, s.ID); err != nil {
		if errors.Is(err, session.ErrBusy) {
			return nil, httpkit.FailureSessionBusy.Problem()
		}
		return nil, h.fail("start session", err)
	}
	updated, err := h.Sessions.Get(ctx, s.ID)
	if err != nil {
		return nil, h.fail("reload started session", err)
	}
	return httpkit.NewResource(sessionsPath+"/"+updated.ID, h.sessionView(*updated, h.projectName(ctx, updated.ProjectID))), nil
}

func (h sessionHandlers) openEditor(ctx context.Context, in *SessionPath) (*httpkit.Response[SessionEditorLaunch], error) {
	if h.editor == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if s.Status != session.Ready {
		return nil, httpkit.FailureSessionNotReady.Problem()
	}
	basePath := "/editor/" + s.ID
	if _, err := h.editor.OpenEditor(ctx, s.ID, basePath); err != nil {
		if errors.Is(err, session.ErrNotReady) {
			return nil, httpkit.FailureSessionNotReady.Problem()
		}
		return nil, h.fail("open session editor", err)
	}
	launchURL := basePath + "/?folder=" + url.QueryEscape(protocol.WorkspaceRoot)
	if h.EditorLaunch != nil {
		launchURL = h.EditorLaunch(s.ID, s.OwnerID)
	}
	return httpkit.Respond(SessionEditorLaunch{
		Url: launchURL,
	}), nil
}
