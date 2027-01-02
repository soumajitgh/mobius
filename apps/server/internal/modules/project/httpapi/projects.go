package httpapi

import (
	"context"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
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
	sandboxImagesPath = "/api/v1/sandboxes/images"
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

// projectOrder sorts project lists. Its name goes into their cursors.
var projectOrder = httpkit.PageOrder{Name: "p"}

// ProjectRoutes mounts the authenticated projects REST API
// onto the caller's pre-authenticated read, write and slow-write router groups.
func ProjectRoutes(
	reads, writes, slowWrites httpkit.Group,
	projects ProjectManager,
	sessions ProjectSessions,
	images sandbox.Catalog,
	git *gitprovider.Service,
	logger *zap.SugaredLogger,
) {
	if projects == nil {
		return
	}
	h := projectHandlers{projects: projects, sessions: sessions, images: images, git: git, logger: logger}
	httpkit.Register(reads, httpkit.Operation{
		ID: "listProjects", Method: http.MethodGet, Path: projectsPath, Tag: "Projects",
		Summary: "List projects",
		Description: "Lists active projects. With the default recent sort, starred projects come first. Each group is most recently " +
			"active first: by the time any of their sessions last changed, or when the project itself last " +
			"changed if that is later. Each project carries its session count. Results come in pages; pass " +
			"next_cursor as cursor to read the next one.",
		Returns: "A page of active projects.",
		Errors:  []int{http.StatusBadRequest},
	}, h.list)
	httpkit.Register(writes, httpkit.Operation{
		ID: "createProject", Method: http.MethodPost, Path: projectsPath, Tag: "Projects",
		Summary: "Create project",
		Description: "Creates a project and its workspace. Sessions clone repository_url; omit it for a project that " +
			"starts from an empty repository. When name is omitted it is taken from the last segment of " +
			"repository_url. Fields that fail validation are named in the invalid_input problem's fields.",
		Status:  http.StatusCreated,
		Returns: "Project created.",
		Errors:  []int{http.StatusBadRequest, http.StatusConflict},
	}, h.create)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getProject", Method: http.MethodGet, Path: projectsPath + "/{projectId}", Tag: "Projects",
		Summary:     "Get project",
		Description: "Returns one active project.",
		Returns:     "The project.",
		Errors:      []int{http.StatusNotFound},
	}, h.get)
	httpkit.Register(writes, httpkit.Operation{
		ID: "updateProject", Method: http.MethodPatch, Path: projectsPath + "/{projectId}", Tag: "Projects",
		Summary: "Update project",
		Description: "Changes only the fields sent. An empty string clears an optional field; name cannot be cleared. " +
			"A new repository_url or default_branch applies to sessions created afterwards. Starring or " +
			"unstarring a project does not change its updated_at.",
		Returns: "The updated project.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
	}, h.update)
	httpkit.Register(slowWrites, httpkit.Operation{
		ID: "deleteProject", Method: http.MethodDelete, Path: projectsPath + "/{projectId}", Tag: "Projects",
		Summary: "Delete project",
		Description: "Deletes the project's sessions, with their sandboxes and clones, then removes the project from " +
			"the list. The project's own workspace directory is kept on the server.",
		Status:  http.StatusNoContent,
		Returns: "Deleted.",
		Errors:  []int{http.StatusNotFound},
	}, h.delete)
}

type projectHandlers struct {
	projects ProjectManager
	sessions ProjectSessions
	images   sandbox.Catalog
	git      *gitprovider.Service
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
	if source, ok := h.sessions.(interface {
		ProjectActivity(context.Context, uuid.UUID, string) (map[string]session.ProjectActivity, error)
	}); ok {
		stats, err := source.ProjectActivity(ctx, owner, projectID)
		if err != nil {
			return nil, err
		}
		for id, v := range stats {
			out[id] = sessionStats{count: v.Count, last: v.Last}
		}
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
	if p.GitConnectionID != "" {
		view.GitConnectionID = &p.GitConnectionID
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

type projectIndex interface {
	Index(context.Context, string) ([]project.Project, error)
	PageDetails(context.Context, []string) (map[string]project.Project, error)
}

func projectCandidates(ctx context.Context, manager ProjectManager, starred string) ([]project.Project, error) {
	if index, ok := manager.(projectIndex); ok {
		return index.Index(ctx, starred)
	}
	return manager.List(ctx)
}

type listProjectsRequest struct {
	Query   string             `query:"query" maxLength:"200" doc:"Case-insensitive project name search."`
	Sort    string             `query:"sort" enum:"recent,name,newest,oldest" default:"recent" doc:"Order by activity with stars first, by name, or by creation time newest or oldest first."`
	Starred httpkit.BoolFilter `query:"starred" doc:"Filter by star state."`
	Cursor  string             `query:"cursor" maxLength:"1536" pattern:"^[A-Za-z0-9_-]+$" doc:"Opaque cursor from a previous page's next_cursor. Omit it for the first page. A cursor that cannot be read fails with 400 invalid_cursor."`
	Limit   int                `query:"limit" minimum:"1" maximum:"100" default:"50" doc:"Maximum number of projects to return."`
}

func (h projectHandlers) list(ctx context.Context, in *listProjectsRequest) (*httpkit.Response[ProjectList], error) {
	order := projectOrder
	switch in.Sort {
	case "name":
		order = httpkit.PageOrder{Name: "pn", Ascending: true, ByLabel: true}
	case "oldest", "newest":
		order = httpkit.PageOrder{Name: in.Sort, Ascending: in.Sort == "oldest"}
	}
	page, err := httpkit.ReadPage(order, in.Cursor, in.Limit)
	if err != nil {
		return nil, err
	}
	projects, err := projectCandidates(ctx, h.projects, string(in.Starred))
	if err != nil {
		return nil, h.fail("list projects", err)
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	stats, err := h.activity(ctx, owner, "")
	if err != nil {
		return nil, h.fail("list sessions for projects", err)
	}
	q := strings.ToLower(strings.TrimSpace(in.Query))
	filtered := make([]project.Project, 0, len(projects))
	for _, p := range projects {
		if strings.Contains(strings.ToLower(p.Name), q) && (in.Starred == "" || p.Starred() == (in.Starred == "true")) {
			filtered = append(filtered, p)
		}
	}
	items, next := httpkit.Paginate(filtered, func(p project.Project) httpkit.PageKey {
		if order.ByLabel {
			return httpkit.PageKey{Label: strings.ToLower(p.Name), ID: p.ID}
		}
		if in.Sort == "oldest" || in.Sort == "newest" {
			return httpkit.PageKey{At: p.CreatedAt, ID: p.ID}
		}
		return httpkit.PageKey{Pinned: p.Starred(), At: activeAt(p, stats[p.ID]), ID: p.ID}
	}, page)
	if source, ok := h.projects.(projectIndex); ok && len(items) > 0 {
		ids := make([]string, 0, len(items))
		for _, item := range items {
			ids = append(ids, item.ID)
		}
		details, err := source.PageDetails(ctx, ids)
		if err != nil {
			return nil, h.fail("get project page", err)
		}
		items = items[:0]
		for _, id := range ids {
			if p, ok := details[id]; ok {
				items = append(items, p)
			}
		}
	}
	out := ProjectList{Projects: make([]Project, 0, len(items)), NextCursor: next}
	for _, p := range items {
		out.Projects = append(out.Projects, projectView(p, stats[p.ID]))
	}
	return httpkit.Respond(out), nil
}
