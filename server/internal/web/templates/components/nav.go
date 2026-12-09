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

// NavSession is a session listed under its project in the sidebar.
type NavSession struct {
	ID    string
	Title string
	Href  string
}

// NavProject is a project listed in the sidebar.
type NavProject struct {
	ID       string
	Name     string
	Href     string
	Status   string
	Sessions []NavSession
	// NewSessionAction is the form action that starts a session in the
	// project. It is empty when the project cannot start one.
	NewSessionAction string
}

type navKey struct{}

// WithProjects attaches the sidebar's project loader to a request context.
// The sidebar calls it only when a page renders the admin layout.
func WithProjects(ctx context.Context, load func(context.Context) []NavProject) context.Context {
	return context.WithValue(ctx, navKey{}, load)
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
		return "Queued"
	case ProjectBuilding:
		return "Building"
	case ProjectReady:
		return "Ready"
	case ProjectFailed:
		return "Needs attention"
	}
	return "Not provisioned"
}
