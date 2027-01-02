package restapi

import (
	"context"
	"errors"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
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
		return nil, failureUnavailable.problem()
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
		return nil, failureSessionNotReady.problem()
	}
	if s.ProfileID == "" {
		return nil, failureProfileRequired.problem()
	}
	input := in.Body
	text := ""
	if input.Text != nil {
		text = strings.TrimSpace(*input.Text)
	}
	if len(text) > maxMessageBytes {
		return nil, failureMessageTooLarge.problem()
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
		return nil, failureProfileRequired.problem()
	case errors.Is(err, session.ErrBusy):
		return nil, failureSessionBusy.problem()
	case errors.Is(err, session.ErrNotReady):
		return nil, failureSessionNotReady.problem()
	case errors.Is(err, session.ErrUnsupportedCapability):
		return nil, failureUnsupportedCapability.problem()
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
		return nil, failureUnavailable.problem()
	}
	target, ok := h.Conversations.(interface {
		CancelTurn(context.Context, string, string) error
	})
	if !ok {
		return nil, failureUnavailable.problem()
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
		return nil, failureUnavailable.problem()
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
		return nil, failurePermissionAlreadyResolved.problem()
	case err != nil:
		return nil, h.fail("reply session permission", err)
	default:
		return nil, nil
	}
}

func (h sessionHandlers) fail(action string, err error) *Problem {
	switch {
	case errors.Is(err, session.ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
		return failureNotFound.problem()
	case errors.Is(err, session.ErrBusy):
		return failureSessionBusy.problem()
	case errors.Is(err, session.ErrNotReady):
		return failureSessionNotReady.problem()
	case errors.Is(err, session.ErrInvalid):
		return failureInvalidInput.problem()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return failureUnavailable.problem()
	default:
		if h.Logger != nil {
			h.Logger.Errorw(action, "error", err)
		}
		return failureInternalError.problem()
	}
}
