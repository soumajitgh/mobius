package web

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/server/internal/transport/web/templates/components"
	sessionsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/sessions"
)

const (
	// sidebarPageSize is how many recent sessions the sidebar loads at a time.
	sidebarPageSize = 30
	// sessionSearch bounds the projects page's search text.
	sessionSearch   = 200
	sidebarPagePath = "/web/sessions/sidebar"
)

// sessionLastActivity reports when each session's conversation last changed.
// The session manager implements it; without it sessions date from their
// creation.
type sessionLastActivity interface {
	LastActivity(ctx context.Context) (map[string]time.Time, error)
}

// sessionEntry is a session with when it was last active: its latest
// conversation event, or its creation when it has none.
type sessionEntry struct {
	session.Session
	Activity time.Time
}

// ownedSessions lists the owner's sessions, most recently active first.
func (a projectAdmin) ownedSessions(ctx context.Context, owner uuid.UUID) ([]sessionEntry, error) {
	sessions, err := a.Sessions.List(ctx, "")
	if err != nil {
		return nil, err
	}
	var last map[string]time.Time
	if src, ok := a.Sessions.(sessionLastActivity); ok {
		if last, err = src.LastActivity(ctx); err != nil {
			return nil, err
		}
	}
	out := make([]sessionEntry, 0, len(sessions))
	for _, s := range sessions {
		if s.OwnerID != owner {
			continue
		}
		at := s.CreatedAt
		if t := last[s.ID]; t.After(at) {
			at = t
		}
		out = append(out, sessionEntry{Session: s, Activity: at})
	}
	slices.SortFunc(out, recentFirst)
	return out, nil
}

// recentFirst orders sessions by activity, newest first, then by ID so the
// order is total and pages never repeat or skip a session.
func recentFirst(x, y sessionEntry) int {
	if c := y.Activity.Compare(x.Activity); c != 0 {
		return c
	}
	return strings.Compare(y.ID, x.ID)
}

// projectNames maps project IDs to names.
func (a projectAdmin) projectNames(ctx context.Context) (map[string]string, error) {
	projects, err := a.Manager.List(ctx)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(projects))
	for _, p := range projects {
		names[p.ID] = p.Name
	}
	return names, nil
}

// navigation is what the sidebar lists for the owner: the pinned sessions
// and the first page of the others.
func (a projectAdmin) navigation(ctx context.Context, owner uuid.UUID) components.Navigation {
	if a.Sessions == nil {
		return components.Navigation{}
	}
	names, err := a.projectNames(ctx)
	if err != nil {
		a.logger.Warnw("list projects for navigation", "error", err)
		return components.Navigation{}
	}
	entries, err := a.ownedSessions(ctx, owner)
	if err != nil {
		a.logger.Warnw("list sessions for navigation", "error", err)
		return components.Navigation{}
	}
	return a.navigationFor(entries, names)
}

// sidebarProjectLimit is how many projects the sidebar lists before it links
// to the projects page for the rest.
const sidebarProjectLimit = 5

func (a projectAdmin) navigationFor(entries []sessionEntry, names map[string]string) components.Navigation {
	var nav components.Navigation
	nav.Projects, nav.MoreProjects = navProjects(entries, names)
	now := time.Now()
	pinned, recent := splitPinned(entries)
	for _, e := range pinned {
		nav.Pinned = append(nav.Pinned, a.navSession(e, names, now))
	}
	page, more := sidebarPage(recent, nil)
	for _, e := range page {
		nav.Recent = append(nav.Recent, a.navSession(e, names, now))
	}
	nav.More = more
	return nav
}

// navProjects orders projects by their latest session, then by name, and
// keeps the first few.
func navProjects(entries []sessionEntry, names map[string]string) ([]components.NavProject, bool) {
	latest := make(map[string]time.Time, len(names))
	for _, e := range entries {
		if _, ok := names[e.ProjectID]; ok && e.Activity.After(latest[e.ProjectID]) {
			latest[e.ProjectID] = e.Activity
		}
	}
	ids := make([]string, 0, len(names))
	for id := range names {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(x, y string) int {
		if c := latest[y].Compare(latest[x]); c != 0 {
			return c
		}
		if c := compareFold(names[x], names[y]); c != 0 {
			return c
		}
		return strings.Compare(x, y)
	})
	more := len(ids) > sidebarProjectLimit
	ids = ids[:min(len(ids), sidebarProjectLimit)]
	projects := make([]components.NavProject, len(ids))
	for i, id := range ids {
		projects[i] = components.NavProject{Name: names[id], Href: projectsPath + "?project=" + url.QueryEscape(id)}
	}
	return projects, more
}

// splitPinned separates starred sessions from the rest, keeping their order.
func splitPinned(entries []sessionEntry) (pinned, recent []sessionEntry) {
	for _, e := range entries {
		if e.Starred() {
			pinned = append(pinned, e)
		} else {
			recent = append(recent, e)
		}
	}
	return pinned, recent
}

