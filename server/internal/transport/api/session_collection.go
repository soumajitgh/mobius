package api

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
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
			failure(w, identity.Fields{"project_id": "invalid"})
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
	turns, _ := h.Sessions.(turnTracker)
	busy := func(s session.Session) bool { return turns != nil && turns.Running(s.ID) }
	owner := middleware.Principal(r).User.ID
	list = slices.DeleteFunc(list, func(s session.Session) bool {
		if s.OwnerID != owner {
			return true
		}
		if projectID == "" && h.Projects != nil {
			if _, ok := names[s.ProjectID]; !ok {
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
		out.Sessions = append(out.Sessions, sessionViewFor(s, h.Sessions, names[s.ProjectID]))
	}
	writeJSON(w, out)
}

func (h sessionHandlers) create(w http.ResponseWriter, r *http.Request) {
	input, err := decode[CreateSessionInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	fields := identity.Fields{}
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
	if input.HarnessKind != nil && !input.HarnessKind.Valid() {
		fields["harness_kind"] = "invalid"
	}
	requestedProfile := trimmed(input.ProfileId)
	if len(fields) > 0 {
		failure(w, fields)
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
	harness, err := newSessionHarness(ctx, h.Sessions, owner, input.HarnessKind)
	if err != nil {
		h.fail(w, "resolve session harness", err)
		return
	}
	if approval != "" {
		if hn, ok := session.Harnesses()[harness]; ok && hn.Approves(approval) != nil {
			failure(w, identity.Fields{"approval": "invalid"})
			return
		}
	}
	var profileID string
	if h.LLM != nil {
		resolved, ok, err := resolveSessionProfile(ctx, h.LLM, owner, requestedProfile, harness)
		if err != nil {
			h.fail(w, "resolve session profile", err)
			return
		}
		if !ok {
			if requestedProfile != "" {
				failure(w, identity.Fields{"profile_id": "invalid"})
				return
			}
			WriteProblem(w, http.StatusConflict, "profile_required")
			return
		}
		profileID = resolved
	} else if h.Profile != nil {
		if requestedProfile != "" {
			profileID = requestedProfile
		} else {
			resolved, err := h.Profile(ctx, owner, harness)
			if err != nil {
				h.fail(w, "resolve session profile", err)
				return
			}
			if resolved == "" {
				WriteProblem(w, http.StatusConflict, "profile_required")
				return
			}
			profileID = resolved
		}
	} else {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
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
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(sessionViewFor(*item, h.Sessions, projectName))
}
