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
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/server/internal/transport/web/templates/components"
	sessionsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/sessions"
	"go.uber.org/zap"
)

// ProjectManager is the part of project.Manager the dashboard and the
// projects REST API use.
type ProjectManager interface {
	Create(context.Context, project.CreateRequest) (*project.Project, error)
	Get(context.Context, string) (*project.Project, error)
	List(context.Context) ([]project.Project, error)
	Update(context.Context, string, project.UpdateRequest) error
	SetStarred(ctx context.Context, id string, starred bool) error
	Delete(context.Context, string) error
}

// Projects groups the project services the dashboard uses. Without a
// Manager the project pages are not mounted.
type Projects struct {
	Manager ProjectManager
	// Sessions is optional; without it the session pages are not mounted.
	Sessions SessionManager
	// Conversations is optional; without it session pages show no transcript
	// and cannot send messages.
	Conversations SessionConversation
	// Images is optional; without it projects can choose no sandbox image
	// but the base image.
	Images sandbox.Catalog
	// Harnesses is optional; without it the LLM configuration page shows no
	// harness versions.
	Harnesses HarnessVersions
}

const projectsPath = "/web/projects"

type projectAdmin struct {
	Projects
	git *gitprovider.Service
	llm *llm.Service
	// monitor is optional; without it session pages chart no sandbox usage.
	monitor Monitor
	// editorProxy caches HTTP transports per live OpenVSCode Server tunnel.
	editorProxy *editorProxies
	// stopping ends when the server shuts down; long-lived streams end with it.
	stopping context.Context
	logger   *zap.SugaredLogger
}

func (a projectAdmin) routes(r chi.Router, limit func(http.Handler) http.Handler) {
	r.Get("/projects", a.list)
	r.Post("/projects/{id}/delete", a.deleteProject)
	if a.Sessions != nil {
		a.sessionRoutes(r, limit)
	}
}

// withNavigation lets the sidebar list projects and sessions on pages that
// render it, and tells its actions which page to come back to.
func (a projectAdmin) withNavigation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := components.WithNavigation(r.Context(), func(ctx context.Context) components.Navigation {
			principal, ok := middleware.Optional(r.WithContext(ctx))
			if !ok {
				return components.Navigation{}
			}
			return a.navigation(ctx, principal.User.ID)
		})
		if r.Method == http.MethodGet {
			ctx = components.WithReturnPath(ctx, r.URL.RequestURI())
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// list serves the session table and the project directory.
func (a projectAdmin) list(w http.ResponseWriter, r *http.Request) {
	projects, err := a.Manager.List(r.Context())
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	names := make(map[string]string, len(projects))
	options := make([]sessionsview.ProjectOption, len(projects))
	for i, p := range projects {
		names[p.ID] = p.Name
		options[i] = sessionsview.ProjectOption{ID: p.ID, Name: p.Name}
	}
	slices.SortFunc(options, func(x, y sessionsview.ProjectOption) int { return compareFold(x.Name, y.Name) })
	filter := readSessionFilter(r.URL.Query(), names)
	var entries []sessionEntry
	if a.Sessions != nil {
		if entries, err = a.ownedSessions(r.Context(), middleware.Principal(r).User.ID); err != nil {
			a.logger.Errorw("list sessions for projects page", "error", err)
			Error(w, r, http.StatusServiceUnavailable)
			return
		}
	}
	filter.Directory = filter.Directory || a.Sessions == nil || len(entries) == 0 && r.URL.Query().Get("view") != "sessions"
	results := a.projectResults(projects, names, entries, filter)
	render := llmAdmin{logger: a.logger}.render
	w.Header().Add("Vary", "HX-Request")
	if isHTMX(r) && r.Header.Get("HX-History-Restore-Request") != "true" {
		if filter.Page > 0 {
			render(w, r, http.StatusOK, sessionsview.ProjectRows(results))
		} else {
			render(w, r, http.StatusOK, sessionsview.ProjectResultList(results))
		}
		return
	}
	render(w, r, http.StatusOK, sessionsview.Projects(sessionsview.ProjectsView{
		Query: filter.Query, Project: filter.Project, Sort: filter.Sort,
		Options: options,
		Results: results, SessionsEnabled: a.Sessions != nil,
	}))
}

// profiles lists the owner's LLM profiles a session on the harness kind can
// run.
func (a projectAdmin) profiles(ctx context.Context, owner uuid.UUID, harness string) ([]sessionsview.ProfileOption, error) {
	if a.llm == nil {
		return nil, nil
	}
	connections, err := a.llm.ListConnections(ctx, owner)
	if err != nil {
		return nil, err
	}
	profiles, err := a.llm.SessionProfiles(ctx, owner, connections)
	if err != nil {
		return nil, err
	}
	var out []sessionsview.ProfileOption
	for _, p := range profiles {
		i := slices.IndexFunc(connections, func(c llm.ConnectionMetadata) bool { return c.ID == p.ConnectionID })
		if i < 0 {
			continue
		}
		c := connections[i]
		if !c.RunsSessions() || !session.SupportsProfile(harness, c, p) {
			continue
		}
		label := p.Model
		if p.Name != p.Model {
			label += " · " + p.Name
		}
		if p.Thinking != "" {
			label += " · " + p.Thinking
		}
		option, known := providerOption(c.Provider)
		provider := option.Name
		if !known {
			provider = c.Provider
		}
		if c.Name != "" {
			provider += " · " + c.Name
		}
		out = append(out, sessionsview.ProfileOption{ID: p.ID, Label: label, Provider: provider, Subscription: option.SignIn != ""})
	}
	slices.SortStableFunc(out, func(x, y sessionsview.ProfileOption) int { return strings.Compare(x.Label, y.Label) })
	return out, nil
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

func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return s[:n]
	}
	return s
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

// deleteProject deletes the project's sessions, with their containers and
// workspaces, then removes the project.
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
