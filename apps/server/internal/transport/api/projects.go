package api

import (
	"context"
	"net/http"
	"strings"
	"time"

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

// Field limits, as documented in the tags of CreateProjectInput and
// UpdateProjectInput.
const (
	maxProjectName        = 200
	maxProjectDescription = 2000
	maxRepositoryURL      = 2048
	maxBranch             = 255
	maxSetupInstructions  = 8000
	maxSandboxImage       = sandbox.MaxImageName
)

// List orders, as documented in the sort tag of listSessionsRequest. Each order's name goes into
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
	reads, writes, slowWrites Group,
	projects ProjectManager,
	sessions ProjectSessions,
	images sandbox.Catalog,
	logger *zap.SugaredLogger,
) {
	if projects == nil {
		return
	}
	h := projectHandlers{projects: projects, sessions: sessions, images: images, logger: logger}
	register(reads, operation{
		ID: "listProjects", Method: http.MethodGet, Path: projectsPath, Tag: "Projects",
		Summary: "List projects",
		Description: "Lists active projects. Starred projects come first; within each group projects are most recently " +
			"active first: by the time any of their sessions last changed, or when the project itself last " +
			"changed if that is later. Each project carries its session count. Results come in pages; pass " +
			"next_cursor as cursor to read the next one.",
		Returns: "A page of active projects.",
		Errors:  []int{http.StatusBadRequest},
	}, h.list)
	register(writes, operation{
		ID: "createProject", Method: http.MethodPost, Path: projectsPath, Tag: "Projects",
		Summary: "Create project",
		Description: "Creates a project and its workspace. Sessions clone repository_url; omit it for a project that " +
			"starts from an empty repository. When name is omitted it is taken from the last segment of " +
			"repository_url. Fields that fail validation are named in the invalid_input problem's fields.",
		Status:  http.StatusCreated,
		Returns: "Project created.",
		Errors:  []int{http.StatusBadRequest},
	}, h.create)
	register(reads, operation{
		ID: "getProject", Method: http.MethodGet, Path: projectsPath + "/{projectId}", Tag: "Projects",
		Summary:     "Get project",
		Description: "Returns one active project.",
		Returns:     "The project.",
		Errors:      []int{http.StatusNotFound},
	}, h.get)
	register(writes, operation{
		ID: "updateProject", Method: http.MethodPatch, Path: projectsPath + "/{projectId}", Tag: "Projects",
		Summary: "Update project",
		Description: "Changes only the fields sent. An empty string clears an optional field; name cannot be cleared. " +
			"A new repository_url or default_branch applies to sessions created afterwards. Starring or " +
			"unstarring a project does not change its updated_at.",
		Returns: "The updated project.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound},
	}, h.update)
	register(slowWrites, operation{
		ID: "deleteProject", Method: http.MethodDelete, Path: projectsPath + "/{projectId}", Tag: "Projects",
		Summary: "Delete project",
		Description: "Deletes the project's sessions, with their sandboxes and clones, then removes the project from " +
			"the list. The project's own workspace directory is kept on the server.",
		Status:  http.StatusNoContent,
		Returns: "Deleted.",
		Errors:  []int{http.StatusNotFound},
	}, h.delete)
	register(reads, operation{
		ID: "listSandboxImages", Method: http.MethodGet, Path: sandboxImagesPath, Tag: "Projects",
		Summary: "List sandbox images",
		Description: "Lists the sandbox images the server administrator configured in MOBIUS_SERVER_SANDBOX_IMAGES, " +
			"which a project can choose instead of the Mobius base image. The list is empty when none are " +
			"configured.",
		Returns: "Configured sandbox images.",
	}, h.sandboxImages)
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

type listProjectsRequest struct {
	Cursor string `query:"cursor" maxLength:"256" pattern:"^[A-Za-z0-9_-]+$" doc:"Opaque cursor from a previous page's next_cursor. Omit it for the first page. A cursor that cannot be read fails with 400 invalid_cursor."`
	Limit  int    `query:"limit" minimum:"1" maximum:"100" default:"50" doc:"Maximum number of projects to return."`
}

func (h projectHandlers) list(ctx context.Context, in *listProjectsRequest) (*response[ProjectList], error) {
	page, err := readPage(projectOrder, in.Cursor, in.Limit)
	if err != nil {
		return nil, err
	}
	projects, err := h.projects.List(ctx)
	if err != nil {
		return nil, h.fail("list projects", err)
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	stats, err := h.activity(ctx, owner, "")
	if err != nil {
		return nil, h.fail("list sessions for projects", err)
	}
	items, next := paginate(projects, func(p project.Project) pageKey {
		return pageKey{pinned: p.Starred(), at: activeAt(p, stats[p.ID]), id: p.ID}
	}, page)
	out := ProjectList{Projects: make([]Project, 0, len(items)), NextCursor: next}
	for _, p := range items {
		out.Projects = append(out.Projects, projectView(p, stats[p.ID]))
	}
	return respond(out), nil
}

// sessionParams narrows and sorts a session list.
type sessionParams struct {
	query  string
	filter string
	order  pageOrder
}

func readSessionParams(in *listSessionsRequest) sessionParams {
	return sessionParams{
		query:  strings.ToLower(strings.TrimSpace(in.Query)),
		filter: in.Filter,
		order:  sessionOrders[in.Sort],
	}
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
