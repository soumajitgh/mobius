package identity

import (
	"context"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	DeviceKindMobile  = "mobile"
	DeviceKindWeb     = "web"
	DeviceKindAPI     = "api"
	DeviceKindUnknown = "unknown"

	maxDeviceNameLength = 80
)

// Device represents an active authenticated session (paired mobile app, web
// browser, or API client) connected to the server.
type Device struct {
	ID            uuid.UUID
	Name          string
	Model         string
	Kind          string
	UserAgent     string
	IPAddress     string
	CreatedAt     time.Time
	LastUsedAt    time.Time
	ExpiresAt     time.Time
	LastSeenAt    time.Time
	LastAction    string
	RequestCount  uint64
	ActiveStreams int
}

// EffectiveLastSeen returns the most recent observed activity timestamp for
// the device, preferring live in-memory telemetry over the persisted timestamp.
func (d Device) EffectiveLastSeen() time.Time {
	if !d.LastSeenAt.IsZero() && d.LastSeenAt.After(d.LastUsedAt) {
		return d.LastSeenAt
	}
	if !d.LastUsedAt.IsZero() {
		return d.LastUsedAt
	}
	return d.CreatedAt
}

// ListDevices returns all active, non-expired sessions for the owner, enriched
// with live in-memory activity and ordered most recently active first.
func (s *Service) ListDevices(ctx context.Context, owner uuid.UUID) ([]Device, error) {
	if owner == uuid.Nil {
		return nil, ErrDenied
	}
	devices, err := s.repo.ListSessions(ctx, owner)
	if err != nil {
		return nil, err
	}
	for i := range devices {
		if snap, ok := s.activity.snapshot(devices[i].ID); ok {
			if snap.lastSeen.After(devices[i].LastUsedAt) {
				devices[i].LastSeenAt = snap.lastSeen
			}
			if snap.lastIP != "" {
				devices[i].IPAddress = snap.lastIP
			}
			devices[i].LastAction = snap.lastAction
			devices[i].RequestCount = snap.requests
			devices[i].ActiveStreams = snap.activeStreams
		}
		if devices[i].LastSeenAt.IsZero() {
			devices[i].LastSeenAt = devices[i].LastUsedAt
		}
	}
	slices.SortFunc(devices, func(a, b Device) int {
		at, bt := a.EffectiveLastSeen(), b.EffectiveLastSeen()
		if bt.After(at) {
			return 1
		}
		if at.After(bt) {
			return -1
		}
		if b.CreatedAt.After(a.CreatedAt) {
			return 1
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		return strings.Compare(a.ID.String(), b.ID.String())
	})
	return devices, nil
}

// RecordDeviceModel is best-effort metadata for the authenticated session.
// A missing or malformed report must not undo a previous model or a custom name.
func (s *Service) RecordDeviceModel(ctx context.Context, session uuid.UUID, raw string) {
	if raw == "" || !utf8.ValidString(raw) || session == uuid.Nil {
		return
	}
	model, err := normalizeDeviceName(raw)
	if err != nil || model == "" {
		return
	}
	if err := s.repo.SetDeviceModel(ctx, session, model); err != nil && s.log != nil {
		s.log.Warnw("record device model", "error", err)
	}
}

// RenameDevice updates the user-defined label for a connected device session.
// An empty name clears the custom label so the UI falls back to auto-detection.
func (s *Service) RenameDevice(ctx context.Context, owner, session uuid.UUID, rawName string) error {
	if owner == uuid.Nil || session == uuid.Nil {
		return ErrMissing
	}
	name, err := normalizeDeviceName(rawName)
	if err != nil {
		return err
	}
	return s.repo.RenameSession(ctx, owner, session, name)
}

// UnpairDevice revokes a connected device session, immediately invalidating
// its access and refresh tokens as well as any pairing codes it issued.
func (s *Service) UnpairDevice(ctx context.Context, owner, session uuid.UUID) error {
	if owner == uuid.Nil || session == uuid.Nil {
		return ErrMissing
	}
	if err := s.repo.RevokeSession(ctx, owner, session); err != nil {
		return err
	}
	s.pairing.revokeSession(session)
	s.activity.forget(session)
	if s.log != nil {
		s.log.Infow("device unpaired", "user", owner, "session", session)
	}
	return nil
}

func normalizeDeviceName(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil
	}
	if len([]rune(trimmed)) > maxDeviceNameLength {
		return "", Fields{"name": "too_long"}
	}
	for _, r := range trimmed {
		if unicode.IsControl(r) {
			return "", Fields{"name": "invalid"}
		}
	}
	return trimmed, nil
}
