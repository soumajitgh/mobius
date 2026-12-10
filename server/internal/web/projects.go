package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/web/templates/components"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
	"go.uber.org/zap"
)

// ProjectManager is the part of project.Manager the dashboard uses.
type ProjectManager interface {
	Create(context.Context, project.CreateRequest) (*project.Project, error)
	Get(context.Context, string) (*project.Project, error)
	List(context.Context) ([]project.Project, error)
	Delete(context.Context, string) error
}

// SandboxReader reads sandbox records.
type SandboxReader interface {
	Get(context.Context, string) (*sandbox.Sandbox, error)
	List(context.Context) ([]sandbox.Sandbox, error)
}

// BuildQueue runs sandbox builds in the background.
type BuildQueue interface {
	Enqueue(sandbox.ProvisionRequest) error
	Cancel(projectID string) bool
	State(projectID string) sandbox.JobState
}

// Projects groups the project services the dashboard uses. Without a
// Manager the project pages are not mounted; with one, Sandboxes and Jobs are
// required because every project builds in a Docker sandbox.
type Projects struct {
	Manager   ProjectManager
	Sandboxes SandboxReader
	Jobs      BuildQueue
	// Sessions is optional; without it the session pages are not mounted.
	Sessions SessionManager
	// Conversations is optional; without it session pages show no transcript
	// and cannot send messages.
	Conversations SessionConversation
}

const (
	projectsPath     = "/web/projects"
	repositoryLimit  = 12
	repositorySearch = 200
)

type projectAdmin struct {
	Projects
	git *gitprovider.Service
	llm *llm.Service
	// stopping ends when the server shuts down; long-lived streams end with it.
	stopping context.Context
	logger   *zap.SugaredLogger
}

func (a projectAdmin) routes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.Get("/projects", a.list)
	r.Get("/projects/new", a.newProject)
	r.Get("/projects/new/repositories", a.repositories)
	r.With(limit).Post("/projects", a.create)
	r.With(limit).Post("/projects/{id}/provision", a.provision)
	r.Post("/projects/{id}/delete", a.deleteProject)
	if a.Sessions != nil {
		a.sessionRoutes(r, limit)
	}
}

