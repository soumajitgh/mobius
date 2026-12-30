package api

import (
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
)

func (h sessionHandlers) list(w http.ResponseWriter, r *http.Request) {
	values, ok := queryValues(w, r)
	if !ok {
		return
	}
	params, ok := readSessionParams(w, values)
	if !ok {
		return
	}
	projectID := ""
	if values.Has("project_id") {
		if len(values["project_id"]) > 1 || !nanoid.Valid(values.Get("project_id")) {
			writeFieldErrors(w, fieldErrors{"project_id": "invalid"})
			return
		}
		projectID = values.Get("project_id")
	}
	page, ok := readPage(w, values, params.order, defaultSessionPage, maxPage)
	if !ok {
		return
	}
	names := map[string]string{}
	if h.Projects != nil {
		if projectID == "" {
			projects, err := h.Projects.List(r.Context())
			if err != nil {
				h.fail(w, "list session projects", err)
				return
			}
			for _, p := range projects {
				names[p.ID] = p.Name
			}
		} else {
			p, err := h.Projects.Get(r.Context(), projectID)
			if err != nil {
				h.fail(w, "get project for sessions", err)
				return
			}
			names[p.ID] = p.Name
		}
	}
	list, err := h.Sessions.List(r.Context(), projectID)
	if err != nil {
		h.fail(w, "list sessions", err)
		return
	}
	owner := middleware.Principal(r).User.ID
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
	out := SessionList{
		Sessions:   make([]Session, 0, len(items)),
		NextCursor: next,
		Total:      &total,
		Counts:     &counts,
	}
	for _, s := range items {
		out.Sessions = append(out.Sessions, h.sessionView(s, names[s.ProjectID]))
	}
	writeJSON(w, out)
}

func (h sessionHandlers) create(w http.ResponseWriter, r *http.Request) {
	input, ok := decodeJSON[CreateSessionInput](w, r)
	if !ok {
		return
	}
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
		writeFieldErrors(w, fields)
		return
	}
	ctx := r.Context()
	var projectName string
	if h.Projects != nil {
		p, err := h.Projects.Get(ctx, projectID)
		if err != nil {
			h.fail(w, "get session project", err)
			return
		}
		projectName = p.Name
	}
	owner := middleware.Principal(r).User.ID
	harness, err := h.resolveHarness(ctx, owner, input.Harness)
	if err != nil {
		h.fail(w, "resolve session harness", err)
		return
	}
	if approval != "" {
		if hn, ok := session.Harnesses()[harness]; ok && hn.Approves(approval) != nil {
			writeFieldErrors(w, fieldErrors{"approval": "invalid"})
			return
		}
	}
	if h.LLM == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	profileID, usable, err := session.ResolveProfile(ctx, h.LLM, owner, requestedProfile, harness)
	if err != nil {
		h.fail(w, "resolve session profile", err)
		return
	}
	if !usable {
		if requestedProfile != "" {
			writeFieldErrors(w, fieldErrors{"profile_id": "invalid"})
			return
		}
		WriteProblem(w, http.StatusConflict, "profile_required")
		return
	}
	item, err := h.Sessions.Create(ctx, session.CreateRequest{
		ProjectID: projectID,
		OwnerID:   owner,
		ProfileID: profileID,
		Approval:  approval,
		Harness:   harness,
	})
	if err != nil {
		h.fail(w, "create session", err)
		return
	}
	w.Header().Set("Location", sessionsPath+"/"+item.ID)
	writeJSONStatus(w, http.StatusCreated, h.sessionView(*item, projectName))
}
