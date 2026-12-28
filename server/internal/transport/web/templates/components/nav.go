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

// NavSession is a session listed in the sidebar's recent sessions.
type NavSession struct {
	ID       string
	Title    string
	Href     string
	Status   string
	Starred  bool
	PRNumber int
	PRState  string
	// Project names the project the session belongs to.
	Project string
	// Activity says when the session last changed, such as "3h ago", and
	// ActivityKey orders sessions by it: Unix milliseconds.
	Activity    string
	ActivityKey int64
	// DeleteAction is the form action that deletes the session.
	DeleteAction string
	// RenameAction is the form action that renames the session; empty when
	// sessions cannot be renamed.
	RenameAction string
	// StarAction is the form action that stars or unstars the session; empty
	// when sessions cannot be starred.
	StarAction string
}

// NavProject is a project listed in the sidebar. Its link filters the
// projects page to its sessions.
type NavProject struct {
	Name string
	Href string
}

// Navigation is what the sidebar lists: the most recently active projects,
// the pinned sessions and the first page of the other sessions, most
// recently active first.
type Navigation struct {
	Projects []NavProject
	// MoreProjects reports whether projects beyond Projects exist.
	MoreProjects bool
	Pinned       []NavSession
	Recent       []NavSession
	// More is the address of the next page of recent sessions; empty when
	// there is none.
	More string
}

type navKey struct{}

type returnKey struct{}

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

// WithNavigation attaches the sidebar's loader to a request context. The
// sidebar calls it only when a page renders the admin layout.
func WithNavigation(ctx context.Context, load func(context.Context) Navigation) context.Context {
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

func sidebarNavigation(ctx context.Context) Navigation {
	if load, ok := ctx.Value(navKey{}).(func(context.Context) Navigation); ok {
		return load(ctx)
	}
	return Navigation{}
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