// withNavigation lets the sidebar list projects on pages that render it, and
// tells its actions which page to come back to.
func (a projectAdmin) withNavigation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		folded := foldedProjects(r)
		ctx := components.WithProjects(r.Context(), func(ctx context.Context) []components.NavProject {
			return a.navigation(ctx, folded)
		})
		if r.Method == http.MethodGet {
			ctx = components.WithReturnPath(ctx, r.URL.RequestURI())
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// foldedCookie lists the projects whose sessions the sidebar folds away, as
// project IDs joined by dots. nav.js writes it when a project is toggled, so
// the server renders the sidebar folded without a flash on the next page.
const foldedCookie = "mobius_nav_folded"

func foldedProjects(r *http.Request) map[string]bool {
	c, err := r.Cookie(foldedCookie)
	if err != nil {
		return nil
	}
	out := map[string]bool{}
	for id := range strings.SplitSeq(c.Value, ".") {
		if nanoid.Valid(id) {
			out[id] = true
		}
	}
	return out
}

func (a projectAdmin) navigation(ctx context.Context, folded map[string]bool) []components.NavProject {
	projects, err := a.Manager.List(ctx)
	if err != nil {
		a.logger.Warnw("list projects for navigation", "error", err)
		return nil
	}
	statuses, startable := a.statuses(ctx, projects)
	sessions := a.navSessions(ctx)
	nav := make([]components.NavProject, len(projects))
	for i, p := range projects {
		nav[i] = components.NavProject{ID: p.ID, Name: p.Name, Status: statuses[p.ID], Sessions: sessions[p.ID], DeleteAction: projectsPath + "/" + p.ID + "/delete", Folded: folded[p.ID]}
		switch build := projectsPath + "/" + p.ID + "/provision"; statuses[p.ID] {
		case components.ProjectFailed:
			nav[i].RetryBuildAction, nav[i].RebuildAction = build, build
		case components.ProjectQueued, components.ProjectBuilding:
		default:
			nav[i].RebuildAction = build
		}
		if a.Sessions != nil && startable[p.ID] {
			nav[i].NewSessionAction = projectsPath + "/" + p.ID + "/sessions"
		}
	}
	return nav
}

// statuses maps project IDs to sidebar status markers, and reports which
// projects can start sessions.
func (a projectAdmin) statuses(ctx context.Context, projects []project.Project) (map[string]string, map[string]bool) {
	out, startable := map[string]string{}, map[string]bool{}
	sandboxes, err := a.Sandboxes.List(ctx)
	if err != nil {
		a.logger.Warnw("list sandboxes for navigation", "error", err)
	}
	for _, s := range sandboxes {
		startable[s.ProjectID] = sessionReady(&s, a.Jobs.State(s.ProjectID))
		switch {
		case s.Building():
			out[s.ProjectID] = components.ProjectBuilding
		case s.Stage == "ready" || (s.Stage == "" && s.ImageID != ""):
			out[s.ProjectID] = components.ProjectReady
		case s.Stage == "failed" || s.Stage == "unhealthy":
			out[s.ProjectID] = components.ProjectFailed
		}
	}
	for _, p := range projects {
		switch job := a.Jobs.State(p.ID); {
		case job.Running:
			out[p.ID] = components.ProjectBuilding
		case job.Queued:
			out[p.ID] = components.ProjectQueued
		case job.Error != "" && out[p.ID] == "":
			out[p.ID] = components.ProjectFailed
		}
	}
	return out, startable
}

func (a projectAdmin) list(w http.ResponseWriter, r *http.Request) {
	projects, err := a.Manager.List(r.Context())
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	statuses, _ := a.statuses(r.Context(), projects)
	rows := make([]pages.ProjectRow, len(projects))
	for i, p := range projects {
		repo := p.RepositoryURL
		if repo == "" {
			repo = "Empty repository"
		}
		status := statuses[p.ID]
		rows[i] = pages.ProjectRow{ID: p.ID, Name: p.Name, Repository: repo, Status: status, StatusLabel: navStatusLabel(status)}
	}
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.Projects(rows, projectNotice(r.URL.Query().Get("notice"))))
}

func navStatusLabel(status string) string {
	switch status {
	case components.ProjectQueued:
		return "Queued"
	case components.ProjectBuilding:
		return "Building"
	case components.ProjectReady:
		return "Ready"
	case components.ProjectFailed:
		return "Needs attention"
	}
	return "Not built"
}

// sources lists the repository picker tabs: each provider the owner has
// connected and this server can browse, then a public URL.
func (a projectAdmin) sources(r *http.Request) ([]pages.ProjectSource, error) {
	var sources []pages.ProjectSource
	if a.git != nil {
		connections, err := a.git.Connections(r.Context(), middleware.Principal(r).User.ID)
		if err != nil {
			return nil, err
		}
		for _, option := range gitProviderCatalog {
			kind := gitprovider.Kind(option.ID)
			connected := slices.ContainsFunc(connections, func(c gitprovider.Connection) bool {
				return c.Provider == kind && c.Status != gitprovider.StatusInvalid
			})
			if connected && a.git.Browsable(kind) {
				sources = append(sources, pages.ProjectSource{ID: option.ID, Name: option.Name})
			}
		}
	}
	return append(sources, pages.ProjectSource{ID: pages.SourceURL, Name: "Public URL"}), nil
}

// pickSource returns the requested source, or the first one listed.
func pickSource(sources []pages.ProjectSource, id string) pages.ProjectSource {
	for _, s := range sources {
		if s.ID == id {
			return s
		}
	}
	return sources[0]
}

