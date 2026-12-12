package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/identity"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/session"
	"go.uber.org/zap"
)

// ProjectManager is the project registry the projects API serves.
type ProjectManager interface {
	Create(context.Context, project.CreateRequest) (*project.Project, error)
	Get(context.Context, string) (*project.Project, error)
	List(context.Context) ([]project.Project, error)
	Update(context.Context, string, project.UpdateRequest) error
	Delete(context.Context, string) error
}

// ProjectSessions counts a project's sessions and deletes them with it.
// List with an empty project ID lists the sessions of every active project.
type ProjectSessions interface {
	List(ctx context.Context, projectID string) ([]session.Session, error)
	Delete(ctx context.Context, id string) error
}

const projectsPath = "/api/v1/projects"

// Field limits, as published in api/openapi.yaml.
const (
	maxProjectName        = 200
	maxProjectDescription = 2000
	maxRepositoryURL      = 2048
	maxBranch             = 255
	maxSetupInstructions  = 8000
)

// ProjectRoutes mounts the authenticated projects REST API. sessions is
// optional: without it projects report no sessions and delete only themselves.
func ProjectRoutes(
	r chi.Router,
	projects ProjectManager,
	sessions ProjectSessions,
	auth, limit, readLimit func(http.Handler) http.Handler,
	logger *zap.SugaredLogger,
) {
	h := projectHandlers{projects: projects, sessions: sessions, logger: logger}
	protected := r.With(auth)
	reads, writes := protected, protected
	if readLimit != nil {
		reads = reads.With(readLimit)
	}
	if limit != nil {
		writes = writes.With(limit)
	}
	reads.Get(projectsPath, h.list)
	writes.Post(projectsPath, h.create)
	reads.Get(projectsPath+"/{projectId}", h.get)
	protected.Patch(projectsPath+"/{projectId}", h.update)
	protected.Delete(projectsPath+"/{projectId}", h.delete)
}

type projectHandlers struct {
	projects ProjectManager
	sessions ProjectSessions
	logger   *zap.SugaredLogger
}

// sessionStats is what a project reports about its sessions.
type sessionStats struct {
	count int
	last  time.Time
}

