package sessionapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/project"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

type listSessionEventsRequest struct {
	SessionPath
	After int64 `query:"after" minimum:"0" doc:"Exclusive sequence cursor. Omit or pass 0 to start from the beginning."`
	Limit int   `query:"limit" minimum:"1" maximum:"500" default:"200" doc:"Maximum number of persisted events to return."`
}

func (h sessionHandlers) listEvents(ctx context.Context, in *listSessionEventsRequest) (*rest.Response[SessionEventPage], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	transcript, err := h.Conversations.Transcript(ctx, s.ID)
	if err != nil {
		return nil, h.fail("load session transcript", err)
	}
	var latestSeq int64
	filtered := make([]session.Event, 0, len(transcript.Events))
	for _, e := range transcript.Events {
		if e.Seq > latestSeq {
			latestSeq = e.Seq
		}
		if e.Seq > in.After {
			filtered = append(filtered, e)
		}
	}
	hasMore := false
	if len(filtered) > in.Limit {
		filtered = filtered[:in.Limit]
		hasMore = true
	}
	out := make([]SessionEvent, 0, len(filtered))
	for _, e := range filtered {
		out = append(out, sessionEventView(s.ID, e))
	}
	lifecycle := computeSessionLifecycle(*s, transcript.Running || h.isBusy(s.ID), h.isLive(s.ID), h.activity != nil || h.turns != nil)
	return rest.Respond(SessionEventPage{
		Events:    out,
		LatestSeq: latestSeq,
		HasMore:   hasMore,
		Lifecycle: lifecycle,
	}), nil
}

type sendSessionMessageRequest struct {
	SessionPath
	Body SendMessageInput
}

func (h sessionHandlers) sendMessage(ctx context.Context, in *sendSessionMessageRequest) (*rest.NoContent, error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil || s.Status != session.Ready {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "session_not_ready")
	}
	if s.ProfileID == "" {
		return nil, rest.NewProblem(http.StatusConflict, "profile_required")
	}
	input := in.Body
	text := ""
	if input.Text != nil {
		text = strings.TrimSpace(*input.Text)
	}
	if len(text) > maxMessageBytes {
		return nil, rest.NewProblem(http.StatusRequestEntityTooLarge, "message_too_large")
	}
	var refs []session.FileReference
	if input.References != nil {
		if len(*input.References) > session.MaxMessageReferences {
			return nil, rest.Invalid(rest.FieldErrors{"references": "max"})
		}
		refs = make([]session.FileReference, 0, len(*input.References))
		for _, ref := range *input.References {
			refs = append(refs, session.FileReference{
				Path: ref.Path,
				Kind: string(ref.Kind),
			})
		}
	}
	var attachmentIDs []string
	if input.AttachmentIds != nil {
		if len(*input.AttachmentIds) > session.MaxMessageImages {
			return nil, rest.Invalid(rest.FieldErrors{"attachment_ids": "max"})
		}
		attachmentIDs = *input.AttachmentIds
	}
	if text == "" && len(refs) == 0 && len(attachmentIDs) == 0 {
		return nil, rest.Invalid(rest.FieldErrors{"text": "required"})
	}
	if h.msgSender != nil {
		err = h.msgSender.SendMessage(ctx, s.ID, session.MessageInput{
			Text:          text,
			References:    refs,
			AttachmentIDs: attachmentIDs,
		})
	} else {
		if text == "" {
			return nil, rest.Invalid(rest.FieldErrors{"text": "required"})
		}
		err = h.Conversations.Send(ctx, s.ID, text)
	}
	switch {
	case errors.Is(err, session.ErrProfileRequired):
		return nil, rest.NewProblem(http.StatusConflict, "profile_required")
	case errors.Is(err, session.ErrBusy):
		return nil, rest.NewProblem(http.StatusConflict, "session_busy")
	case errors.Is(err, session.ErrNotReady):
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrUnsupportedCapability):
		return nil, rest.NewProblem(http.StatusUnprocessableEntity, "unsupported_capability")
	case errors.Is(err, session.ErrInvalid):
		return nil, rest.Invalid(rest.FieldErrors{"text": "invalid"})
	case err != nil:
		return nil, h.fail("send session message", err)
	default:
		return nil, nil
	}
}

func (h sessionHandlers) cancelTurn(ctx context.Context, in *SessionPath) (*rest.NoContent, error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	if err := h.Conversations.Cancel(ctx, s.ID); err != nil {
		return nil, h.fail("cancel session turn", err)
	}
	return nil, nil
}

type replySessionPermissionRequest struct {
	PermissionPath
	Body ReplyPermissionInput
}

func (h sessionHandlers) replyPermission(ctx context.Context, in *replySessionPermissionRequest) (*rest.NoContent, error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	itemID := strings.TrimSpace(in.ItemID)
	if itemID == "" {
		return nil, rest.Invalid(rest.FieldErrors{"itemId": "required"})
	}
	input := in.Body
	optionID := strings.TrimSpace(input.OptionId)
	if optionID == "" {
		return nil, rest.Invalid(rest.FieldErrors{"option_id": "required"})
	}
	err = h.Conversations.ReplyPermission(ctx, s.ID, itemID, optionID)
	switch {
	case errors.Is(err, session.ErrInvalid):
		return nil, rest.NewProblem(http.StatusConflict, "permission_already_resolved")
	case err != nil:
		return nil, h.fail("reply session permission", err)
	default:
		return nil, nil
	}
}

func (h sessionHandlers) fail(action string, err error) *rest.Problem {
	switch {
	case errors.Is(err, session.ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
		return rest.NewProblem(http.StatusNotFound, "not_found")
	case errors.Is(err, session.ErrBusy):
		return rest.NewProblem(http.StatusConflict, "session_busy")
	case errors.Is(err, session.ErrNotReady):
		return rest.NewProblem(http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrInvalid):
		return rest.NewProblem(http.StatusBadRequest, "invalid_input")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	default:
		if h.Logger != nil {
			h.Logger.Errorw(action, "error", err)
		}
		return rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
}
