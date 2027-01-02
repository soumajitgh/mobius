// Package attachments validates, stores, and loads image attachments for coding
// sessions on disk and in SQLite.
package attachments

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/sessionerr"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"gorm.io/gorm"
)

const (
	// MaxBytes bounds one uploaded image attachment.
	MaxBytes = 8 << 20
	// MaxPerMessage bounds how many images one user message may attach.
	MaxPerMessage = 4
)

var (
	// ErrTooLarge reports an uploaded attachment exceeding MaxBytes.
	ErrTooLarge = errors.New("attachment exceeds size limit")
	// ErrUnsupportedMediaType reports a non-image or corrupt image upload.
	ErrUnsupportedMediaType = errors.New("unsupported attachment media type")
)

var allowedImageExt = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// Image is one persisted image attachment metadata record.
type Image struct {
	ID        string    `json:"id"`
	MimeType  string    `json:"mime_type"`
	Filename  string    `json:"filename,omitempty"`
	Name      string    `json:"name,omitempty"`
	Size      int64     `json:"size,omitempty"`
	Width     int       `json:"width,omitempty"`
	Height    int       `json:"height,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

type record struct {
	ID        string `gorm:"column:id;primaryKey"`
	SessionID string `gorm:"column:session_id"`
	MimeType  string `gorm:"column:mime_type"`
	Filename  string `gorm:"column:filename"`
	Name      string `gorm:"column:name"`
	Size      int64  `gorm:"column:size"`
	Width     int    `gorm:"column:width"`
	Height    int    `gorm:"column:height"`
	CreatedAt string `gorm:"column:created_at"`
}

func (record) TableName() string { return "session_attachments" }

// Store persists attachment metadata in SQLite and image blobs under each
// session's bind-mounted state directory.
type Store struct {
	db *gorm.DB
}

// New creates an attachment store backed by db.
func New(db *gorm.DB) *Store { return &Store{db: db} }

// Save validates data (magic-byte MIME sniffing and header dimension check),
// writes it under stateDir, and records its metadata in SQLite.
func (s *Store) Save(ctx context.Context, sessionID, stateDir, name string, data []byte) (*Image, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: empty attachment", sessionerr.ErrInvalid)
	}
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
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

	cleanName := sanitizeName(name, filename)
	now := time.Now().UTC()
	att := &Image{
		ID:        id,
		MimeType:  mimeType,
		Filename:  filename,
		Name:      cleanName,
		Size:      int64(len(data)),
		Width:     width,
		Height:    height,
		CreatedAt: now,
	}
	rec := record{
		ID:        att.ID,
		SessionID: sessionID,
		MimeType:  att.MimeType,
		Filename:  att.Filename,
		Name:      att.Name,
		Size:      att.Size,
		Width:     att.Width,
		Height:    att.Height,
		CreatedAt: database.FormatTimestamp(now),
	}
	if err := s.db.WithContext(ctx).Create(&rec).Error; err != nil {
		_ = os.Remove(fullPath)
		return nil, fmt.Errorf("record attachment: %w", err)
	}
	return att, nil
}

// Open returns the metadata and host file path for one attachment.
func (s *Store) Open(ctx context.Context, sessionID, stateDir, attachmentID string) (*Image, string, error) {
	if !nanoid.Valid(sessionID) || !nanoid.Valid(attachmentID) {
		return nil, "", sessionerr.ErrNotFound
	}
	att, err := s.Get(ctx, sessionID, attachmentID)
	if err != nil {
		return nil, "", err
	}
	if stateDir == "" {
		return nil, "", sessionerr.ErrNotFound
	}
	fullPath := filepath.Join(stateDir, protocol.AttachmentDir, filepath.Base(att.Filename))
	if _, err := os.Stat(fullPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, "", sessionerr.ErrNotFound
		}
		return nil, "", err
	}
	return att, fullPath, nil
}

// Get fetches one attachment record by ID within sessionID.
func (s *Store) Get(ctx context.Context, sessionID, attachmentID string) (*Image, error) {
	var rec record
	err := s.db.WithContext(ctx).
		Where("id = ? AND session_id = ?", attachmentID, sessionID).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, sessionerr.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	att := Image{
		ID:       rec.ID,
		MimeType: rec.MimeType,
		Filename: rec.Filename,
		Name:     rec.Name,
		Size:     rec.Size,
		Width:    rec.Width,
		Height:   rec.Height,
	}
	if rec.CreatedAt != "" {
		if att.CreatedAt, err = database.ParseTimestamp(rec.CreatedAt); err != nil {
			return nil, err
		}
	}
	return &att, nil
}

// Resolve validates and loads a deduplicated slice of attachment IDs for one message.
func (s *Store) Resolve(ctx context.Context, sessionID string, ids []string) ([]Image, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > MaxPerMessage {
		return nil, fmt.Errorf("%w: too many image attachments", sessionerr.ErrInvalid)
	}
	out := make([]Image, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if !nanoid.Valid(id) {
			return nil, fmt.Errorf("%w: invalid attachment ID", sessionerr.ErrInvalid)
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		att, err := s.Get(ctx, sessionID, id)
		if err != nil {
			if errors.Is(err, sessionerr.ErrNotFound) {
				return nil, fmt.Errorf("%w: attachment not found", sessionerr.ErrInvalid)
			}
			return nil, err
		}
		out = append(out, *att)
	}
	return out, nil
}

func sanitizeName(raw, fallback string) string {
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