// profiles lists LLM profiles that can build sandboxes: those whose
// connection uses an API key and is usable.
func (a projectAdmin) profiles(ctx context.Context, owner uuid.UUID) ([]pages.ProfileOption, error) {
	if a.llm == nil {
		return nil, nil
	}
	connections, err := a.llm.ListConnections(ctx, owner)
	if err != nil {
		return nil, err
	}
	profiles, err := a.llm.ListProfiles(ctx, owner)
	if err != nil {
		return nil, err
	}
	var out []pages.ProfileOption
	for _, p := range profiles {
		i := slices.IndexFunc(connections, func(c llm.ConnectionMetadata) bool { return c.ID == p.ConnectionID })
		if i < 0 {
			continue
		}
		c := connections[i]
		if c.AuthType != llm.AuthAPIKey || c.Disabled || c.NeedsSignIn {
			continue
		}
		out = append(out, pages.ProfileOption{ID: p.ID, Label: p.Name + " · " + p.Model, Name: p.Name, Model: p.Model})
	}
	slices.SortStableFunc(out, func(x, y pages.ProfileOption) int { return strings.Compare(x.Label, y.Label) })
	return out, nil
}

// readForm restores the new project form from query or form values, so the
// picker keeps its state across refreshes with or without JavaScript.
func (a projectAdmin) readForm(r *http.Request) (pages.NewProjectForm, error) {
	owner := middleware.Principal(r).User.ID
	v := r.Form
	form := pages.NewProjectForm{
		Query:         clip(v.Get("query"), repositorySearch),
		RepositoryURL: strings.TrimSpace(v.Get("repository_url")),
		Name:          v.Get("name"),
		Branch:        strings.TrimSpace(v.Get("branch")),
		Description:   v.Get("description"),
		Setup:         v.Get("setup"),
	}
	sources, err := a.sources(r)
	if err != nil {
		return form, err
	}
	form.Sources = sources
	requested := v.Get("source")
	switched := v.Get("switch")
	if switched != "" && switched != requested {
		requested, form.Query = switched, ""
		v.Del("repository")
	}
	form.Source = pickSource(sources, requested)
	if form.Source.ID == pages.SourceURL {
		return form, nil
	}
	repository := v.Get("repository")
	if v.Has("pick") {
		repository = v.Get("pick")
	}
	if repository != "" {
		summary, err := a.git.LookupRepository(r.Context(), owner, gitprovider.Kind(form.Source.ID), repository)
		if err != nil {
			form.RepositoryError = repositoryProblem(err, form.Source.Name)
		} else {
			option := repositoryOption(summary, time.Now())
			form.Selected = &option
			if strings.TrimSpace(form.Name) == "" {
				form.Name = summary.Name
			}
			return form, nil
		}
	}
	a.fillOptions(r, &form)
	return form, nil
}

func (a projectAdmin) fillOptions(r *http.Request, form *pages.NewProjectForm) {
	repos, err := a.git.Repositories(r.Context(), middleware.Principal(r).User.ID, gitprovider.Kind(form.Source.ID), form.Query, repositoryLimit)
	if err != nil {
		form.OptionsError = repositoryProblem(err, form.Source.Name)
		return
	}
	now := time.Now()
	for _, repo := range repos {
		form.Options = append(form.Options, repositoryOption(repo, now))
	}
}

func repositoryOption(r gitprovider.RepositorySummary, now time.Time) pages.RepositoryOption {
	option := pages.RepositoryOption{
		FullName: r.String(), CloneURL: r.CloneURL, Owner: r.Owner, Name: r.Name, Description: r.Description,
		DefaultBranch: r.DefaultBranch, Private: r.Private, Archived: r.Archived, Fork: r.Fork,
	}
	if !r.PushedAt.IsZero() {
		option.Updated = ago(now.Sub(r.PushedAt))
	}
	return option
}

func ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 60*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	case d < 730*24*time.Hour:
		return fmt.Sprintf("%dmo ago", int(d.Hours()/24/30))
	}
	return fmt.Sprintf("%dy ago", int(d.Hours()/24/365))
}

func repositoryProblem(err error, provider string) string {
	switch {
	case errors.Is(err, gitprovider.ErrNotConnected):
		return "Connect " + provider + " under Settings to browse its repositories."
	case errors.Is(err, gitprovider.ErrRepositoryAccess):
		return "The saved " + provider + " token cannot read this repository."
	case errors.Is(err, gitprovider.ErrInvalidRemote):
		return "Enter a repository as owner/name."
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return provider + " took too long to answer. Try again."
	}
	if problem := tokenProblem(err, provider); problem != "" {
		return problem
	}
	return provider + " could not list repositories. Try again."
}

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (a projectAdmin) newProject(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil {
		Error(w, r, http.StatusBadRequest)
		return
	}
	form, err := a.readForm(r)
	if err != nil {
		a.logger.Errorw("prepare new project form", "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	a.renderForm(w, r, http.StatusOK, form)
}

func (a projectAdmin) renderForm(w http.ResponseWriter, r *http.Request, status int, form pages.NewProjectForm) {
	w.Header().Add("Vary", "HX-Request")
	if isHTMX(r) {
		// HTMX swaps only 2xx responses by default.
		llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.NewProjectFields(form))
		return
	}
	llmAdmin{logger: a.logger}.render(w, r, status, pages.NewProject(form))
}

func (a projectAdmin) repositories(w http.ResponseWriter, r *http.Request) {
	if r.ParseForm() != nil {
		Error(w, r, http.StatusBadRequest)
		return
	}
	sources, err := a.sources(r)
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	form := pages.NewProjectForm{Source: pickSource(sources, r.Form.Get("source")), Query: clip(r.Form.Get("query"), repositorySearch)}
	if form.Source.ID == pages.SourceURL {
		Error(w, r, http.StatusNotFound)
		return
	}
	a.fillOptions(r, &form)
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.RepositoryOptions(form))
}

