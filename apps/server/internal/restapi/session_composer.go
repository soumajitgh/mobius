package restapi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
)

const maxAttachmentUploadBody = session.MaxAttachmentBytes + (256 << 10)

var (
	binarySchema = &huma.Schema{Type: huma.TypeString, Format: "binary"}

	imageContent = map[string]*huma.MediaType{
		"image/png":  {Schema: binarySchema},
		"image/jpeg": {Schema: binarySchema},
		"image/webp": {Schema: binarySchema},
		"image/gif":  {Schema: binarySchema},
	}

	attachmentUpload = &huma.RequestBody{
		Required: true,
		Content: map[string]*huma.MediaType{"multipart/form-data": {Schema: &huma.Schema{
			Type:       huma.TypeObject,
			Required:   []string{"file"},
			Properties: map[string]*huma.Schema{"file": binarySchema},
		}}},
	}
)

func (h sessionHandlers) listCommands(ctx context.Context, in *SessionPath) (*response[SessionCommandList], error) {
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	var cmds []session.AvailableCommand
	if h.cmdsRead != nil {
		var err error
		cmds, err = h.cmdsRead.Commands(ctx, s.ID)
		if err != nil {
			return nil, h.fail("list session commands", err)
		}
	} else {
		cmds = s.Commands
	}
	return respond(SessionCommandList{Commands: sessionCommandViews(cmds)}), nil
}

func (h sessionHandlers) listFiles(ctx context.Context, in *SessionPath) (*response[SessionFileList], error) {
	if h.filesRead == nil {
		return nil, problem(http.StatusServiceUnavailable, "unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	res, err := h.filesRead.Files(ctx, s.ID)
	if err != nil {
		return nil, h.fail("list session files", err)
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
	return respond(SessionFileList{
		Files:     files,
		Truncated: res.Truncated,
	}), nil
}

// limitAttachment caps the upload, which the handler reads itself.
func limitAttachment(ctx huma.Context, next func(huma.Context)) {
	// The handler reads the request from httpRequest, and Unwrap returns a copy.
	_, w := humachi.Unwrap(ctx)
	r := httpRequest(ctx.Context())
	r.Body = http.MaxBytesReader(w, r.Body, maxAttachmentUploadBody)
	next(ctx)
}

func (h sessionHandlers) uploadAttachment(ctx context.Context, in *SessionPath) (*created[SessionAttachment], error) {
	if h.attachments == nil {
		return nil, problem(http.StatusServiceUnavailable, "unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	if s.Status != session.Ready {
		return nil, problem(http.StatusServiceUnavailable, "session_not_ready")
	}
	mr, err := httpRequest(ctx).MultipartReader()
	if err != nil {
		return nil, invalid(fieldErrors{"file": "required"})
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
				return nil, problem(http.StatusRequestEntityTooLarge, "attachment_too_large")
			}
			return nil, invalid(fieldErrors{"file": "invalid"})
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
				return nil, problem(http.StatusRequestEntityTooLarge, "attachment_too_large")
			}
			return nil, invalid(fieldErrors{"file": "invalid"})
		}
		if len(data) > session.MaxAttachmentBytes {
			return nil, problem(http.StatusRequestEntityTooLarge, "attachment_too_large")
		}
		break
	}
	if !found || len(data) == 0 {
		return nil, invalid(fieldErrors{"file": "required"})
	}

	att, err := h.attachments.SaveImageAttachment(ctx, s.ID, filename, data)
	switch {
	case errors.Is(err, session.ErrAttachmentTooLarge):
		return nil, problem(http.StatusRequestEntityTooLarge, "attachment_too_large")
	case errors.Is(err, session.ErrUnsupportedMediaType):
		return nil, problem(http.StatusUnsupportedMediaType, "unsupported_media_type")
	case errors.Is(err, session.ErrNotReady):
		return nil, problem(http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrInvalid):
		return nil, invalid(fieldErrors{"file": "invalid"})
	case err != nil:
		return nil, h.fail("save session attachment", err)
	default:
		view := sessionAttachmentView(s.ID, *att)
		return newResource(view.Url, view), nil
	}
}

// attachmentContent streams an image file.
type attachmentContent struct {
	Body func(huma.Context)
}

func (h sessionHandlers) getAttachment(ctx context.Context, in *AttachmentPath) (*attachmentContent, error) {
	if h.attachments == nil {
		return nil, problem(http.StatusServiceUnavailable, "unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	attachmentID := in.AttachmentID
	if !nanoid.Valid(attachmentID) {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	att, fullPath, err := h.attachments.OpenImageAttachment(ctx, s.ID, attachmentID)
	if err != nil {
		return nil, h.fail("open session attachment", err)
	}
	return &attachmentContent{Body: func(ctx huma.Context) {
		r, w := humachi.Unwrap(ctx)
		w.Header().Set("Content-Type", att.MimeType)
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		http.ServeFile(w, r, fullPath)
	}}, nil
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
