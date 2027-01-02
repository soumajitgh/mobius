package restapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/project"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
)

type listSessionEventsRequest struct {
	SessionPath
	After int64 `query:"after" minimum:"0" doc:"Exclusive sequence cursor. Omit or pass 0 to start from the beginning."`
	Limit int   `query:"limit" minimum:"1" maximum:"500" default:"200" doc:"Maximum number of persisted events to return."`
}

func (h sessionHandlers) listEvents(ctx context.Context, in *listSessionEventsRequest) (*response[SessionEventPage], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil {
		return nil, problem(http.StatusServiceUnavailable, "unavailable")
	}
	var filtered []session.Event
	var latestSeq int64
	var running bool
	if reader, ok := h.Conversations.(interface {
		EventPage(context.Context, string, int64, int) ([]session.Event, int64, error)
	}); ok {
		filtered, latestSeq, err = reader.EventPage(ctx, s.ID, in.After, in.Limit)
		if err != nil {
			return nil, h.fail("load event page", err)
		}
	} else {
		transcript, err := h.Conversations.Transcript(ctx, s.ID)
		if err != nil {
			return nil, h.fail("load session transcript", err)
		}
		running = transcript.Running
		filtered = make([]session.Event, 0, len(transcript.Events))
		for _, e := range transcript.Events {
			if e.Seq > latestSeq {
				latestSeq = e.Seq
			}
			if e.Seq > in.After {
				filtered = append(filtered, e)
			}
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
	lifecycle := computeSessionLifecycle(*s, running || h.isBusy(s.ID), h.isLive(s.ID), h.activity != nil || h.turns != nil)
	return respond(SessionEventPage{
		Events:    out,
		LatestSeq: latestSeq,
		HasMore:   hasMore,
		Lifecycle: lifecycle,
	}), nil
}

type sendSessionMessageRequest struct {
	RetryHeader
	SessionPath
	Body SendMessageInput
}

func (h sessionHandlers) sendMessage(ctx context.Context, in *sendSessionMessageRequest) (*created[SessionTurn], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil || s.Status != session.Ready {
		return nil, problem(http.StatusServiceUnavailable, "session_not_ready")
	}
	if s.ProfileID == "" {
		return nil, problem(http.StatusConflict, "profile_required")
	}
	input := in.Body
	text := ""
	if input.Text != nil {
		text = strings.TrimSpace(*input.Text)
	}
	if len(text) > maxMessageBytes {
		return nil, problem(http.StatusRequestEntityTooLarge, "message_too_large")
	}
	var refs []session.FileReference
	if input.References != nil {
		if len(*input.References) > session.MaxMessageReferences {
			return nil, invalid(fieldErrors{"references": "max"})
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
			return nil, invalid(fieldErrors{"attachment_ids": "max"})
		}
		attachmentIDs = *input.AttachmentIds
	}
	if text == "" && len(refs) == 0 && len(attachmentIDs) == 0 {
		return nil, invalid(fieldErrors{"text": "required"})
	}
	ctx, turnID := session.NewTurnContext(ctx)
	if h.msgSender != nil {
		err = h.msgSender.SendMessage(ctx, s.ID, session.MessageInput{
			Text:          text,
			References:    refs,
			AttachmentIDs: attachmentIDs,
		})
	} else {
		if text == "" {
			return nil, invalid(fieldErrors{"text": "required"})
		}
		err = h.Conversations.Send(ctx, s.ID, text)
	}
	switch {
	case errors.Is(err, session.ErrProfileRequired):
		return nil, problem(http.StatusConflict, "profile_required")
	case errors.Is(err, session.ErrBusy):
		return nil, problem(http.StatusConflict, "session_busy")
	case errors.Is(err, session.ErrNotReady):
		return nil, problem(http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrUnsupportedCapability):
		return nil, problem(http.StatusUnprocessableEntity, "unsupported_capability")
	case errors.Is(err, session.ErrInvalid):
		return nil, invalid(fieldErrors{"text": "invalid"})
	case err != nil:
		return nil, h.fail("send session message", err)
	default:
		return h.accepted(ctx, s.ID, turnID)
	}
}

func (h sessionHandlers) cancelTurn(ctx context.Context, in *TurnPath) (*noContent, error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil {
		return nil, problem(http.StatusServiceUnavailable, "unavailable")
	}
	target, ok := h.Conversations.(interface {
		CancelTurn(context.Context, string, string) error
	})
	if !ok {
		return nil, problem(503, "unavailable")
	}
	if err := target.CancelTurn(ctx, s.ID, in.TurnID); err != nil {
		return nil, h.fail("cancel session turn", err)
	}
	return nil, nil
}

type replySessionPermissionRequest struct {
	PermissionPath
	Body ReplyPermissionInput
}

func (h sessionHandlers) replyPermission(ctx context.Context, in *replySessionPermissionRequest) (*noContent, error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil {
		return nil, problem(http.StatusServiceUnavailable, "unavailable")
	}
	itemID := strings.TrimSpace(in.ItemID)
	if itemID == "" {
		return nil, invalid(fieldErrors{"itemId": "required"})
	}
	input := in.Body
	optionID := strings.TrimSpace(input.OptionId)
	if optionID == "" {
		return nil, invalid(fieldErrors{"option_id": "required"})
	}
	err = h.Conversations.ReplyPermission(ctx, s.ID, itemID, optionID)
	switch {
	case errors.Is(err, session.ErrInvalid):
		return nil, problem(http.StatusConflict, "permission_already_resolved")
	case err != nil:
		return nil, h.fail("reply session permission", err)
	default:
		return nil, nil
	}
}

func (h sessionHandlers) fail(action string, err error) *Problem {
	switch {
	case errors.Is(err, session.ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
		return problem(http.StatusNotFound, "not_found")
	case errors.Is(err, session.ErrBusy):
		return problem(http.StatusConflict, "session_busy")
	case errors.Is(err, session.ErrNotReady):
		return problem(http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrInvalid):
		return problem(http.StatusBadRequest, "invalid_input")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return problem(http.StatusServiceUnavailable, "unavailable")
	default:
		if h.Logger != nil {
			h.Logger.Errorw(action, "error", err)
		}
		return problem(http.StatusInternalServerError, "internal_error")
	}
}
