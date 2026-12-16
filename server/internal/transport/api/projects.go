package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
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

// ProjectSessions lists and counts a project's sessions and deletes them
// with it. List with an empty project ID lists the sessions of every active
// project.
type ProjectSessions interface {
	Create(context.Context, session.CreateRequest) (*session.Session, error)
	Get(context.Context, string) (*session.Session, error)
	List(ctx context.Context, projectID string) ([]session.Session, error)
	Delete(ctx context.Context, id string) error
}

// turnTracker reports whether a session's agent is running a turn. The
// session manager implements it; without it sessions never report busy.
type turnTracker interface {
	Running(id string) bool
}

const (
	projectsPath      = "/api/v1/projects"
	sandboxImagesPath = "/api/v1/sandbox-images"
)

// Field limits, as published in contract/openapi.yaml.
const (
	maxProjectName        = 200
	maxProjectDescription = 2000
	maxRepositoryURL      = 2048
	maxBranch             = 255
	maxSetupInstructions  = 8000
	maxSandboxImage       = sandbox.MaxImageName
)

// Page sizes, as published in contract/openapi.yaml.
const (
	defaultProjectPage = 50
	defaultSessionPage = 30
	maxPage            = 100
	maxSessionQuery    = 200
)

// List orders, as published in contract/openapi.yaml. Each order's name goes into
// its cursors.
var (
	projectOrder  = pageOrder{name: "p"}
	sessionOrders = map[string]pageOrder{
		"recent": {name: "r"},
		"newest": {name: "n"},
		"oldest": {name: "o", ascending: true},
	}
)

// ProjectRoutes mounts the authenticated projects REST API. sessions is
// optional: without it projects report no sessions and delete only themselves.
func ProjectRoutes(
	r chi.Router,
	projects ProjectManager,
	sessions ProjectSessions,
	images sandbox.Catalog,
	profile func(ctx context.Context, owner uuid.UUID, harness string) (string, error),
	auth, limit, readLimit func(http.Handler) http.Handler,
	logger *zap.SugaredLogger,
) {
	h := projectHandlers{projects: projects, sessions: sessions, images: images, profile: profile, logger: logger}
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
	writes.Post(projectsPath+"/{projectId}/sessions", h.createSession)
	reads.Get(projectsPath+"/{projectId}/sessions", h.sessionList)
	protected.Patch(projectsPath+"/{projectId}/sessions/{sessionId}", h.changeSession)
	protected.Delete(projectsPath+"/{projectId}/sessions/{sessionId}", h.changeSession)
	protected.Patch(projectsPath+"/{projectId}", h.update)
	protected.Delete(projectsPath+"/{projectId}", h.delete)
	reads.Get(sandboxImagesPath, h.sandboxImages)
}

type projectHandlers struct {
	projects ProjectManager
	sessions ProjectSessions
	// images is optional; without it no project can choose a sandbox image.
	images  sandbox.Catalog
	profile func(ctx context.Context, owner uuid.UUID, harness string) (string, error)
	logger  *zap.SugaredLogger
}

// sessionStats is what a project reports about its sessions.
type sessionStats struct {
	count   int
	last    time.Time
	running []RunningSession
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
	turns, _ := h.sessions.(turnTracker)
	for _, s := range list {
		stats := out[s.ProjectID]
		if projectID == "" {
			busy := turns != nil && turns.Running(s.ID)
			if busy || s.Status == session.Starting {
				stats.running = append(stats.running, RunningSession{Id: s.ID, ProjectId: s.ProjectID, Title: s.Title, Busy: busy, UpdatedAt: s.UpdatedAt.UTC()})
			}
		}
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
		DefaultBranch: p.DefaultBranch, SetupInstructions: p.SetupInstructions, SandboxImage: p.SandboxImage,
		Starred: p.Starred(), SessionCount: stats.count, CreatedAt: p.CreatedAt, UpdatedAt: p.UpdatedAt,
	}
	if !stats.last.IsZero() {
		last := stats.last
		view.LastActivityAt = &last
	}
	return view
}

// activeAt is when a project last changed: its own last change or its
// sessions' latest, whichever is later.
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
	stats, err := h.activity(r.Context(), "")
	if err != nil {
		h.fail(w, "list sessions for projects", err)
		return
	}
	running := make([]RunningSession, 0)
	for _, p := range projects {
		for _, item := range stats[p.ID].running {
			item.ProjectName = p.Name
			running = append(running, item)
		}
	}
	slices.SortFunc(running, func(a, b RunningSession) int {
		return sessionOrders["recent"].compare(pageKey{at: a.UpdatedAt, id: a.Id}, pageKey{at: b.UpdatedAt, id: b.Id})
	})
	items, next := paginate(projects, func(p project.Project) pageKey {
		return pageKey{pinned: p.Starred(), at: activeAt(p, stats[p.ID]), id: p.ID}
	}, page)
	out := ProjectList{RunningSessions: running[:min(3, len(running))], Projects: make([]Project, 0, len(items)), NextCursor: next}
	for _, p := range items {
		out.Projects = append(out.Projects, projectView(p, stats[p.ID]))
	}
	writeJSON(w, out)
}

