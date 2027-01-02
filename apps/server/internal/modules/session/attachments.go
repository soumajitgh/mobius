package session

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/attachments"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/workspace"
)

const (
	// MaxAttachmentBytes bounds one uploaded image attachment.
	MaxAttachmentBytes = attachments.MaxBytes
	// MaxMessageImages bounds how many images one user message may attach.
	MaxMessageImages = attachments.MaxPerMessage
	// MaxMessageReferences bounds how many workspace file/folder references one
	// user message may attach.
	MaxMessageReferences = 20
)

var (
	// ErrAttachmentTooLarge reports an uploaded attachment exceeding MaxAttachmentBytes.
	ErrAttachmentTooLarge = attachments.ErrTooLarge
	// ErrUnsupportedMediaType reports a non-image or corrupt image upload.
	ErrUnsupportedMediaType = attachments.ErrUnsupportedMediaType
	// ErrUnsupportedCapability reports an attempt to use a capability (such as
	// images) that the session's active harness does not support.
	ErrUnsupportedCapability = errors.New("unsupported harness capability")
)

// ImageAttachment describes an image stored for a session and optionally
// attached to a user message.
type ImageAttachment = attachments.Image

// SaveImageAttachment validates an uploaded image (magic-byte MIME sniffing
// and header dimension check), writes it to the session's bind-mounted state
// directory, and records its metadata in SQLite.
func (m *Manager) SaveImageAttachment(ctx context.Context, sessionID, name string, data []byte) (*ImageAttachment, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty attachment", ErrInvalid)
	}
	if len(data) > MaxAttachmentBytes {
		return nil, ErrAttachmentTooLarge
	}
	s, err := m.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if s.Status != Ready {
		return nil, ErrNotReady
	}
	if m.workspace == nil {
		return nil, errors.New("session workspace storage is unavailable")
	}
	return attachments.New(m.db).Save(ctx, s.ID, m.workspace.SessionState(s.ProjectID, s.ID), name, data)
}

// OpenImageAttachment returns the metadata and host path for an attachment
// belonging to sessionID.
func (m *Manager) OpenImageAttachment(ctx context.Context, sessionID, attachmentID string) (*ImageAttachment, string, error) {
	if !validID(sessionID) || !validID(attachmentID) {
		return nil, "", ErrNotFound
	}
	s, err := m.Get(ctx, sessionID)
	if err != nil {
		return nil, "", err
	}
	if m.workspace == nil {
		return nil, "", ErrNotFound
	}
	return attachments.New(m.db).Open(ctx, s.ID, m.workspace.SessionState(s.ProjectID, s.ID), attachmentID)
}

func (m *Manager) resolveAttachments(ctx context.Context, sessionID string, ids []string) ([]ImageAttachment, error) {
	return attachments.New(m.db).Resolve(ctx, sessionID, ids)
}

func normalizeReferences(refs []FileReference) ([]FileReference, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	if len(refs) > MaxMessageReferences {
		return nil, fmt.Errorf("%w: too many file references", ErrInvalid)
	}
	out := make([]FileReference, 0, len(refs))
	seen := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		clean, ok := workspace.CleanPath(ref.Path)
		if !ok {
			return nil, fmt.Errorf("%w: invalid workspace path", ErrInvalid)
		}
		kind := strings.TrimSpace(ref.Kind)
		if kind == "" {
			kind = "file"
		}
		if kind != "file" && kind != "directory" {
			return nil, fmt.Errorf("%w: invalid reference kind", ErrInvalid)
		}
		key := kind + ":" + clean
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, FileReference{Path: clean, Kind: kind})
	}
	return out, nil
}
