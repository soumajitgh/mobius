package restapi

import (
	"context"
	"strings"

	"github.com/google/uuid"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
)

// sessionOrders holds the list orders documented in the sort tag of
// listSessionsRequest. Each order's name goes into its cursors.
var sessionOrders = map[string]pageOrder{
	"recent":     {name: "r"},
	"recent_asc": {name: "ra", ascending: true},
	"newest":     {name: "n"},
	"oldest":     {name: "o", ascending: true},
	"title":      {name: "t", ascending: true, byLabel: true},
	"project":    {name: "pr", ascending: true, byLabel: true},
}

type listSessionsRequest struct {
	Cursor    string `query:"cursor" maxLength:"1536" pattern:"^[A-Za-z0-9_-]+$" doc:"Opaque cursor from a previous page's next_cursor. Omit it for the first page. A cursor that cannot be read fails with 400 invalid_cursor."`
	ProjectID string `query:"project_id" pattern:"^[0-9a-z]{12}$" doc:"Optional 12-character project ID to scope the list."`
	Query     string `query:"query" maxLength:"200" doc:"Case-insensitive text the session title or project name must contain."`
	Sort      string `query:"sort" enum:"recent,recent_asc,newest,oldest,title,project" default:"recent" doc:"recent and recent_asc order by when sessions last changed; newest and oldest order by when sessions were created; title and project order alphabetically by session title or project name."`
	Filter    string `query:"filter" enum:"active,pull_request,stopped,running,starting,idle,failed,starred" doc:"active keeps sessions that are starting or working; pull_request keeps sessions with an open or draft pull request; stopped keeps sessions that are neither starting nor working, including failed ones; running keeps sessions whose sandbox is live or working; starting, idle, failed, and starred filter by lifecycle or pin state."`
	Limit     int    `query:"limit" minimum:"1" maximum:"100" default:"30" doc:"Maximum number of sessions to return."`
}