func (a projectAdmin) navSession(e sessionEntry, names map[string]string, now time.Time) components.NavSession {
	activity, _ := a.Sessions.(sessionActivity)
	url := sessionURL(e.ProjectID, e.ID)
	nav := components.NavSession{
		ID: e.ID, Title: e.Title, Href: url, Status: sandboxLifecycle(e.Session, activity), Starred: e.Starred(),
		Project:  names[e.ProjectID],
		Activity: ago(now.Sub(e.Activity)), ActivityKey: e.Activity.UnixMilli(),
		DeleteAction: url + "/delete",
		RenameAction: a.renameAction(url),
		StarAction:   a.starAction(url),
	}
	if e.PR != nil && e.PR.Number > 0 {
		nav.PRNumber = e.PR.Number
		nav.PRState = e.PR.State
	}
	return nav
}

// sidebarCursor marks where a page of the sidebar's recent sessions ends:
// the last session's activity and ID.
type sidebarCursor struct {
	at time.Time
	id string
}

func (c sidebarCursor) url() string {
	return sidebarPagePath + "?" + url.Values{"before": {strconv.FormatInt(c.at.UnixNano(), 10)}, "id": {c.id}}.Encode()
}

func parseSidebarCursor(q url.Values) (sidebarCursor, bool) {
	nanos, err := strconv.ParseInt(q.Get("before"), 10, 64)
	if err != nil || q.Get("id") == "" {
		return sidebarCursor{}, false
	}
	return sidebarCursor{at: time.Unix(0, nanos), id: q.Get("id")}, true
}

// sidebarPage returns the page of entries that follows the cursor, or the
// first page without one, and the address of the page after it, if any.
// Entries must be in recentFirst order.
func sidebarPage(entries []sessionEntry, after *sidebarCursor) ([]sessionEntry, string) {
	start := 0
	if after != nil {
		start = slices.IndexFunc(entries, func(e sessionEntry) bool {
			return e.Activity.Before(after.at) || e.Activity.Equal(after.at) && e.ID < after.id
		})
		if start < 0 {
			return nil, ""
		}
	}
	end := min(start+sidebarPageSize, len(entries))
	page := entries[start:end]
	if end == len(entries) {
		return page, ""
	}
	last := page[len(page)-1]
	return page, sidebarCursor{at: last.Activity, id: last.ID}.url()
}

