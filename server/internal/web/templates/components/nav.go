package components

import "context"

// Sidebar project status markers.
const (
	ProjectIdle     = ""
	ProjectQueued   = "queued"
	ProjectBuilding = "building"
	ProjectReady    = "ready"
	ProjectFailed   = "failed"
)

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
	ID     string
	Title  string
	Href   string
	Status string
	// DeleteAction is the form action that deletes the session.
	DeleteAction string
}

// NavProject is a project listed in the sidebar.
type NavProject struct {
	ID       string
	Name     string
	Status   string
	Sessions []NavSession
	// NewSessionAction is the form action that starts a session in the
	// project. It is empty when the project cannot start one.
	NewSessionAction string
	// DeleteAction is the form action that deletes the project.
	DeleteAction string
	// Folded hides the project's sessions in the sidebar.
	Folded bool
	// RebuildAction is the form action that builds the project's sandbox
	// again, such as after the base image changes. It is empty while a build
	// is queued or running.
	RebuildAction string
	// RetryBuildAction is the same action, set only when the last build
	// failed; the sidebar then shows it as a button in place of the status.
	RetryBuildAction string
}

type navKey struct{}

type returnKey struct{}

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

func sidebarProjects(ctx context.Context) []NavProject {
	if load, ok := ctx.Value(navKey{}).(func(context.Context) []NavProject); ok {
		return load(ctx)
	}
	return nil
}

func projectStatusLabel(status string) string {
	switch status {
	case ProjectQueued:
		return "Sandbox build queued"
	case ProjectBuilding:
		return "Sandbox building"
	case ProjectReady:
		return "Sandbox ready"
	case ProjectFailed:
		return "Sandbox build failed"
	}
	return "No sandbox"
}

func sessionStatusLabel(status string) string {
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