// changeSession checks the parent before mutating a session by its global ID.
func (h projectHandlers) changeSession(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if h.sessions == nil {
		WriteProblem(w, 404, "not_found")
		return
	}
	p, err := h.projects.Get(ctx, chi.URLParam(r, "projectId"))
	if err != nil {
		h.fail(w, "get session project", err)
		return
	}
	s, err := h.sessions.Get(ctx, chi.URLParam(r, "sessionId"))
	if err != nil {
		h.fail(w, "get session", err)
		return
	}
	if s == nil || s.ProjectID != p.ID {
		WriteProblem(w, 404, "not_found")
		return
	}
	if r.Method == http.MethodDelete {
		err = h.sessions.Delete(ctx, s.ID)
	} else {
		input, e := decode[struct {
			Starred *bool `json:"starred"`
		}](w, r)
		if e != nil {
			failure(w, e)
			return
		}
		if input.Starred == nil {
			failure(w, identity.Fields{"starred": "required"})
			return
		}
		starrer, ok := h.sessions.(interface {
			SetStarred(context.Context, string, bool) error
		})
		if !ok {
			WriteProblem(w, 503, "unavailable")
			return
		}
		err = starrer.SetStarred(ctx, s.ID, *input.Starred)
	}
	if err != nil {
		h.fail(w, "change session", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h projectHandlers) createSession(w http.ResponseWriter, r *http.Request) {
	if h.sessions == nil || h.profile == nil {
		WriteProblem(w, 503, "unavailable")
		return
	}
	ctx := r.Context()
	p, err := h.projects.Get(ctx, chi.URLParam(r, "projectId"))
	if err != nil {
		h.fail(w, "get session project", err)
		return
	}
	owner := middleware.Principal(r).User.ID
	harness, err := newSessionHarness(ctx, h.sessions, owner, nil)
	if err != nil {
		h.fail(w, "resolve session harness", err)
		return
	}
	profile, err := h.profile(ctx, owner, harness)
	if err != nil {
		h.fail(w, "resolve session profile", err)
		return
	}
	if profile == "" {
		WriteProblem(w, 409, "profile_required")
		return
	}
	item, err := h.sessions.Create(ctx, session.CreateRequest{ProjectID: p.ID, OwnerID: owner, ProfileID: profile, Harness: harness})
	if err != nil {
		h.fail(w, "create session", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(sessionViewFor(*item, h.sessions, p.Name))
}

// sessionList lists a page of the project's sessions, narrowed by query and
// filter and sorted by sort.
func (h projectHandlers) sessionList(w http.ResponseWriter, r *http.Request) {
	values, ok := queryValues(w, r)
	if !ok {
		return
	}
	params, ok := readSessionParams(w, values)
	if !ok {
		return
	}
	page, ok := readPage(w, values, params.order, defaultSessionPage, maxPage)
	if !ok {
		return
	}
	id := chi.URLParam(r, "projectId")
	names := map[string]string{}
	if id == "" {
		projects, err := h.projects.List(r.Context())
		if err != nil {
			h.fail(w, "list session projects", err)
			return
		}
		for _, p := range projects {
			names[p.ID] = p.Name
		}
	} else if p, err := h.projects.Get(r.Context(), id); err != nil {
		h.fail(w, "get project for sessions", err)
		return
	} else {
		names[p.ID] = p.Name
	}
	var err error
	var list []session.Session
	if h.sessions != nil {
		if list, err = h.sessions.List(r.Context(), id); err != nil {
			h.fail(w, "list project sessions", err)
			return
		}
	}
	turns, _ := h.sessions.(turnTracker)
	busy := func(s session.Session) bool { return turns != nil && turns.Running(s.ID) }
	owner := middleware.Principal(r).User.ID
	list = slices.DeleteFunc(list, func(s session.Session) bool {
		if id == "" {
			if _, ok := names[s.ProjectID]; !ok || s.OwnerID != owner {
				return true
			}
		}
		return !params.keep(s, busy(s))
	})
	items, next := paginate(list, func(s session.Session) pageKey {
		if params.order.name == sessionOrders["recent"].name {
			return pageKey{at: s.UpdatedAt, id: s.ID}
		}
		return pageKey{at: s.CreatedAt, id: s.ID}
	}, page)
	out := SessionList{Sessions: make([]Session, 0, len(items)), NextCursor: next}
	for _, s := range items {
		out.Sessions = append(out.Sessions, sessionViewFor(s, h.sessions, names[s.ProjectID]))
	}
	writeJSON(w, out)
}

// sessionParams narrows and sorts a session list.
type sessionParams struct {
	query  string
	filter string
	order  pageOrder
}

// readSessionParams reads query, filter and sort, writing invalid_input
// naming each one that is invalid.
func readSessionParams(w http.ResponseWriter, values url.Values) (sessionParams, bool) {
	fields := identity.Fields{}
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
		case "active", "pull_request", "stopped":
		default:
			fields["filter"] = "invalid"
		}
		if len(values["filter"]) > 1 {
			fields["filter"] = "invalid"
		}
	}
	if len(fields) > 0 {
		failure(w, fields)
		return sessionParams{}, false
	}
	return params, true
}

// keep reports whether a session matches the query and filter.
func (p sessionParams) keep(s session.Session, busy bool) bool {
	if p.query != "" && !strings.Contains(strings.ToLower(s.Title), p.query) {
		return false
	}
	active := busy || s.Status == session.Starting
	switch p.filter {
	case "active":
		return active
	case "pull_request":
		return s.PR != nil && (s.PR.State == gitprovider.PRStateOpen || s.PR.State == gitprovider.PRStateDraft)
	case "stopped":
		return !active
	}
	return true
}
