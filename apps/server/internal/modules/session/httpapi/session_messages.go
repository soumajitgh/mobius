package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

type listSessionEventsRequest struct {
	SessionPath
	After int64 `query:"after" minimum:"0" doc:"Exclusive sequence cursor. Omit or pass 0 to start from the beginning."`
	Limit int   `query:"limit" minimum:"1" maximum:"500" default:"200" doc:"Maximum number of persisted events to return."`
}

func (h sessionHandlers) listEvents(ctx context.Context, in *listSessionEventsRequest) (*httpkit.Response[SessionEventPage], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil {
		return nil, httpkit.FailureUnavailable.Problem()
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
	return httpkit.Respond(SessionEventPage{
		Events:    out,
		LatestSeq: latestSeq,
		HasMore:   hasMore,
		Lifecycle: lifecycle,
	}), nil
}

type sendSessionMessageRequest struct {
	httpkit.RetryHeader
	SessionPath
	Body SendMessageInput
}

func (h sessionHandlers) sendMessage(ctx context.Context, in *sendSessionMessageRequest) (*httpkit.Created[SessionTurn], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil || s.Status != session.Ready {
		return nil, httpkit.FailureSessionNotReady.Problem()
	}
	if s.ProfileID == "" {
		return nil, httpkit.FailureProfileRequired.Problem()
	}
	input := in.Body
	text := ""
	if input.Text != nil {
		text = strings.TrimSpace(*input.Text)
	}
	if len(text) > maxMessageBytes {
		return nil, httpkit.FailureMessageTooLarge.Problem()
	}
	var refs []session.FileReference
	if input.References != nil {
		if len(*input.References) > session.MaxMessageReferences {
			return nil, httpkit.Invalid(httpkit.FieldErrors{"references": "max"})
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
			return nil, httpkit.Invalid(httpkit.FieldErrors{"attachment_ids": "max"})
		}
		attachmentIDs = *input.AttachmentIds
	}
	if text == "" && len(refs) == 0 && len(attachmentIDs) == 0 {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"text": "required"})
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
			return nil, httpkit.Invalid(httpkit.FieldErrors{"text": "required"})
		}
		err = h.Conversations.Send(ctx, s.ID, text)
	}
	switch {
	case errors.Is(err, session.ErrProfileRequired):
		return nil, httpkit.FailureProfileRequired.Problem()
	case errors.Is(err, session.ErrBusy):
		return nil, httpkit.FailureSessionBusy.Problem()
	case errors.Is(err, session.ErrNotReady):
		return nil, httpkit.FailureSessionNotReady.Problem()
	case errors.Is(err, session.ErrUnsupportedCapability):
		return nil, httpkit.FailureUnsupportedCapability.Problem()
	case errors.Is(err, session.ErrInvalid):
		return nil, httpkit.Invalid(httpkit.FieldErrors{"text": "invalid"})
	case err != nil:
		return nil, h.fail("send session message", err)
	default:
		return h.accepted(ctx, s.ID, turnID)
	}
}

func (h sessionHandlers) cancelTurn(ctx context.Context, in *TurnPath) (*httpkit.NoContent, error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	target, ok := h.Conversations.(interface {
		CancelTurn(context.Context, string, string) error
	})
	if !ok {
		return nil, httpkit.FailureUnavailable.Problem()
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

func (h sessionHandlers) replyPermission(ctx context.Context, in *replySessionPermissionRequest) (*httpkit.NoContent, error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if h.Conversations == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	itemID := strings.TrimSpace(in.ItemID)
	if itemID == "" {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"itemId": "required"})
	}
	input := in.Body
	optionID := strings.TrimSpace(input.OptionId)
	if optionID == "" {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"option_id": "required"})
	}
	err = h.Conversations.ReplyPermission(ctx, s.ID, itemID, optionID)
	switch {
	case errors.Is(err, session.ErrInvalid):
		return nil, httpkit.FailurePermissionAlreadyResolved.Problem()
	case err != nil:
		return nil, h.fail("reply session permission", err)
	default:
		return nil, nil
	}
}

func (h sessionHandlers) fail(action string, err error) *httpkit.Problem {
	switch {
	case errors.Is(err, session.ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, session.ErrBusy):
		return httpkit.FailureSessionBusy.Problem()
	case errors.Is(err, session.ErrNotReady):
		return httpkit.FailureSessionNotReady.Problem()
	case errors.Is(err, session.ErrInvalid):
		return httpkit.FailureInvalidInput.Problem()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return httpkit.FailureUnavailable.Problem()
	default:
		if h.Logger != nil {
			h.Logger.Errorw(action, "error", err)
		}
		return httpkit.FailureInternalError.Problem()
	}
}
