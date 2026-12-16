package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
)

const maxAttachmentUploadBody = session.MaxAttachmentBytes + (256 << 10)

func (h sessionHandlers) listCommands(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	var cmds []session.AvailableCommand
	if reader, ok := h.Conversations.(sessionCommandsReader); ok {
		var err error
		cmds, err = reader.Commands(r.Context(), s.ID)
		if err != nil {
			h.fail(w, "list session commands", err)
			return
		}
	} else {
		cmds = s.Commands
	}
	writeJSON(w, SessionCommandList{Commands: sessionCommandViews(cmds)})
}

func (h sessionHandlers) listFiles(w http.ResponseWriter, r *http.Request) {
	reader, ok := h.Sessions.(sessionFilesReader)
	if !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	res, err := reader.Files(r.Context(), s.ID)
	if err != nil {
		h.fail(w, "list session files", err)
		return
	}
	files := make([]SessionWorkspaceFile, 0, len(res.Files))
	for _, f := range res.Files {
		item := SessionWorkspaceFile{Path: f.Path}
		if f.Size > 0 {
			sz := f.Size
			item.Size = &sz
		}
		if f.GitStatus != "" {
			st := SessionWorkspaceFileGitStatus(f.GitStatus)
			item.GitStatus = &st
		}
		if !f.ModifiedAt.IsZero() {
			mt := f.ModifiedAt.UTC()
			item.ModifiedAt = &mt
		}
		if f.RecentRank > 0 {
			rr := f.RecentRank
			item.RecentRank = &rr
		}
		files = append(files, item)
	}
	writeJSON(w, SessionFileList{
		Files:     files,
		Truncated: res.Truncated,
	})
}

func (h sessionHandlers) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	store, ok := h.Sessions.(sessionAttachmentStore)
	if !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if s.Status != session.Ready {
		WriteProblem(w, http.StatusServiceUnavailable, "session_not_ready")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxAttachmentUploadBody)
	mr, err := r.MultipartReader()
	if err != nil {
		failure(w, identity.Fields{"file": "required"})
		return
	}
	var (
		data     []byte
		filename string
		found    bool
	)
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				WriteProblem(w, http.StatusRequestEntityTooLarge, "attachment_too_large")
				return
			}
			failure(w, identity.Fields{"file": "invalid"})
			return
		}
		if part.FormName() != "file" {
			_ = part.Close()
			continue
		}
		found = true
		filename = part.FileName()
		limited := io.LimitReader(part, session.MaxAttachmentBytes+1)
		data, err = io.ReadAll(limited)
		_ = part.Close()
		if err != nil {
			var maxErr *http.MaxBytesError
			if errors.As(err, &maxErr) {
				WriteProblem(w, http.StatusRequestEntityTooLarge, "attachment_too_large")
				return
			}
			failure(w, identity.Fields{"file": "invalid"})
			return
		}
		if len(data) > session.MaxAttachmentBytes {
			WriteProblem(w, http.StatusRequestEntityTooLarge, "attachment_too_large")
			return
		}
		break
	}
	if !found || len(data) == 0 {
		failure(w, identity.Fields{"file": "required"})
		return
	}

	att, err := store.SaveImageAttachment(r.Context(), s.ID, filename, data)
	switch {
	case errors.Is(err, session.ErrAttachmentTooLarge):
		WriteProblem(w, http.StatusRequestEntityTooLarge, "attachment_too_large")
	case errors.Is(err, session.ErrUnsupportedMediaType):
		WriteProblem(w, http.StatusUnsupportedMediaType, "unsupported_media_type")
	case errors.Is(err, session.ErrNotReady):
		WriteProblem(w, http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrInvalid):
		failure(w, identity.Fields{"file": "invalid"})
	case err != nil:
		h.fail(w, "save session attachment", err)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(sessionAttachmentView(s.ID, *att))
	}
}

func (h sessionHandlers) getAttachment(w http.ResponseWriter, r *http.Request) {
	store, ok := h.Sessions.(sessionAttachmentStore)
	if !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	attachmentID := chi.URLParam(r, "attachmentId")
	if !nanoid.Valid(attachmentID) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	att, fullPath, err := store.OpenImageAttachment(r.Context(), s.ID, attachmentID)
	if err != nil {
		h.fail(w, "open session attachment", err)
		return
	}
	w.Header().Set("Content-Type", att.MimeType)
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, fullPath)
}

func sessionCommandViews(cmds []session.AvailableCommand) []SessionCommand {
	out := make([]SessionCommand, 0, len(cmds))
	for _, c := range cmds {
		item := SessionCommand{Name: c.Name}
		if c.Description != "" {
			d := c.Description
			item.Description = &d
		}
		if c.InputHint != "" {
			hint := c.InputHint
			item.InputHint = &hint
		}
		out = append(out, item)
	}
	return out
}

func sessionAttachmentView(sessionID string, att session.ImageAttachment) SessionAttachment {
	out := SessionAttachment{
		Id:       att.ID,
		MimeType: att.MimeType,
		Name:     att.Name,
		Size:     att.Size,
		Width:    att.Width,
		Height:   att.Height,
		Url:      fmt.Sprintf("%s/%s/attachments/%s", sessionsPath, sessionID, att.ID),
	}
	if !att.CreatedAt.IsZero() {
		created := att.CreatedAt.UTC()
		out.CreatedAt = &created
	}
	return out
}
