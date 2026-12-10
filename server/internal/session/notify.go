package session

import "github.com/google/uuid"

// NotificationKind says why a session wants its owner's attention.
type NotificationKind string

const (
	// NotifyApproval: the harness waits for a permission answer.
	NotifyApproval NotificationKind = "approval"
	// NotifyTurnEnded: a turn finished.
	NotifyTurnEnded NotificationKind = "turn_ended"
	// NotifyTurnFailed: a turn failed.
	NotifyTurnFailed NotificationKind = "turn_failed"
)

// Notification tells a session's owner that it needs them or finished. It
// names the session but carries no conversation content.
type Notification struct {
	OwnerID   uuid.UUID
	ProjectID string
	SessionID string
	Kind      NotificationKind
	// Title is the session's title; Body says what happened.
	Title string
	Body  string
}

// Notifier delivers notifications, such as to the owner's phones. Notify
// must return at once; delivery is best effort.
type Notifier interface {
	Notify(Notification)
}

func (m *Manager) notify(s Session, kind NotificationKind, body string) {
	if m.notifier == nil {
		return
	}
	m.notifier.Notify(Notification{
		OwnerID: s.OwnerID, ProjectID: s.ProjectID, SessionID: s.ID, Kind: kind, Title: s.Title, Body: body,
	})
}
