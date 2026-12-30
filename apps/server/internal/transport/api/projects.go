package api

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"go.uber.org/zap"
)

// ProjectManager is the project registry the projects API serves.
type ProjectManager interface {
	Create(context.Context, project.CreateRequest) (*project.Project, error)
	Get(context.Context, string) (*project.Project, error)
	List(context.Context) ([]project.Project, error)
	Update(context.Context, string, project.UpdateRequest) error
	SetStarred(ctx context.Context, id string, starred bool) error
	Delete(context.Context, string) error
}

// ProjectSessions lists a project's sessions and deletes them with the project.
type ProjectSessions interface {
	Create(context.Context, session.CreateRequest) (*session.Session, error)
	Get(context.Context, string) (*session.Session, error)
	List(ctx context.Context, projectID string) ([]session.Session, error)
	Delete(ctx context.Context, id string) error
}

type projectSessionBulkDeleter interface {
	DeleteByProject(ctx context.Context, projectID string) error
}

const (
	projectsPath      = "/api/v1/projects"
	sandboxImagesPath = "/api/v1/sandbox-images"
)

// Field limits, as published in packages/api/openapi.yaml.
const (
	maxProjectName        = 200
	maxProjectDescription = 2000
	maxRepositoryURL      = 2048
	maxBranch             = 255
	maxSetupInstructions  = 8000
	maxSandboxImage       = sandbox.MaxImageName
)

// Page sizes, as published in packages/api/openapi.yaml.
const (
	defaultProjectPage = 50
	defaultSessionPage = 30
	maxPage            = 100
	maxSessionQuery    = 200
)

// List orders, as published in packages/api/openapi.yaml. Each order's name goes into
// its cursors.
var (
	projectOrder  = pageOrder{name: "p"}
	sessionOrders = map[string]pageOrder{
		"recent":     {name: "r"},
		"recent_asc": {name: "ra", ascending: true},
		"newest":     {name: "n"},
		"oldest":     {name: "o", ascending: true},
		"title":      {name: "t", ascending: true, byLabel: true},
		"project":    {name: "pr", ascending: true, byLabel: true},
	}
)

// ProjectRoutes mounts the authenticated projects and sandbox-images REST API
// onto the caller's pre-authenticated read, write and slow-write router groups.
func ProjectRoutes(
	reads, writes, slowWrites chi.Router,
	projects ProjectManager,
	sessions ProjectSessions,
	images sandbox.Catalog,
	logger *zap.SugaredLogger,
) {
	if projects == nil {
		return
	}
	h := projectHandlers{projects: projects, sessions: sessions, images: images, logger: logger}
	reads.Get(projectsPath, h.list)
	writes.Post(projectsPath, h.create)
	reads.Get(projectsPath+"/{projectId}", h.get)
	writes.Patch(projectsPath+"/{projectId}", h.update)
	slowWrites.Delete(projectsPath+"/{projectId}", h.delete)
	reads.Get(sandboxImagesPath, h.sandboxImages)
}

type projectHandlers struct {
	projects ProjectManager
	sessions ProjectSessions
	images   sandbox.Catalog
	logger   *zap.SugaredLogger
}

type sessionStats struct {
	count int
	last  time.Time
}

func (h projectHandlers) activity(ctx context.Context, owner uuid.UUID, projectID string) (map[string]sessionStats, error) {
	out := map[string]sessionStats{}
	if h.sessions == nil {
		return out, nil
	}
	list, err := h.sessions.List(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
		if s.OwnerID != owner {
			continue
		}
		stats := out[s.ProjectID]
		stats.count++
		if s.UpdatedAt.After(stats.last) {
			stats.last = s.UpdatedAt
		}
		out[s.ProjectID] = stats
	}
	return out, nil
}

