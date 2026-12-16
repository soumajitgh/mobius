package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/server/internal/transport/web/templates/components"
	"github.com/soumajitgh/mobius/server/internal/transport/web/templates/pages"
)

func (a projectAdmin) dashboard(w http.ResponseWriter, r *http.Request) {
	view, ctx := a.dashboardView(r)
	llmAdmin{logger: a.logger}.render(w, r.WithContext(ctx), http.StatusOK, pages.Dashboard(view))
}

func (a projectAdmin) refreshDashboard(w http.ResponseWriter, r *http.Request) {
	view, _ := a.dashboardView(r)
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.DashboardContent(view))
}

func (a projectAdmin) dashboardView(r *http.Request) (pages.DashboardView, context.Context) {
	var view pages.DashboardView
	principal, ok := middleware.Optional(r)
	if fields := strings.Fields(principal.User.Name); len(fields) > 0 {
		view.Name = fields[0]
	}
	if !ok || a.Manager == nil || a.Sessions == nil {
		return view, r.Context()
	}
	names, err := a.projectNames(r.Context())
	if err != nil {
		a.logger.Warnw("dashboard projects", "error", err)
		return view, r.Context()
	}
	entries, err := a.ownedSessions(r.Context(), principal.User.ID)
	if err != nil {
		a.logger.Warnw("dashboard sessions", "error", err)
		return view, r.Context()
	}
	view.Available = true
	a.populateDashboard(&view, entries, names, r.URL.Query())
	ctx := components.WithNavigation(r.Context(), func(context.Context) components.Navigation {
		return a.navigationFor(entries, names)
	})
	return view, ctx
}

func (a projectAdmin) populateDashboard(view *pages.DashboardView, entries []sessionEntry, names map[string]string, q url.Values) {
	const pageSize = 5
	view.Filters = []pages.DashboardFilter{
		{Label: "All"},
		{Key: "running", Label: "Running"},
		{Key: components.SessionStarting, Label: "Starting"},
		{Key: components.SessionIdle, Label: "Stopped"},
		{Key: components.SessionFailed, Label: "Failed"},
	}
	for _, f := range view.Filters {
		if f.Key == q.Get("status") {
			view.Status = f.Key
		}
	}
	page, _ := strconv.Atoi(q.Get("page"))
	page = max(1, page)
	counts := map[string]int{}
	projects := map[string]int{}
	lastActivity := map[string]string{}
	var recent []string
	matches := 0
	now := time.Now()
	activity, _ := a.Sessions.(sessionActivity)
	for _, e := range entries {
		name, ok := names[e.ProjectID]
		if !ok {
			continue
		}
		if projects[e.ProjectID] == 0 {
			recent = append(recent, e.ProjectID)
			lastActivity[e.ProjectID] = ago(now.Sub(e.Activity))
		}
		projects[e.ProjectID]++
		lifecycle := sandboxLifecycle(e.Session, activity)
		status := lifecycle
		if status == components.SessionWorking || status == components.SessionLive {
			status = "running"
		}
		counts[""]++
		counts[status]++
		if view.Status != "" && view.Status != status {
			continue
		}
		if (matches/pageSize)+1 == page {
			row := sessionRowWithStatus(e, now, lifecycle)
			row.Project = name
			view.Rows = append(view.Rows, row)
		}
		matches++
	}
	for i := range view.Filters {
		view.Filters[i].Count = counts[view.Filters[i].Key]
	}
	view.Page = page
	view.More = page < (matches+pageSize-1)/pageSize
	// First appearances are already in activity order. Fill spare slots
	// with projects that have no sessions yet, ordered by name.
	const projectLimit = 3
	if len(recent) < projectLimit {
		var unused []string
		for id := range names {
			if projects[id] == 0 {
				unused = append(unused, id)
			}
		}
		slices.SortFunc(unused, func(x, y string) int { return compareFold(names[x], names[y]) })
		recent = append(recent, unused...)
	}
	for _, id := range recent[:min(projectLimit, len(recent))] {
		view.Projects = append(view.Projects, pages.DashboardProject{
			Name: names[id], Href: projectsPath + "?project=" + url.QueryEscape(id),
			Count: projects[id], Activity: lastActivity[id],
		})
	}
}