func (h sessionHandlers) list(ctx context.Context, in *listSessionsRequest) (*response[SessionList], error) {
	params := readSessionParams(in)
	projectID := in.ProjectID
	if projectID != "" && !nanoid.Valid(projectID) {
		return nil, invalid(fieldErrors{"project_id": "invalid"})
	}
	page, err := readPage(params.order, in.Cursor, in.Limit)
	if err != nil {
		return nil, err
	}
	names := map[string]string{}
	if h.Projects != nil {
		if projectID == "" {
			projects, err := projectCandidates(ctx, h.Projects, "")
			if err != nil {
				return nil, h.fail("list session projects", err)
			}
			for _, p := range projects {
				names[p.ID] = p.Name
			}
		} else {
			p, err := h.Projects.Get(ctx, projectID)
			if err != nil {
				return nil, h.fail("get project for sessions", err)
			}
			names[p.ID] = p.Name
		}
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	source, indexed := h.Sessions.(interface {
		Index(context.Context, uuid.UUID, string) ([]session.Session, error)
		PageDetails(context.Context, uuid.UUID, []string) (map[string]session.Session, error)
	})
	var list []session.Session
	if indexed {
		list, err = source.Index(ctx, owner, projectID)
	} else {
		list, err = h.Sessions.List(ctx, projectID)
	}
	if err != nil {
		return nil, h.fail("list sessions", err)
	}
	var counts SessionLifecycleCounts
	filtered := make([]session.Session, 0, len(list))
	for _, s := range list {
		if s.OwnerID != owner {
			continue
		}
		projectName, hasProject := names[s.ProjectID]
		if projectID == "" && h.Projects != nil && !hasProject {
			continue
		}
		if !params.matchesQuery(s, projectName) {
			continue
		}
		lifecycle := h.lifecycleOf(s)
		counts.All++
		switch lifecycle {
		case SessionLifecycleWorking, SessionLifecycleLive:
			counts.Running++
		case SessionLifecycleStarting:
			counts.Starting++
		case SessionLifecycleIdle:
			counts.Idle++
		case SessionLifecycleFailed:
			counts.Failed++
		}
		if params.matchesFilter(s, lifecycle) {
			filtered = append(filtered, s)
		}
	}
	total := len(filtered)
	items, next := paginate(filtered, func(s session.Session) pageKey {
		switch params.order.name {
		case sessionOrders["recent"].name, sessionOrders["recent_asc"].name:
			return pageKey{at: s.UpdatedAt, id: s.ID}
		case sessionOrders["title"].name:
			return pageKey{label: strings.ToLower(s.Title), id: s.ID}
		case sessionOrders["project"].name:
			return pageKey{label: strings.ToLower(names[s.ProjectID]), id: s.ID}
		default:
			return pageKey{at: s.CreatedAt, id: s.ID}
		}
	}, page)
	if indexed && len(items) > 0 {
		ids := make([]string, 0, len(items))
		for _, s := range items {
			ids = append(ids, s.ID)
		}
		details, err := source.PageDetails(ctx, owner, ids)
		if err != nil {
			return nil, h.fail("get session page", err)
		}
		items = items[:0]
		for _, id := range ids {
			if s, ok := details[id]; ok {
				items = append(items, s)
			}
		}
	}
	out := SessionList{
		Sessions:   make([]Session, 0, len(items)),
		NextCursor: next,
		Total:      &total,
		Counts:     &counts,
	}
	for _, s := range items {
		out.Sessions = append(out.Sessions, h.sessionView(s, names[s.ProjectID]))
	}
	return respond(out), nil
}

type createSessionRequest struct {
	RetryHeader
	Body CreateSessionInput
}

func (h sessionHandlers) create(ctx context.Context, in *createSessionRequest) (*created[Session], error) {
	input := in.Body
	fields := fieldErrors{}
	projectID := strings.TrimSpace(input.ProjectId)
	if !nanoid.Valid(projectID) {
		fields["project_id"] = "invalid"
	}
	var approval session.Approval
	if input.Approval != nil {
		if !input.Approval.Valid() {
			fields["approval"] = "invalid"
		} else {
			approval = session.Approval(*input.Approval)
		}
	}
	if input.Harness != nil && !input.Harness.Valid() {
		fields["harness"] = "invalid"
	}
	requestedProfile := trimmed(input.ProfileId)
	if len(fields) > 0 {
		return nil, invalid(fields)
	}
	var projectName string
	if h.Projects != nil {
		p, err := h.Projects.Get(ctx, projectID)
		if err != nil {
			return nil, h.fail("get session project", err)
		}
		projectName = p.Name
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	harness, err := h.resolveHarness(ctx, owner, input.Harness)
	if err != nil {
		return nil, h.fail("resolve session harness", err)
	}
	if approval != "" {
		if hn, ok := session.Harnesses()[harness]; ok && hn.Approves(approval) != nil {
			return nil, invalid(fieldErrors{"approval": "invalid"})
		}
	}
	if h.LLM == nil {
		return nil, failureUnavailable.problem()
	}
	profileID, usable, err := session.ResolveProfile(ctx, h.LLM, owner, requestedProfile, harness)
	if err != nil {
		return nil, h.fail("resolve session profile", err)
	}
	if !usable {
		if requestedProfile != "" {
			return nil, invalid(fieldErrors{"profile_id": "invalid"})
		}
		return nil, failureProfileRequired.problem()
	}
	item, err := h.Sessions.Create(ctx, session.CreateRequest{
		ProjectID: projectID,
		OwnerID:   owner,
		ProfileID: profileID,
		Approval:  approval,
		Harness:   harness,
	})
	if err != nil {
		return nil, h.fail("create session", err)
	}
	return &created[Session]{Location: sessionsPath + "/" + item.ID, Body: Envelope[Session]{Data: h.sessionView(*item, projectName)}}, nil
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