func (a projectAdmin) create(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	form, err := a.readForm(r)
	if err != nil {
		a.logger.Errorw("prepare new project form", "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	req := project.CreateRequest{
		Name: strings.TrimSpace(form.Name), Description: strings.TrimSpace(form.Description),
		SetupInstructions: strings.TrimSpace(form.Setup), DefaultBranch: form.Branch,
	}
	switch {
	case form.Source.ID == pages.SourceURL:
		if problem := checkRemote(form.RepositoryURL); problem != "" {
			form.RepositoryError = problem
		} else {
			req.RepositoryURL = form.RepositoryURL
			if req.Name == "" {
				req.Name = remoteName(form.RepositoryURL)
			}
		}
	case form.Selected != nil:
		req.RepositoryURL = form.Selected.CloneURL
	case form.RepositoryError == "":
		form.RepositoryError = "Choose a repository."
	}
	if req.Name == "" && form.RepositoryError == "" {
		form.NameError = "Enter a project name."
	}
	if form.RepositoryError != "" || form.NameError != "" {
		a.renderForm(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	p, err := a.Manager.Create(r.Context(), req)
	if errors.Is(err, project.ErrInvalid) {
		message := strings.TrimPrefix(err.Error(), project.ErrInvalid.Error()+": ")
		if strings.Contains(message, "branch") {
			form.BranchError = "Enter a valid branch name."
		} else {
			form.Error = strings.ToUpper(message[:1]) + message[1:] + "."
		}
		a.renderForm(w, r, http.StatusUnprocessableEntity, form)
		return
	}
	if err != nil {
		a.logger.Errorw("create project", "error", err)
		form.Error = "The project could not be created."
		a.renderForm(w, r, http.StatusServiceUnavailable, form)
		return
	}
	location := projectsPath
	if err := a.Jobs.Enqueue(sandbox.ProvisionRequest{ProjectID: p.ID, Owner: middleware.Principal(r).User.ID}); err != nil {
		a.logger.Warnw("queue project build", "project", p.ID, "error", err)
		location += "?notice=queue"
	}
	redirectAdmin(w, r, location)
}

// checkRemote accepts the credential-free HTTPS remotes that provisioning clones.
func checkRemote(raw string) string {
	u, err := url.Parse(raw)
	if raw == "" {
		return "Enter a repository URL."
	}
	if err != nil || u.Scheme != "https" || u.Host == "" || strings.Trim(u.Path, "/") == "" {
		return "Enter an HTTPS Git URL, such as https://github.com/owner/repository.git."
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "Remove credentials, query strings and fragments from the URL. Connect a Git provider for private repositories."
	}
	return ""
}

func remoteName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	return strings.TrimSuffix(parts[len(parts)-1], ".git")
}

func (a projectAdmin) load(w http.ResponseWriter, r *http.Request) (*project.Project, bool) {
	p, err := a.Manager.Get(r.Context(), chi.URLParam(r, "id"))
	switch {
	case errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
		Error(w, r, http.StatusNotFound)
	case err != nil:
		Error(w, r, http.StatusServiceUnavailable)
	default:
		return p, true
	}
	return nil, false
}

// provision queues a new sandbox build, such as a retry after a failed one,
// and returns to the page the sidebar sent it from.
func (a projectAdmin) provision(w http.ResponseWriter, r *http.Request) {
	p, ok := a.load(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	err := a.Jobs.Enqueue(sandbox.ProvisionRequest{ProjectID: p.ID, Owner: middleware.Principal(r).User.ID})
	if err != nil && !errors.Is(err, sandbox.ErrBuildPending) {
		a.logger.Errorw("queue project build", "project", p.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, returnTo(r, ""))
}

// deleteProject deletes the project's sessions, with their sandboxes and
// workspaces, drops any pending build, then removes the project.
func (a projectAdmin) deleteProject(w http.ResponseWriter, r *http.Request) {
	p, ok := a.load(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	if a.Sessions != nil {
		sessions, err := a.Sessions.List(r.Context(), p.ID)
		if err != nil {
			a.logger.Errorw("list sessions of deleted project", "project", p.ID, "error", err)
			Error(w, r, http.StatusServiceUnavailable)
			return
		}
		for _, s := range sessions {
			if err := a.Sessions.Delete(r.Context(), s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
				a.logger.Errorw("delete session of deleted project", "project", p.ID, "session", s.ID, "error", err)
				Error(w, r, http.StatusServiceUnavailable)
				return
			}
		}
	}
	a.Jobs.Cancel(p.ID)
	if err := a.Manager.Delete(r.Context(), p.ID); err != nil && !errors.Is(err, project.ErrNotFound) {
		a.logger.Errorw("delete project", "project", p.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	redirectAdmin(w, r, returnTo(r, projectsPath+"/"+p.ID+"/"))
}

// returnTo is where a sidebar action goes back to: the page it was sent from,
// unless that page is under gone, which the action just deleted. An empty
// gone deletes nothing.
func returnTo(r *http.Request, gone string) string {
	path := r.PostForm.Get("return")
	u, err := url.Parse(path)
	if err != nil || u.Scheme != "" || u.Host != "" || !strings.HasPrefix(u.Path, "/web/") ||
		(gone != "" && strings.HasPrefix(u.Path+"/", gone)) {
		return "/web/"
	}
	return u.RequestURI()
}

// projectNotice explains why the projects page was shown instead.
func projectNotice(code string) string {
	switch code {
	case "queue":
		return "The project was created, but its sandbox build could not be queued."
	case "sandbox":
		return "Sessions start once the project's sandbox is built and no build is pending."
	case "profile":
		return "Save an LLM profile that uses an API key to start a session."
	}
	return ""
}