func projectView(p project.Project, stats sessionStats) Project {
	view := Project{
		Id:                p.ID,
		Name:              p.Name,
		Description:       p.Description,
		RepositoryUrl:     p.RepositoryURL,
		DefaultBranch:     p.DefaultBranch,
		SetupInstructions: p.SetupInstructions,
		SandboxImage:      p.SandboxImage,
		Starred:           p.Starred(),
		SessionCount:      stats.count,
		CreatedAt:         p.CreatedAt,
		UpdatedAt:         p.UpdatedAt,
	}
	if !stats.last.IsZero() {
		last := stats.last
		view.LastActivityAt = &last
	}
	return view
}

func activeAt(p project.Project, stats sessionStats) time.Time {
	if stats.last.After(p.UpdatedAt) {
		return stats.last
	}
	return p.UpdatedAt
}

func (h projectHandlers) list(w http.ResponseWriter, r *http.Request) {
	values, ok := queryValues(w, r)
	if !ok {
		return
	}
	page, ok := readPage(w, values, projectOrder, defaultProjectPage, maxPage)
	if !ok {
		return
	}
	projects, err := h.projects.List(r.Context())
	if err != nil {
		h.fail(w, "list projects", err)
		return
	}
	owner := middleware.Principal(r).User.ID
	stats, err := h.activity(r.Context(), owner, "")
	if err != nil {
		h.fail(w, "list sessions for projects", err)
		return
	}
	items, next := paginate(projects, func(p project.Project) pageKey {
		return pageKey{pinned: p.Starred(), at: activeAt(p, stats[p.ID]), id: p.ID}
	}, page)
	out := ProjectList{Projects: make([]Project, 0, len(items)), NextCursor: next}
	for _, p := range items {
		out.Projects = append(out.Projects, projectView(p, stats[p.ID]))
	}
	writeJSON(w, out)
}

// sessionParams narrows and sorts a session list.
type sessionParams struct {
	query  string
	filter string
	order  pageOrder
}

func readSessionParams(w http.ResponseWriter, values url.Values) (sessionParams, bool) {
	fields := fieldErrors{}
	params := sessionParams{order: sessionOrders["recent"]}
	if len(values["query"]) > 1 {
		fields["query"] = "invalid"
	} else if q := strings.TrimSpace(values.Get("query")); utf8.RuneCountInString(q) > maxSessionQuery {
		fields["query"] = "max"
	} else {
		params.query = strings.ToLower(q)
	}
	if values.Has("sort") {
		order, ok := sessionOrders[values.Get("sort")]
		if !ok || len(values["sort"]) > 1 {
			fields["sort"] = "invalid"
		}
		params.order = order
	}
	if values.Has("filter") {
		params.filter = values.Get("filter")
		switch params.filter {
		case "active", "pull_request", "stopped", "running", "starting", "idle", "failed", "starred":
		default:
			fields["filter"] = "invalid"
		}
		if len(values["filter"]) > 1 {
			fields["filter"] = "invalid"
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return sessionParams{}, false
	}
	return params, true
}

func (p sessionParams) matchesQuery(s session.Session, projectName string) bool {
	if p.query == "" {
		return true
	}
	return strings.Contains(strings.ToLower(s.Title), p.query) ||
		strings.Contains(strings.ToLower(projectName), p.query)
}

func (p sessionParams) matchesFilter(s session.Session, lifecycle SessionLifecycle) bool {
	active := lifecycle == SessionLifecycleWorking || lifecycle == SessionLifecycleStarting
	switch p.filter {
	case "active":
		return active
	case "pull_request":
		return s.PR != nil && (s.PR.State == gitprovider.PRStateOpen || s.PR.State == gitprovider.PRStateDraft)
	case "stopped":
		return !active
	case "running":
		return lifecycle == SessionLifecycleWorking || lifecycle == SessionLifecycleLive
	case "starting":
		return lifecycle == SessionLifecycleStarting
	case "idle":
		return lifecycle == SessionLifecycleIdle
	case "failed":
		return lifecycle == SessionLifecycleFailed
	case "starred":
		return s.Starred()
	}
	return true
}