// sidebarSessions answers the sidebar as its recent sessions scroll: the
// page after the cursor. Its rows act for the page the sidebar is on, which
// HTMX names in HX-Current-URL.
func (a projectAdmin) sidebarSessions(w http.ResponseWriter, r *http.Request) {
	cursor, ok := parseSidebarCursor(r.URL.Query())
	if !ok {
		Error(w, r, http.StatusBadRequest)
		return
	}
	entries, err := a.ownedSessions(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		a.logger.Warnw("list sessions for sidebar page", "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	names, err := a.projectNames(r.Context())
	if err != nil {
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	_, recent := splitPinned(entries)
	page, more := sidebarPage(recent, &cursor)
	now := time.Now()
	rows := make([]components.NavSession, len(page))
	for i, e := range page {
		rows[i] = a.navSession(e, names, now)
	}
	current := currentPage(r)
	r = r.WithContext(components.WithReturnPath(r.Context(), current))
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, components.SidebarSessionPage(pageSection(current), rows, more))
}

// currentPage is the dashboard page a fragment was requested from, or the
// dashboard's home when the request does not say.
func currentPage(r *http.Request) string {
	u, err := url.Parse(r.Header.Get("HX-Current-URL"))
	if err != nil || !strings.HasPrefix(u.Path, "/web/") {
		return "/web/"
	}
	return u.RequestURI()
}

// pageSection is the sidebar section of a dashboard page, as far as the
// sidebar's session rows care: "session/<id>" on a session's pages.
func pageSection(page string) string {
	u, err := url.Parse(page)
	if err != nil {
		return ""
	}
	rest, ok := strings.CutPrefix(u.Path, projectsPath+"/")
	if !ok {
		return ""
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 3 || parts[1] != "sessions" || parts[2] == "" {
		return ""
	}
	return "session/" + parts[2]
}

const projectPageSize = 30

type sessionFilter struct {
	Query, Project, Sort string
	Directory            bool
	Page                 int
}

func readSessionFilter(q url.Values, names map[string]string) sessionFilter {
	f := sessionFilter{Query: clip(q.Get("q"), sessionSearch), Project: q.Get("project"), Sort: q.Get("sort"), Directory: q.Get("view") == "projects"}
	if _, ok := names[f.Project]; !ok || f.Directory {
		f.Project = ""
	}
	if !slices.ContainsFunc(sessionsview.SessionSorts, func(o sessionsview.SortOption) bool { return o.Value == f.Sort }) {
		f.Sort = sessionsview.SortActivity
	}
	if n, err := strconv.Atoi(q.Get("page")); err == nil && n > 0 {
		f.Page = n
	}
	return f
}

// values encodes the filter, leaving out what is at its default.
func (f sessionFilter) values() url.Values {
	v := url.Values{}
	if f.Directory {
		v.Set("view", "projects")
	}
	if f.Query != "" {
		v.Set("q", f.Query)
	}
	if f.Project != "" {
		v.Set("project", f.Project)
	}
	if f.Sort != sessionsview.SortActivity {
		v.Set("sort", f.Sort)
	}
	return v
}

// matches reports whether the session's title or project name holds every
// word of the query, ignoring case.
func (f sessionFilter) matches(e sessionEntry, project string) bool {
	if f.Project != "" && e.ProjectID != f.Project {
		return false
	}
	return f.matchesText(e.Title + " " + project)
}

func (f sessionFilter) matchesText(text string) bool {
	text = strings.ToLower(text)
	for word := range strings.FieldsSeq(strings.ToLower(f.Query)) {
		if !strings.Contains(text, word) {
			return false
		}
	}
	return true
}

// sortSessions orders entries, which are in recentFirst order, as the
// filter asks. Ties keep the most recently active first.
func sortSessions(entries []sessionEntry, sort string, names map[string]string) {
	var cmp func(x, y sessionEntry) int
	switch sort {
	case sessionsview.SortActivityOldest:
		cmp = func(x, y sessionEntry) int { return x.Activity.Compare(y.Activity) }
	case sessionsview.SortCreated:
		cmp = func(x, y sessionEntry) int { return y.CreatedAt.Compare(x.CreatedAt) }
	case sessionsview.SortCreatedOldest:
		cmp = func(x, y sessionEntry) int { return x.CreatedAt.Compare(y.CreatedAt) }
	case sessionsview.SortTitle:
		cmp = func(x, y sessionEntry) int { return compareFold(x.Title, y.Title) }
	case sessionsview.SortProject:
		cmp = func(x, y sessionEntry) int { return compareFold(names[x.ProjectID], names[y.ProjectID]) }
	default:
		return
	}
	slices.SortStableFunc(entries, cmp)
}

func compareFold(x, y string) int {
	return strings.Compare(strings.ToLower(x), strings.ToLower(y))
}

// projectResults pages the globally sorted session list or the project directory.
func (a projectAdmin) projectResults(projects []project.Project, names map[string]string, entries []sessionEntry, f sessionFilter) sessionsview.ProjectResults {
	_, canStar := a.Sessions.(sessionStarrer)
	res := sessionsview.ProjectResults{Directory: f.Directory, AllSessions: len(entries), CanStar: canStar}
	counts := make(map[string]int)
	var matched []sessionEntry
	for _, e := range entries {
		name, ok := names[e.ProjectID]
		if !ok {
			continue
		}
		if f.Directory {
			counts[e.ProjectID]++
		} else if f.matches(e, name) {
			matched = append(matched, e)
			counts[e.ProjectID]++
		}
	}
	if f.Directory {
		for _, p := range projects {
			if f.matchesText(p.Name + " " + p.RepositoryURL) {
				res.Projects = append(res.Projects, sessionsview.ProjectRow{ID: p.ID, Name: p.Name, Repository: p.RepositoryURL, Sessions: counts[p.ID]})
			}
		}
		slices.SortFunc(res.Projects, func(x, y sessionsview.ProjectRow) int { return compareFold(x.Name, y.Name) })
		res.Total = len(res.Projects)
		start := min(f.Page, res.Total)
		res.Projects = res.Projects[start:min(start+projectPageSize, res.Total)]
	} else {
		sortSessions(matched, f.Sort, names)
		res.Total, res.ProjectCount = len(matched), len(counts)
		start := min(f.Page, res.Total)
		now := time.Now()
		for _, e := range matched[start:min(start+projectPageSize, res.Total)] {
			row := a.sessionRow(e, now)
			row.Project = names[e.ProjectID]
			row.ProjectID = e.ProjectID
			row.StarAction = a.starAction(row.Href)
			row.RenameAction = a.renameAction(row.Href)
			res.Rows = append(res.Rows, row)
		}
	}
	if res.Total-f.Page > projectPageSize {
		v := f.values()
		v.Set("page", strconv.Itoa(f.Page+projectPageSize))
		res.More = projectsPath + "?" + v.Encode()
	}
	return res
}

func (a projectAdmin) sessionRow(e sessionEntry, now time.Time) sessionsview.SessionRow {
	activity, _ := a.Sessions.(sessionActivity)
	return sessionRowWithStatus(e, now, sandboxLifecycle(e.Session, activity))
}

func sessionRowWithStatus(e sessionEntry, now time.Time, status string) sessionsview.SessionRow {
	row := sessionsview.SessionRow{
		ID: e.ID, Title: e.Title, Href: sessionURL(e.ProjectID, e.ID),
		Status: status, StatusLabel: components.SessionStatusLabel(status), Starred: e.Starred(),
		Activity: ago(now.Sub(e.Activity)), ActivityTime: e.Activity.UTC().Format(time.RFC3339),
		Created: ago(now.Sub(e.CreatedAt)),
	}
	if e.PR != nil && e.PR.Number > 0 {
		row.PRNumber = e.PR.Number
		row.PRState = e.PR.State
	}
	return row
}
