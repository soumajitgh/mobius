package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
)

func (h projectHandlers) respond(w http.ResponseWriter, r *http.Request, p *project.Project) {
	owner := middleware.Principal(r).User.ID
	stats, err := h.activity(r.Context(), owner, p.ID)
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
	input, ok := decodeJSON[CreateProjectInput](w, r)
	if !ok {
		return
	}
	req := project.CreateRequest{
		Name:              trimmed(input.Name),
		Description:       trimmed(input.Description),
		RepositoryURL:     trimmed(input.RepositoryUrl),
		DefaultBranch:     trimmed(input.DefaultBranch),
		SetupInstructions: trimmed(input.SetupInstructions),
		SandboxImage:      trimmed(input.SandboxImage),
	}
	fields := checkProjectFields(&req.Name, &req.Description, &req.RepositoryURL, &req.DefaultBranch, &req.SetupInstructions)
	h.checkSandboxImage(fields, &req.SandboxImage)
	if req.Name == "" && fields["name"] == "" {
		if req.RepositoryURL != "" && fields["repository_url"] == "" {
			req.Name = repositoryName(req.RepositoryURL)
		}
		if req.Name == "" {
			fields["name"] = "required"
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	p, err := h.projects.Create(r.Context(), req)
	if err != nil {
		h.fail(w, "create project", err)
		return
	}
	w.Header().Set("Location", projectsPath+"/"+p.ID)
	writeJSONStatus(w, http.StatusCreated, projectView(*p, sessionStats{}))
}

func (h projectHandlers) update(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "projectId")
	input, ok := decodeJSON[UpdateProjectInput](w, r)
	if !ok {
		return
	}
	req := project.UpdateRequest{
		Name:              trimmedPtr(input.Name),
		Description:       trimmedPtr(input.Description),
		RepositoryURL:     trimmedPtr(input.RepositoryUrl),
		DefaultBranch:     trimmedPtr(input.DefaultBranch),
		SetupInstructions: trimmedPtr(input.SetupInstructions),
		SandboxImage:      trimmedPtr(input.SandboxImage),
	}
	fields := checkProjectFields(req.Name, req.Description, req.RepositoryURL, req.DefaultBranch, req.SetupInstructions)
	h.checkSandboxImage(fields, req.SandboxImage)
	if req.Name != nil && *req.Name == "" && fields["name"] == "" {
		fields["name"] = "required"
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	if err := h.projects.Update(r.Context(), id, req); err != nil {
		h.fail(w, "update project", err)
		return
	}
	if input.Starred != nil {
		if err := h.projects.SetStarred(r.Context(), id, *input.Starred); err != nil {
			h.fail(w, "star project", err)
			return
		}
	}
	p, err := h.projects.Get(r.Context(), id)
	if err != nil {
		h.fail(w, "get updated project", err)
		return
	}
	h.respond(w, r, p)
}

func (h projectHandlers) delete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	p, err := h.projects.Get(ctx, chi.URLParam(r, "projectId"))
	if err != nil {
		h.fail(w, "get project to delete", err)
		return
	}
	if h.sessions != nil {
		if bulk, ok := h.sessions.(projectSessionBulkDeleter); ok {
			if err := bulk.DeleteByProject(ctx, p.ID); err != nil {
				h.fail(w, "delete sessions of deleted project", err)
				return
			}
		} else {
			list, err := h.sessions.List(ctx, p.ID)
			if err != nil {
				h.fail(w, "list sessions of deleted project", err)
				return
			}
			for _, s := range list {
				if err := h.sessions.Delete(ctx, s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
					h.fail(w, "delete session of deleted project", err)
					return
				}
			}
		}
	}
	if err := h.projects.Delete(ctx, p.ID); err != nil && !errors.Is(err, project.ErrNotFound) {
		h.fail(w, "delete project", err)
		return
	}
	writeNoContent(w)
}

func (h projectHandlers) fail(w http.ResponseWriter, action string, err error) {
	var field *project.FieldError
	switch {
	case errors.As(err, &field):
		writeFieldErrors(w, fieldErrors{field.Field: "invalid"})
	case errors.Is(err, session.ErrNotFound), errors.Is(err, project.ErrNotFound), errors.Is(err, project.ErrInvalid):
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

func checkProjectFields(name, description, repositoryURL, branch, setup *string) fieldErrors {
	fields := fieldErrors{}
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

func (h projectHandlers) checkSandboxImage(fields fieldErrors, name *string) {
	switch {
	case name == nil || *name == "":
	case utf8.RuneCountInString(*name) > maxSandboxImage:
		fields["sandbox_image"] = "max"
	case h.images == nil || !h.images.HasImage(*name):
		fields["sandbox_image"] = "invalid"
	}
}

func (h projectHandlers) sandboxImages(w http.ResponseWriter, r *http.Request) {
	out := SandboxImageList{Images: []SandboxImage{}}
	if h.images != nil {
		statuses, err := h.images.ImageStatuses(r.Context())
		if err != nil {
			h.fail(w, "list sandbox images", err)
			return
		}
		for _, s := range statuses {
			out.Images = append(out.Images, SandboxImage{Name: s.Name, Reference: s.Reference, Available: s.Available})
		}
	}
	writeJSON(w, out)
}

func cloneableRemote(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Host != "" && strings.Trim(u.Path, "/") != "" &&
		u.User == nil && u.RawQuery == "" && u.Fragment == "" && !u.ForceQuery
}

func repositoryName(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	return strings.TrimSuffix(parts[len(parts)-1], ".git")
}
