package session

import (
	"context"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/browser"
)

// BrowserViewGrace is how long a session's browser view keeps streaming with
// nobody watching, so a viewer that reconnects gets a picture at once.
const BrowserViewGrace = browser.DefaultGrace

var (
	// ErrBrowserNotRunning reports a session whose browser is not running.
	ErrBrowserNotRunning = browser.ErrNotRunning
	// ErrBrowserViewEnded reports a browser view that stopped streaming.
	ErrBrowserViewEnded = browser.ErrViewEnded
)

type (
	BrowserStatus = browser.Status
	BrowserMode   = browser.Mode
	BrowserTab    = browser.Tab
	BrowserState  = browser.State
	BrowserFrame  = browser.Frame
	BrowserUpdate = browser.Update
	BrowserViewer = browser.Viewer
	BrowserView   = browser.View
)

const (
	BrowserThumbnail = browser.Thumbnail
	BrowserFull      = browser.Full
)

// BrowserRunning reports whether the session's browser runs, as its session
// host last reported.
func (m *Manager) BrowserRunning(id string) bool {
	return m.browser.Running(id)
}

func (m *Manager) noteBrowser(id string, running bool) {
	m.browser.Note(id, running)
}

// AttachBrowser starts showing a session's browser to a viewer. It returns
// ErrBrowserNotRunning when the session's browser does not run.
func (m *Manager) AttachBrowser(ctx context.Context, sessionID string, mode BrowserMode) (BrowserViewer, error) {
	if !validID(sessionID) || !mode.Valid() {
		return nil, ErrNotFound
	}
	s, err := m.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return nil, ErrNotFound
	}
	return m.browser.Attach(s.ProjectID, sessionID, mode)
}

func (m *Manager) closeBrowserViews(sessionID string) {
	m.browser.CloseSession(sessionID)
}
