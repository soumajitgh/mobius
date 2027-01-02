package session

import (
	"context"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/terminal"
)

const (
	// TerminalGrace is how long a shell keeps running with nobody watching it.
	TerminalGrace = terminal.DefaultGrace
	// MaxTerminals bounds the shells one session keeps.
	MaxTerminals = terminal.MaxTerminals
)

// ErrTerminalLimit reports a session that already has MaxTerminals shells.
var ErrTerminalLimit = terminal.ErrLimit

type (
	TerminalInfo  = terminal.Info
	TerminalEvent = terminal.Event
	TerminalView  = terminal.View
)

// OpenTerminal starts a shell in the session's sandbox, in its workspace.
// The session must be ready; a session has at most MaxTerminals shells.
func (m *Manager) OpenTerminal(ctx context.Context, sessionID string) (TerminalInfo, error) {
	s, err := m.Get(ctx, sessionID)
	if err != nil {
		return TerminalInfo{}, err
	}
	if s.Status != Ready {
		return TerminalInfo{}, ErrNotReady
	}
	return m.term.Open(s.ProjectID, s.ID)
}

// Terminals lists the session's shells, oldest first.
func (m *Manager) Terminals(sessionID string) []TerminalInfo {
	return m.term.List(sessionID)
}

// AttachTerminal opens a view of one of the session's shells, replacing any
// other view of it. A shell that exited still replays its output.
func (m *Manager) AttachTerminal(sessionID, id string) (*TerminalView, error) {
	return m.term.Attach(sessionID, id)
}

// CloseTerminal ends one of the session's shells and forgets it.
func (m *Manager) CloseTerminal(sessionID, id string) error {
	return m.term.Close(sessionID, id)
}

func (m *Manager) closeTerminals(sessionID string) {
	m.term.CloseSession(sessionID)
}
