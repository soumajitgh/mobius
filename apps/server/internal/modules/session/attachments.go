package session

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/workspace"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"gorm.io/gorm"
)

const (
	// MaxAttachmentBytes bounds one uploaded image attachment.
	MaxAttachmentBytes = 8 << 20
	// MaxMessageImages bounds how many images one user message may attach.
	MaxMessageImages = 4
	// MaxMessageReferences bounds how many workspace file/folder references one
	// user message may attach.
	MaxMessageReferences = 20
)

var (
	// ErrAttachmentTooLarge reports an uploaded attachment exceeding MaxAttachmentBytes.
	ErrAttachmentTooLarge = errors.New("attachment exceeds size limit")
	// ErrUnsupportedMediaType reports a non-image or corrupt image upload.
	ErrUnsupportedMediaType = errors.New("unsupported attachment media type")
	// ErrUnsupportedCapability reports an attempt to use a capability (such as
	// images) that the session's active harness does not support.
	ErrUnsupportedCapability = errors.New("unsupported harness capability")
)

var allowedImageExt = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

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
	stateDir := m.workspace.SessionState(s.ProjectID, s.ID)
	if stateDir == "" {
		return nil, errors.New("session state directory is unavailable")
	}

	mimeType := http.DetectContentType(data)
	ext, ok := allowedImageExt[mimeType]
	if !ok {
		return nil, ErrUnsupportedMediaType
	}
	width, height, err := decodeImageDimensions(mimeType, data)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnsupportedMediaType, err)
	}

	id := nanoid.New()
	filename := id + ext
	attachDir := filepath.Join(stateDir, protocol.AttachmentDir)
	if err := os.MkdirAll(attachDir, 0o755); err != nil {
		return nil, fmt.Errorf("create attachments directory: %w", err)
	}
	fullPath := filepath.Join(attachDir, filename)
	tmpPath := fullPath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0o644); err != nil {
		return nil, fmt.Errorf("write attachment: %w", err)
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		_ = os.Remove(tmpPath)
		return nil, fmt.Errorf("commit attachment: %w", err)
	}

	cleanName := sanitizeAttachmentName(name, filename)
	now := time.Now().UTC()
	att := &ImageAttachment{
		ID:        id,
		MimeType:  mimeType,
		Filename:  filename,
		Name:      cleanName,
		Size:      int64(len(data)),
		Width:     width,
		Height:    height,
		CreatedAt: now,
	}
	rec := sessionAttachmentRecord{
		ID:        att.ID,
		SessionID: s.ID,
		MimeType:  att.MimeType,
		Filename:  att.Filename,
		Name:      att.Name,
		Size:      att.Size,
		Width:     att.Width,
		Height:    att.Height,
		CreatedAt: formatTime(att.CreatedAt),
	}
	if err := m.db.WithContext(ctx).Create(&rec).Error; err != nil {
		_ = os.Remove(fullPath)
		return nil, fmt.Errorf("record attachment: %w", err)
	}
	return att, nil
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
	att, err := m.getAttachment(ctx, s.ID, attachmentID)
	if err != nil {
		return nil, "", err
	}
	if m.workspace == nil {
		return nil, "", ErrNotFound
	}
	stateDir := m.workspace.SessionState(s.ProjectID, s.ID)
	if stateDir == "" {
		return nil, "", ErrNotFound
	}
	fullPath := filepath.Join(stateDir, protocol.AttachmentDir, filepath.Base(att.Filename))
	if _, err := os.Stat(fullPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", ErrNotFound
		}
		return nil, "", err
	}
	return att, fullPath, nil
}

func (m *Manager) getAttachment(ctx context.Context, sessionID, attachmentID string) (*ImageAttachment, error) {
	var rec sessionAttachmentRecord
	err := m.db.WithContext(ctx).
		Where("id = ? AND session_id = ?", attachmentID, sessionID).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	att := ImageAttachment{
		ID:       rec.ID,
		MimeType: rec.MimeType,
		Filename: rec.Filename,
		Name:     rec.Name,
		Size:     rec.Size,
		Width:    rec.Width,
		Height:   rec.Height,
	}
	if rec.CreatedAt != "" {
		if att.CreatedAt, err = time.Parse(time.RFC3339Nano, rec.CreatedAt); err != nil {
			return nil, err
		}
	}
	return &att, nil
}

func (m *Manager) resolveAttachments(ctx context.Context, sessionID string, ids []string) ([]ImageAttachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > MaxMessageImages {
		return nil, fmt.Errorf("%w: too many image attachments", ErrInvalid)
	}
	out := make([]ImageAttachment, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if !validID(id) {
			return nil, fmt.Errorf("%w: invalid attachment ID", ErrInvalid)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		att, err := m.getAttachment(ctx, sessionID, id)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, fmt.Errorf("%w: attachment not found", ErrInvalid)
			}
			return nil, err
		}
		out = append(out, *att)
	}
	return out, nil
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

func sanitizeAttachmentName(raw, fallback string) string {
	base := strings.TrimSpace(filepath.Base(strings.ReplaceAll(raw, "\\", "/")))
	if base == "" || base == "." || base == "/" || base == ".." {
		return fallback
	}
	if len(base) > 120 {
		base = base[:120]
	}
	return base
}

func decodeImageDimensions(mimeType string, data []byte) (int, int, error) {
	if mimeType == "image/webp" {
		return decodeWebPDimensions(data)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, 0, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return 0, 0, errors.New("invalid image dimensions")
	}
	return cfg.Width, cfg.Height, nil
}

// decodeWebPDimensions parses VP8, VP8L, or VP8X headers so WebP uploads are
// validated without pulling in an external codec dependency.
func decodeWebPDimensions(data []byte) (int, int, error) {
	if len(data) < 30 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return 0, 0, errors.New("invalid WebP header")
	}
	chunk := string(data[12:16])
	switch chunk {
	case "VP8X":
		w := 1 + (int(data[24]) | int(data[25])<<8 | int(data[26])<<16)
		h := 1 + (int(data[27]) | int(data[28])<<8 | int(data[29])<<16)
		return w, h, nil
	case "VP8L":
		if data[20] != 0x2f {
			return 0, 0, errors.New("invalid VP8L signature")
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, nil
	case "VP8 ":
		if data[23] != 0x9d || data[24] != 0x01 || data[25] != 0x2a {
			return 0, 0, errors.New("invalid VP8 frame sync")
		}
		w := int(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff)
		if w == 0 || h == 0 {
			return 0, 0, errors.New("invalid VP8 dimensions")
		}
		return w, h, nil
	default:
		return 0, 0, errors.New("unsupported WebP chunk")
	}
}
