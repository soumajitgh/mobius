package components

import "context"

// Sidebar session markers: where the session's sandbox is in its lifecycle.
const (
	// SessionStarting: the container and harness are starting.
	SessionStarting = "starting"
	// SessionWorking: the sandbox is up and the agent is running a turn.
	SessionWorking = "working"
	// SessionLive: the sandbox is up and waiting for a message.
	SessionLive = "live"
	// SessionIdle: the sandbox is stopped; the next message starts it.
	SessionIdle = "idle"
	// SessionFailed: the sandbox could not start.
	SessionFailed = "failed"
)

// NavSession is a session listed under its project in the sidebar.
type NavSession struct {
	ID       string
	Title    string
	Href     string
	Status   string
	Starred  bool
	PRNumber int
	PRState  string
	// DeleteAction is the form action that deletes the session.
	DeleteAction string
	// RenameAction is the form action that renames the session; empty when
	// sessions cannot be renamed.
	RenameAction string
	// StarAction is the form action that stars or unstars the session; empty
	// when sessions cannot be starred.
	StarAction string
}

// NavProject is a project listed in the sidebar.
type NavProject struct {
	ID       string
	Name     string
	Sessions []NavSession
	// NewSessionAction is the form action that starts a session in the
	// project. It is empty when the project cannot start one.
	NewSessionAction string
	// DeleteAction is the form action that deletes the project.
	DeleteAction string
	// Folded hides the project's sessions in the sidebar.
	Folded bool
}

// SidebarPairing holds the QR code and manual fallback code rendered at the
// bottom of the admin sidebar for pairing the mobile app.
type SidebarPairing struct {
	Code      string
	ServerURL string
	QRSVG     string
}

type navKey struct{}

type returnKey struct{}

type pairingKey struct{}

type collapsedKey struct{}

// WithSidebarCollapsed records whether the sidebar renders as a rail of icons.
func WithSidebarCollapsed(ctx context.Context, collapsed bool) context.Context {
	return context.WithValue(ctx, collapsedKey{}, collapsed)
}

// SidebarCollapsed reports whether the sidebar renders as a rail of icons.
func SidebarCollapsed(ctx context.Context) bool {
	collapsed, _ := ctx.Value(collapsedKey{}).(bool)
	return collapsed
}

func sidebarToggleLabel(collapsed bool) string {
	if collapsed {
		return "Expand sidebar"
	}
	return "Collapse sidebar"
}

// WithProjects attaches the sidebar's project loader to a request context.
// The sidebar calls it only when a page renders the admin layout.
func WithProjects(ctx context.Context, load func(context.Context) []NavProject) context.Context {
	return context.WithValue(ctx, navKey{}, load)
}

// WithReturnPath records the page being rendered, so sidebar actions can come
// back to it.
func WithReturnPath(ctx context.Context, path string) context.Context {
	return context.WithValue(ctx, returnKey{}, path)
}

func returnPath(ctx context.Context) string {
	path, _ := ctx.Value(returnKey{}).(string)
	return path
}

// sessionsFolded reports whether the sidebar folds a project's sessions. The
// project holding the current page's session always stays open.
func sessionsFolded(p NavProject, section string) bool {
	if !p.Folded {
		return false
	}
	for _, s := range p.Sessions {
		if section == "session/"+s.ID {
			return false
		}
	}
	return true
}

// WithPairing attaches the sidebar's pairing QR loader to a request context.
func WithPairing(ctx context.Context, load func(context.Context) *SidebarPairing) context.Context {
	return context.WithValue(ctx, pairingKey{}, load)
}

func sidebarPairing(ctx context.Context) *SidebarPairing {
	if load, ok := ctx.Value(pairingKey{}).(func(context.Context) *SidebarPairing); ok {
		return load(ctx)
	}
	return nil
}

func sidebarProjects(ctx context.Context) []NavProject {
	if load, ok := ctx.Value(navKey{}).(func(context.Context) []NavProject); ok {
		return load(ctx)
	}
	return nil
}

func SessionStatusLabel(status string) string {
	switch status {
	case SessionStarting:
		return "Sandbox starting"
	case SessionWorking:
		return "Agent working"
	case SessionLive:
		return "Sandbox running"
	case SessionIdle:
		return "Sandbox stopped"
	}
	return "Sandbox failed"
}

func foldTitle(folded bool) string {
	if folded {
		return "Show sessions"
	}
	return "Hide sessions"
}
