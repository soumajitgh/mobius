package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
)

func (h sessionHandlers) listEvents(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if h.Conversations == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	values, ok := queryValues(w, r)
	if !ok {
		return
	}
	fields := identity.Fields{}
	var after int64
	if values.Has("after") {
		parsed, err := strconv.ParseInt(values.Get("after"), 10, 64)
		if err != nil || parsed < 0 || len(values["after"]) > 1 {
			fields["after"] = "invalid"
		} else {
			after = parsed
		}
	}
	limit := defaultEventsLimit
	if values.Has("limit") {
		parsed, err := strconv.Atoi(values.Get("limit"))
		if err != nil || parsed < 1 || parsed > maxEventsLimit || len(values["limit"]) > 1 {
			fields["limit"] = "invalid"
		} else {
			limit = parsed
		}
	}
	if len(fields) > 0 {
		failure(w, fields)
		return
	}
	transcript, err := h.Conversations.Transcript(r.Context(), s.ID)
	if err != nil {
		h.fail(w, "load session transcript", err)
		return
	}
	var latestSeq int64
	filtered := make([]session.Event, 0, len(transcript.Events))
	for _, e := range transcript.Events {
		if e.Seq > latestSeq {
			latestSeq = e.Seq
		}
		if e.Seq > after {
			filtered = append(filtered, e)
		}
	}
	hasMore := false
	if len(filtered) > limit {
		filtered = filtered[:limit]
		hasMore = true
	}
	out := make([]SessionEvent, 0, len(filtered))
	for _, e := range filtered {
		out = append(out, sessionEventView(s.ID, e))
	}
	writeJSON(w, SessionEventPage{
		Events:    out,
		LatestSeq: latestSeq,
		HasMore:   hasMore,
		Running:   transcript.Running,
		Status:    SessionStatus(s.Status),
	})
}

func (h sessionHandlers) sendMessage(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if h.Conversations == nil || s.Status != session.Ready {
		WriteProblem(w, http.StatusServiceUnavailable, "session_not_ready")
		return
	}
	if s.ProfileID == "" {
		WriteProblem(w, http.StatusConflict, "profile_required")
		return
	}
	input, err := decodeLimit[SendMessageInput](w, r, 64<<10)
	if err != nil {
		failure(w, err)
		return
	}
	text := ""
	if input.Text != nil {
		text = strings.TrimSpace(*input.Text)
	}
	if len(text) > maxMessageBytes {
		WriteProblem(w, http.StatusRequestEntityTooLarge, "message_too_large")
		return
	}
	var refs []session.FileReference
	if input.References != nil {
		if len(*input.References) > session.MaxMessageReferences {
			failure(w, identity.Fields{"references": "max"})
			return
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
			failure(w, identity.Fields{"attachment_ids": "max"})
			return
		}
		attachmentIDs = *input.AttachmentIds
	}
	if text == "" && len(refs) == 0 && len(attachmentIDs) == 0 {
		failure(w, identity.Fields{"text": "required"})
		return
	}
	if sender, ok := h.Conversations.(sessionMessageSender); ok {
		err = sender.SendMessage(r.Context(), s.ID, session.MessageInput{
			Text:          text,
			References:    refs,
			AttachmentIDs: attachmentIDs,
		})
	} else {
		if text == "" {
			failure(w, identity.Fields{"text": "required"})
			return
		}
		err = h.Conversations.Send(r.Context(), s.ID, text)
	}
	switch {
	case errors.Is(err, session.ErrProfileRequired):
		WriteProblem(w, http.StatusConflict, "profile_required")
	case errors.Is(err, session.ErrBusy):
		WriteProblem(w, http.StatusConflict, "session_busy")
	case errors.Is(err, session.ErrNotReady):
		WriteProblem(w, http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrUnsupportedCapability):
		WriteProblem(w, http.StatusUnprocessableEntity, "unsupported_capability")
	case errors.Is(err, session.ErrInvalid):
		failure(w, identity.Fields{"text": "invalid"})
	case err != nil:
		h.fail(w, "send session message", err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func (h sessionHandlers) cancelTurn(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if h.Conversations == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if err := h.Conversations.Cancel(r.Context(), s.ID); err != nil {
		h.fail(w, "cancel session turn", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h sessionHandlers) replyPermission(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if h.Conversations == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	itemID := strings.TrimSpace(chi.URLParam(r, "itemId"))
	if itemID == "" {
		WriteProblem(w, http.StatusBadRequest, "invalid_input")
		return
	}
	input, err := decode[ReplyPermissionInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	optionID := strings.TrimSpace(input.OptionId)
	if optionID == "" {
		failure(w, identity.Fields{"option_id": "required"})
		return
	}
	err = h.Conversations.ReplyPermission(r.Context(), s.ID, itemID, optionID)
	switch {
	case errors.Is(err, session.ErrInvalid):
		WriteProblem(w, http.StatusConflict, "permission_already_resolved")
	case err != nil:
		h.fail(w, "reply session permission", err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func (h sessionHandlers) fail(w http.ResponseWriter, action string, err error) {
	switch {
	case errors.Is(err, session.ErrNotFound):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case errors.Is(err, session.ErrBusy):
		WriteProblem(w, http.StatusConflict, "session_busy")
	case errors.Is(err, session.ErrNotReady):
		WriteProblem(w, http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrInvalid):
		WriteProblem(w, http.StatusBadRequest, "invalid_input")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
	default:
		if h.Logger != nil {
			h.Logger.Errorw(action, "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
	}
}