// activity summarizes sessions by project: all active projects when
// projectID is empty, or just that one.
func (h projectHandlers) activity(ctx context.Context, projectID string) (map[string]sessionStats, error) {
	out := map[string]sessionStats{}
	if h.sessions == nil {
		return out, nil
	}
	list, err := h.sessions.List(ctx, projectID)
	if err != nil {
		return nil, err
	}
	for _, s := range list {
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
		Id: p.ID, Name: p.Name, Description: p.Description, RepositoryUrl: p.RepositoryURL,
		DefaultBranch: p.DefaultBranch, SetupInstructions: p.SetupInstructions,
		SessionCount: stats.count, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if !stats.last.IsZero() {
		last := stats.last
		view.LastActivityAt = &last
	}
	return view
}

func (h projectHandlers) list(w http.ResponseWriter, r *http.Request) {
	projects, err := h.projects.List(r.Context())
	if err != nil {
		h.fail(w, "list projects", err)
		return
	}
	stats, err := h.activity(r.Context(), "")
	if err != nil {
		h.fail(w, "list sessions for projects", err)
		return
	}
	out := ProjectList{Projects: make([]Project, 0, len(projects))}
	for _, p := range projects {
		out.Projects = append(out.Projects, projectView(p, stats[p.ID]))
	}
	writeJSON(w, out)
}

// respond writes the project with its session stats.
func (h projectHandlers) respond(w http.ResponseWriter, r *http.Request, p *project.Project) {
	stats, err := h.activity(r.Context(), p.ID)
	if err != nil {
		h.fail(w, "list sessions for project", err)
		return
	}
	writeJSON(w, projectView(*p, stats[p.ID]))
}

func (h projectHandlers) get(w http.ResponseWriter, r *http.Request) {
	p, err := h.projects.Get(r.Context(), chi.URLParam(r, "projectId"))
	if err != nil {
		h.fail(w, "get project", err)
		return
	}
	h.respond(w, r, p)
}

func (h projectHandlers) create(w http.ResponseWriter, r *http.Request) {
	input, err := decode[CreateProjectInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	req := project.CreateRequest{
		Name:              trimmed(input.Name),
		Description:       trimmed(input.Description),
		RepositoryURL:     trimmed(input.RepositoryUrl),
		DefaultBranch:     trimmed(input.DefaultBranch),
		SetupInstructions: trimmed(input.SetupInstructions),
	}
	fields := checkProjectFields(&req.Name, &req.Description, &req.RepositoryURL, &req.DefaultBranch, &req.SetupInstructions)
	if req.Name == "" && fields["name"] == "" {
		if req.RepositoryURL != "" && fields["repository_url"] == "" {
			req.Name = repositoryName(req.RepositoryURL)
		}
		if req.Name == "" {
			fields["name"] = "required"
		}
	}
	if len(fields) > 0 {
		failure(w, fields)
		return
	}
	p, err := h.projects.Create(r.Context(), req)
	if err != nil {
		h.fail(w, "create project", err)
		return
	}
	// A new project has no sessions yet.
	w.Header().Set("Location", projectsPath+"/"+p.ID)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(projectView(*p, sessionStats{}))
}

func (h projectHandlers) update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "projectId")
	input, err := decode[UpdateProjectInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	req := project.UpdateRequest{
		Name: trimmedPtr(input.Name), Description: trimmedPtr(input.Description),
		RepositoryURL: trimmedPtr(input.RepositoryUrl), DefaultBranch: trimmedPtr(input.DefaultBranch),
		SetupInstructions: trimmedPtr(input.SetupInstructions),
	}
	fields := checkProjectFields(req.Name, req.Description, req.RepositoryURL, req.DefaultBranch, req.SetupInstructions)
	if req.Name != nil && *req.Name == "" && fields["name"] == "" {
		fields["name"] = "required"
	}
	if len(fields) > 0 {
		failure(w, fields)
		return
	}
	if err := h.projects.Update(r.Context(), id, req); err != nil {
		h.fail(w, "update project", err)
		return
	}
	p, err := h.projects.Get(r.Context(), id)
	if err != nil {
		h.fail(w, "get updated project", err)
		return
	}
	h.respond(w, r, p)
}

// delete removes the project's sessions, with their containers and clones,
// then the project, as the dashboard does.
func (h projectHandlers) delete(w http.ResponseWriter, r *http.Request) {
	p, err := h.projects.Get(r.Context(), chi.URLParam(r, "projectId"))
	if err != nil {
		h.fail(w, "get project to delete", err)
		return
	}
	if h.sessions != nil {
		list, err := h.sessions.List(r.Context(), p.ID)
		if err != nil {
			h.fail(w, "list sessions of deleted project", err)
			return
		}
		for _, s := range list {
			if err := h.sessions.Delete(r.Context(), s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
				h.fail(w, "delete session of deleted project", err)
				return
			}
		}
	}
	if err := h.projects.Delete(r.Context(), p.ID); err != nil && !errors.Is(err, project.ErrNotFound) {
		h.fail(w, "delete project", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fail maps project errors to problems. Invalid IDs read as not found, so
// clients cannot tell a malformed ID from a deleted project.
func (h projectHandlers) fail(w http.ResponseWriter, action string, err error) {
	var field *project.FieldError
	switch {
	case errors.As(err, &field):
		failure(w, identity.Fields{field.Field: "invalid"})
	case errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
	default:
		if h.logger != nil {
			h.logger.Errorw(action, "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
	}
}

// checkProjectFields checks the length of each field supplied and that a
// repository URL is one sessions can clone. A nil field is not checked.
func checkProjectFields(name, description, repositoryURL, branch, setup *string) identity.Fields {
	fields := identity.Fields{}
	for _, f := range [...]struct {
		key   string
		value *string
		max   int
	}{
		{"name", name, maxProjectName},
		{"description", description, maxProjectDescription},
		{"repository_url", repositoryURL, maxRepositoryURL},
		{"default_branch", branch, maxBranch},
		{"setup_instructions", setup, maxSetupInstructions},
	} {
		if f.value != nil && utf8.RuneCountInString(*f.value) > f.max {
			fields[f.key] = "max"
		}
	}
	if repositoryURL != nil && *repositoryURL != "" && fields["repository_url"] == "" && !cloneableRemote(*repositoryURL) {
		fields["repository_url"] = "invalid"
	}
	return fields
}

// cloneableRemote accepts the credential-free HTTPS remotes sessions clone.
// Private repositories authenticate with a connected Git provider's token.
func cloneableRemote(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && strings.Trim(u.Path, "/") != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery
}

// repositoryName is the last path segment of a remote, without .git.
func repositoryName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	return strings.TrimSuffix(parts[len(parts)-1], ".git")
}

func trimmed(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

func trimmedPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}
